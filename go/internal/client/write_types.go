package client

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"
)

// Write is a user-requested ordinary write. An answer can only be made from
// a Review, and pairing is separate from writes to an already paired server.
type Write interface{ ordinaryWrite() }

type InputMode string

const (
	SendInput InputMode = ""
	Steer     InputMode = "steer"
	FollowUp  InputMode = "followUp"
)

type InputWrite struct {
	Conv        ConvRef
	Text        string
	Mode        InputMode     // the mode drawn at the press, not inferred on retries
	Attachments []SnapshotRef // already hosted; mutually exclusive with Snapshots
	Snapshots   []AttachmentSnapshot
	inline      bool
	fromStart   WriteID
}

type Start struct {
	Project     ProjectID
	Workflow    ExtensionID // exactly one of Workflow and Model
	Model       ModelID
	Thinking    string
	Text        string
	Attachments []SnapshotRef // already hosted; mutually exclusive with Snapshots
	Snapshots   []AttachmentSnapshot
	inline      bool
	parent      WriteID
}

type Stop struct {
	Conv ConvRef
	Task TaskID // the drawn run, never whichever run happens to be current
}

type Continue struct{ Conv ConvRef }

type SetModel struct {
	Conv     ConvRef
	Model    ModelID
	Thinking string // empty omits the level; "off" sets it explicitly
}

type SetOptions struct {
	Project   ProjectID
	Extension ExtensionID
	Patch     map[string]Scalar // NullScalar resets a key
}

type Bind struct {
	Project    ProjectID
	Workdir    string
	Extensions []ExtensionID
}

type AddExtensions struct {
	Project    ProjectID
	Extensions []ExtensionID
}

type RemoveExtensions struct {
	Project    ProjectID
	Extensions []ExtensionID
}

// PutAttachment explicitly uploads immutable bytes, not a path. Composer
// and readback callers use Snapshots so selection is local until submission.
type PutAttachment struct {
	Project ProjectID
	MIME    string
	Bytes   string
}

type SnapshotID string

type SnapshotRef struct {
	ID   SnapshotID
	Name string
}

func (InputWrite) ordinaryWrite()       {}
func (Start) ordinaryWrite()            {}
func (Stop) ordinaryWrite()             {}
func (Continue) ordinaryWrite()         {}
func (SetModel) ordinaryWrite()         {}
func (SetOptions) ordinaryWrite()       {}
func (Bind) ordinaryWrite()             {}
func (AddExtensions) ordinaryWrite()    {}
func (RemoveExtensions) ordinaryWrite() {}
func (PutAttachment) ordinaryWrite()    {}

const (
	maxWriteBody     = 1 << 20
	maxSnapshots     = 128
	maxSnapshotBytes = 16 << 20
)

var (
	errWriteFields  = errors.New("missing or invalid write fields")
	errWriteEmpty   = errors.New("nothing to send")
	errWriteSize    = errors.New("Over 1 MiB · nothing was sent")
	errWriteOffline = errors.New("offline · write when connected")
)

type convBody struct {
	Project      ProjectID      `json:"project"`
	Conversation ConversationID `json:"conversation"`
}

func convFields(c ConvRef) convBody { return convBody{c.Project, c.ID} }

type requestID string

func requestIDFor(id WriteID) requestID {
	return requestID("r-" + strings.TrimPrefix(string(id), "w-"))
}

type attachmentBody struct {
	ID   SnapshotID `json:"id"`
	Name string     `json:"name"`
}

type inputBody struct {
	convBody
	Text        string             `json:"text"`
	RequestID   requestID          `json:"requestId"`
	Mode        InputMode          `json:"whenBusy,omitempty"`
	Attachments []attachmentBody   `json:"attachments,omitempty"`
	Image       *attachmentPayload `json:"image,omitempty"`
}

func encodeWrite(w Write, id WriteID, now int64) (Pending, error) {
	p := Pending{ID: id, At: Stamp{now, true}}
	var body any
	switch w := w.(type) {
	case InputWrite:
		if !utf8.ValidString(w.Text) || w.Mode != SendInput && w.Mode != Steer && w.Mode != FollowUp {
			return Pending{}, errWriteFields
		}
		p.Kind, p.Conv = "input", w.Conv
		fields, err := p.encodeInput(w)
		if err != nil {
			return Pending{}, err
		}
		body = fields
	case Start:
		if (w.Model == "") == (w.Workflow == "") || !thinkingLevel(w.Thinking) || (w.Workflow != "" && w.Thinking != "") {
			return Pending{}, errWriteFields
		}
		// A max-width conversation ID reserves space for the actual reply's ID.
		first, err := encodeWrite(w.input(ConvRef{w.Project, ^ConversationID(0)}), id, now)
		if err != nil {
			return Pending{}, err
		}
		if first.draft != "" {
			p.draft, p.captures = draftValue(w.input(ConvRef{Project: w.Project})), first.captures
			p.skipAttachmentTransfer = w.inline
		}
		p.Kind, p.Conv.Project = "create", w.Project
		body = struct {
			Project  ProjectID   `json:"project"`
			Workflow ExtensionID `json:"workflow,omitempty"`
			Model    ModelID     `json:"model,omitempty"`
		}{w.Project, w.Workflow, w.Model}
	case Stop:
		p.Kind, p.Conv = "stop", w.Conv
		body = convFields(w.Conv)
	case Continue:
		p.Kind, p.Conv = "continue", w.Conv
		body = struct {
			convBody
			RequestID requestID `json:"requestId"`
		}{convFields(w.Conv), requestIDFor(id)}
	case SetModel:
		if w.Model == "" || !thinkingLevel(w.Thinking) {
			return Pending{}, errWriteFields
		}
		p.Kind, p.Conv = "setModel", w.Conv
		body = struct {
			convBody
			Model    ModelID `json:"model"`
			Thinking string  `json:"thinkingLevel,omitempty"`
		}{convFields(w.Conv), w.Model, w.Thinking}
	case SetOptions:
		if w.Extension == "" || len(w.Patch) == 0 {
			return Pending{}, errWriteFields
		}
		patch := make(map[string]any, len(w.Patch))
		for key, v := range w.Patch {
			switch v.Kind {
			case NullScalar:
				patch[key] = nil
			case BoolScalar:
				patch[key] = v.Bool
			case StringScalar:
				patch[key] = v.Text
			case NumberScalar:
				patch[key] = json.Number(v.Number)
			default:
				return Pending{}, errWriteFields
			}
		}
		p.Kind, p.Conv.Project = "setOptions", w.Project
		body = struct {
			Project   ProjectID      `json:"project"`
			Extension ExtensionID    `json:"extension"`
			Patch     map[string]any `json:"patch"`
		}{w.Project, w.Extension, patch}
	case Bind:
		if !strings.HasPrefix(w.Workdir, "/") || slices.Contains(w.Extensions, "") {
			return Pending{}, errWriteFields
		}
		p.Kind, p.Conv.Project = "bind", w.Project
		body = struct {
			Project    ProjectID     `json:"project"`
			Workdir    string        `json:"workdir"`
			Extensions []ExtensionID `json:"extensions"`
		}{w.Project, w.Workdir, append([]ExtensionID{}, w.Extensions...)}
	case AddExtensions:
		return encodeExtensions("addExtensions", w.Project, w.Extensions, p)
	case RemoveExtensions:
		return encodeExtensions("removeExtensions", w.Project, w.Extensions, p)
	case PutAttachment:
		data, err := attachmentContent(w.Bytes)
		if err != nil || !validAttachmentProject(w.Project) || data.Kind().MIME() != w.MIME {
			return Pending{}, errWriteFields
		}
		p.Kind, p.Conv.Project = "putAttachment", w.Project
		body = attachmentUploadBody{w.Project, payloadOf(data)}
	default:
		return Pending{}, errWriteFields
	}
	return finishWriteBody(p, body)
}

func encodeExtensions(kind string, project ProjectID, extensions []ExtensionID, p Pending) (Pending, error) {
	if len(extensions) == 0 || slices.Contains(extensions, "") {
		return Pending{}, errWriteFields
	}
	p.Kind, p.Conv.Project = kind, project
	return finishWriteBody(p, struct {
		Project    ProjectID     `json:"project"`
		Extensions []ExtensionID `json:"extensions"`
	}{project, extensions})
}

func finishWriteBody(p Pending, value any) (Pending, error) {
	if p.Conv.Project == "" {
		return Pending{}, errWriteFields
	}
	switch p.Kind {
	case "input", "continue", "stop", "setModel":
		if p.Conv.ID == 0 {
			return Pending{}, errWriteFields
		}
	}
	b, err := json.Marshal(value)
	if err != nil {
		return Pending{}, errWriteFields
	}
	if p.Kind != "putAttachment" && len(b) > maxWriteBody || p.Kind == "putAttachment" && len(b) > attachmentWireLimit {
		return Pending{}, errWriteSize
	}
	p.body = string(b)
	return p, nil
}

func (w Start) input(conv ConvRef) InputWrite {
	return InputWrite{Conv: conv, Text: w.Text, Attachments: w.Attachments, Snapshots: w.Snapshots, inline: w.inline, fromStart: w.parent}
}

func thinkingLevel(level string) bool {
	switch level {
	case "", "off", "minimal", "low", "medium", "high", "xhigh", "max":
		return true
	}
	return false
}

func validSnapshotID(id SnapshotID) bool {
	if len(id) != 68 || (id[64:] != ".txt" && id[64:] != ".bin" && id[64:] != ".png") {
		return false
	}
	for _, r := range id[:64] {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}

func attachmentFields(refs []SnapshotRef) ([]attachmentBody, bool) {
	if len(refs) > maxSnapshots {
		return nil, false
	}
	var fields []attachmentBody
	for _, ref := range refs {
		if !validSnapshotID(ref.ID) || !validAttachmentName(ref.Name) {
			return nil, false
		}
		fields = append(fields, attachmentBody(ref))
	}
	return fields, true
}

func validAttachmentName(name string) bool {
	if !utf8.ValidString(name) || len(name) >= 2 && name[1] == ':' &&
		(name[0] >= 'a' && name[0] <= 'z' || name[0] >= 'A' && name[0] <= 'Z') {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if part == "" || part == "." || part == ".." || strings.ContainsFunc(part, func(r rune) bool {
			return r == '\\' || r < 32 || r >= 127 && r <= 159
		}) {
			return false
		}
	}
	return true
}

// ULID: 48 bits of milliseconds plus 80 random bits, with two zero pad bits
// before Crockford base32 encoding. The row ID is distinct from the private
// submission request ID. Both retain the same nonce across attempts.
func newWriteID(now int64) WriteID {
	const alphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	var raw [16]byte
	for i := 5; i >= 0; i-- {
		raw[i] = byte(now)
		now >>= 8
	}
	rand.Read(raw[6:])
	out := []byte("w-")
	var bits uint = 2
	var acc uint32
	for _, b := range raw {
		acc = acc<<8 | uint32(b)
		bits += 8
		for bits >= 5 {
			bits -= 5
			out = append(out, alphabet[(acc>>bits)&31])
		}
	}
	return WriteID(out)
}
