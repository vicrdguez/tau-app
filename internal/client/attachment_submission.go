package client

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

type attachmentKey struct {
	Project ProjectID  `json:"project"`
	ID      SnapshotID `json:"id"`
}

type attachmentPayload struct {
	MimeType string `json:"mimeType"`
	Data     []byte `json:"data"`
}

type attachmentUploadBody struct {
	Project ProjectID `json:"project"`
	attachmentPayload
}

func payloadOf(a AttachmentData) attachmentPayload {
	return attachmentPayload{a.Kind().MIME(), []byte(a.Bytes())}
}

// A standalone upload's body was validated at admission. Bind the receipt
// to the digest of the exact encoded bytes (including on a restored retry).
func uploadedID(p attachmentPayload) SnapshotID {
	for _, kind := range []AttachmentKind{AttachmentPNG, AttachmentText, AttachmentBinary} {
		if p.MimeType == kind.MIME() {
			return SnapshotID(fmt.Sprintf("%x%s", sha256.Sum256(p.Data), kind.extension()))
		}
	}
	return ""
}

func snapshotRefs(files []AttachmentSnapshot) []SnapshotRef {
	refs := make([]SnapshotRef, len(files))
	for i, f := range files {
		refs[i] = f.Ref()
	}
	return refs
}

// draftValue is only the composer fields. Binary captures have their own
// outbox field so the wire's rendered compatibility body is never a draft.
func draftValue(in InputWrite) string {
	in.Snapshots = nil
	b, _ := json.Marshal(in)
	return string(b)
}

func (p *Pending) encodeInput(w InputWrite) (inputBody, error) {
	refs, ok := attachmentFields(w.Attachments)
	if !ok {
		return inputBody{}, errWriteFields
	}
	in := inputBody{convBody: convFields(w.Conv), Text: w.Text, RequestID: requestIDFor(p.ID), Mode: w.Mode, Attachments: refs}
	if len(w.Snapshots) == 0 && len(refs) == 0 {
		if strings.TrimSpace(w.Text) == "" {
			return inputBody{}, errWriteEmpty
		}
		return in, nil
	}
	if !validAttachmentProject(w.Conv.Project) || len(refs) != 0 && len(w.Snapshots) != 0 {
		return inputBody{}, errWriteFields
	}
	if err := checkCaptures(w.Conv.Project, w.Snapshots); err != nil {
		return inputBody{}, err
	}
	if w.inline {
		var text strings.Builder
		text.WriteString(w.Text)
		for _, f := range w.Snapshots {
			if len(f.Bytes()) > maxWriteBody {
				return inputBody{}, errWriteSize
			}
			switch f.Kind() {
			case AttachmentText:
				text.WriteString("\n\n")
				text.WriteString(f.Ref().Name)
				text.WriteString(":\n")
				text.WriteString(f.Bytes())
				if text.Len() > maxWriteBody {
					return inputBody{}, errWriteSize
				}
			case AttachmentPNG:
				if in.Image != nil {
					return inputBody{}, errAttachmentLegacy
				}
				image := payloadOf(f.content)
				in.Image = &image
			default:
				return inputBody{}, errAttachmentLegacy
			}
		}
		in.Text = text.String()
	} else if len(w.Snapshots) != 0 {
		for _, f := range w.Snapshots {
			in.Attachments = append(in.Attachments, attachmentBody(f.Ref()))
		}
	}
	p.draft, p.captures = draftValue(w), captureValue(w.Snapshots)
	p.skipAttachmentTransfer = w.fromStart != ""
	return in, nil
}

func (m *Model) ModelAcceptsImages(id ModelID) bool {
	return id != "" && slices.ContainsFunc(m.Models, func(model ModelInfo) bool { return model.ID == id && model.ImageInput })
}

func (m *Model) prepareAttachmentInput(w InputWrite, model ModelID, live, deferImageCheck bool) (InputWrite, error) {
	if len(w.Snapshots) == 0 && len(w.Attachments) == 0 {
		return w, nil
	}
	if !m.session.ready {
		return w, errAttachmentDiscovery
	}
	hasImage := slices.ContainsFunc(w.Snapshots, func(f AttachmentSnapshot) bool { return f.Kind() == AttachmentPNG }) ||
		slices.ContainsFunc(w.Attachments, func(ref SnapshotRef) bool { return strings.HasSuffix(string(ref.ID), ".png") })
	if hasImage && !deferImageCheck && (!live || !m.ModelAcceptsImages(model)) {
		return w, errAttachmentImage
	}
	switch {
	case m.Capabilities.PutAttachment && m.Capabilities.GetAttachment:
	case !m.Capabilities.PutAttachment && !m.Capabilities.GetAttachment && len(w.Attachments) == 0:
		w.inline = true
	default:
		return w, errWriteAttachment
	}
	return w, nil
}

func (m *Model) prepareAttachmentWrite(w Write) (Write, error) {
	switch v := w.(type) {
	case InputWrite:
		conv, _ := m.conv(v.Conv)
		return m.prepareAttachmentInput(v, conv.Agent.Model, conv.StreamLive, false)
	case Start:
		hasAttachments := len(v.Snapshots) != 0 || len(v.Attachments) != 0
		for _, p := range m.Outbox {
			if p.Kind == "create" && p.State == WriteUnknown && p.Conv.Project == v.Project && (p.holdsStartDraft() || hasAttachments) {
				return w, errAttachmentUnknownCreate
			}
		}
		// The host selects a workflow's model at create and checks image support at input.
		first, err := m.prepareAttachmentInput(v.input(ConvRef{Project: v.Project}), v.Model, true, v.Workflow != "")
		v.inline = first.inline
		return v, err
	}
	return w, nil
}

func (p Pending) transferRefs() []SnapshotRef {
	var fields []attachmentBody
	switch p.Kind {
	case "input":
		var in inputBody
		_ = json.Unmarshal([]byte(p.body), &in)
		fields = in.Attachments
	case "create":
		var in InputWrite
		_ = json.Unmarshal([]byte(p.draft), &in)
		fields, _ = attachmentFields(in.Attachments)
	case "answer":
		f, _ := parseAnswerBody(p.body)
		for _, note := range f.Annotations {
			fields = append(fields, note.Attachments...)
		}
	}
	refs := make([]SnapshotRef, len(fields))
	for i, f := range fields {
		refs[i] = SnapshotRef(f)
	}
	return refs
}
