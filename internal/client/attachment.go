package client

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image/png"
	"strings"
	"unicode/utf8"
)

type AttachmentKind uint8

const (
	AttachmentPNG AttachmentKind = iota + 1
	AttachmentText
	AttachmentBinary
)

func (k AttachmentKind) MIME() string {
	switch k {
	case AttachmentPNG:
		return "image/png"
	case AttachmentText:
		return "text/plain"
	case AttachmentBinary:
		return "application/octet-stream"
	default:
		return ""
	}
}

func (k AttachmentKind) extension() string {
	switch k {
	case AttachmentPNG:
		return ".png"
	case AttachmentText:
		return ".txt"
	default:
		return ".bin"
	}
}

// AttachmentData is immutable validated binary data, not base64 or a path.
type AttachmentData struct {
	id   SnapshotID
	kind AttachmentKind
	data string
}

func (a AttachmentData) ID() SnapshotID       { return a.id }
func (a AttachmentData) Kind() AttachmentKind { return a.kind }
func (a AttachmentData) Bytes() string        { return a.data }

// AttachmentSnapshot is a selected local file (or pasted image) in one
// project. Mutating the source after capture cannot affect the snapshot.
type AttachmentSnapshot struct {
	content AttachmentData
	project ProjectID
	name    string
}

func (a AttachmentSnapshot) Project() ProjectID   { return a.project }
func (a AttachmentSnapshot) Ref() SnapshotRef     { return SnapshotRef{a.content.ID(), a.name} }
func (a AttachmentSnapshot) Kind() AttachmentKind { return a.content.Kind() }
func (a AttachmentSnapshot) Bytes() string        { return a.content.Bytes() }

var (
	errAttachmentBytes         = errors.New("invalid attachment bytes or media type")
	errAttachmentFiles         = errors.New("use at most 128 attachments and 16 MiB total in the selected project")
	errAttachmentImage         = errors.New("the current model does not advertise image input")
	errAttachmentLegacy        = errors.New("this server accepts text files and one small inline PNG only")
	errAttachmentDiscovery     = errors.New("attachment capabilities are not known yet")
	errAttachmentUnknownCreate = errors.New("an earlier start with attachments for this project is unresolved")
	errAttachmentRead          = errors.New("could not read a valid attachment from this project")
	errAttachmentReceipt       = errors.New("the server returned the wrong attachment ID")
	errAttachmentInterrupted   = errors.New("attachment transfer was interrupted; the submission was not sent")
	errCaptureSave             = errors.New("could not save the device attachment draft")
)

func NewAttachmentSnapshot(project ProjectID, name, data string) (AttachmentSnapshot, error) {
	if !validAttachmentProject(project) || !validAttachmentName(name) {
		return AttachmentSnapshot{}, errWriteFields
	}
	content, err := attachmentContent(data)
	if err != nil {
		return AttachmentSnapshot{}, err
	}
	return AttachmentSnapshot{content, project, name}, nil
}

// ParseAttachmentSource accepts exactly the captured-image link scheme.
// The returned ID still needs the project of the document containing it.
func ParseAttachmentSource(source string) (SnapshotID, bool) {
	s, ok := strings.CutPrefix(source, "attachment:")
	id := SnapshotID(s)
	if !ok || !validSnapshotID(id) {
		return "", false
	}
	return id, true
}

func validAttachmentProject(project ProjectID) bool {
	if len(project) == 0 || len(project) > 63 || project[0] == '-' {
		return false
	}
	for _, c := range project {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

const pngSignature = "\x89PNG\r\n\x1a\n"

func attachmentContent(data string) (AttachmentData, error) {
	if len(data) > maxSnapshotBytes {
		return AttachmentData{}, errAttachmentFiles
	}
	kind := AttachmentBinary
	switch {
	case strings.HasPrefix(data, pngSignature):
		if !validStaticPNG(data) {
			return AttachmentData{}, errAttachmentBytes
		}
		kind = AttachmentPNG
	case utf8.ValidString(data) && !strings.ContainsRune(data, 0):
		kind = AttachmentText
	}
	id := SnapshotID(fmt.Sprintf("%x%s", sha256.Sum256([]byte(data)), kind.extension()))
	return AttachmentData{id, kind, data}, nil
}

// Go's PNG decoder checks pixels and critical chunks, but ignores animation
// metadata and does not require EOF after IEND. Check the whole container and
// cap dimensions before decoding pixels (the host uses the same pixel cap).
func validStaticPNG(data string) bool {
	if len(data) < 33 || data[8:16] != "\x00\x00\x00\x0dIHDR" {
		return false
	}
	dim := []byte(data[16:24])
	w, h := uint64(binary.BigEndian.Uint32(dim)), uint64(binary.BigEndian.Uint32(dim[4:]))
	if w*h == 0 || w*h > 16<<20 {
		return false
	}
	for rest := data[8:]; len(rest) >= 12; {
		n := uint64(binary.BigEndian.Uint32([]byte(rest[:4])))
		if n > uint64(len(rest)-12) {
			return false
		}
		end := 8 + int(n)
		if crc32.ChecksumIEEE([]byte(rest[4:end])) != binary.BigEndian.Uint32([]byte(rest[end:end+4])) {
			return false
		}
		switch rest[4:8] {
		case "acTL", "fcTL", "fdAT":
			return false
		case "IEND":
			if n != 0 || len(rest) != end+4 {
				return false
			}
			_, err := png.Decode(strings.NewReader(data))
			return err == nil
		}
		rest = rest[end+4:]
	}
	return false
}

func checkCaptures(project ProjectID, files []AttachmentSnapshot) error {
	if !validAttachmentProject(project) || len(files) > maxSnapshots {
		return errAttachmentFiles
	}
	n := 0
	for _, f := range files {
		if f.Project() != project || f.Ref().ID == "" {
			return errAttachmentFiles
		}
		n += len(f.Bytes())
		if n > maxSnapshotBytes {
			return errAttachmentFiles
		}
	}
	return nil
}

const attachmentWireLimit = 24 << 20

func decodeAttachmentBytes(data string) (string, error) {
	enc := base64.StdEncoding.Strict()
	if len(data) > enc.EncodedLen(maxSnapshotBytes) || strings.ContainsAny(data, "\r\n") {
		return "", errAttachmentBytes
	}
	b, err := enc.DecodeString(data)
	if err != nil || len(b) > maxSnapshotBytes {
		return "", errAttachmentBytes
	}
	return string(b), nil
}
