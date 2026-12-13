package client

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
)

type captureRecord struct {
	ID   SnapshotID `json:"id"`
	Name string     `json:"name"`
	Data *string    `json:"data"`
}

// Use the same representation for a private draft slot and the immutable
// selection persisted with an outbox write.
func captureValue(files []AttachmentSnapshot) string {
	if len(files) == 0 {
		return ""
	}
	records := make([]captureRecord, len(files))
	for i, f := range files {
		encoded := base64.StdEncoding.EncodeToString([]byte(f.Bytes()))
		records[i] = captureRecord{f.Ref().ID, f.Ref().Name, &encoded}
	}
	raw, _ := json.Marshal(records)
	return string(raw)
}

func readCaptures(project ProjectID, value string) ([]AttachmentSnapshot, error) {
	if value == "" {
		return nil, nil
	}
	var records []captureRecord
	if json.Unmarshal([]byte(value), &records) != nil || len(records) == 0 || len(records) > maxSnapshots {
		return nil, errAttachmentFiles
	}
	files := make([]AttachmentSnapshot, 0, len(records))
	remaining := maxSnapshotBytes
	for _, r := range records {
		if r.Data == nil || len(*r.Data) > base64.StdEncoding.EncodedLen(remaining) {
			return nil, errAttachmentFiles
		}
		data, err := decodeAttachmentBytes(*r.Data)
		if err != nil || len(data) > remaining {
			return nil, errAttachmentBytes
		}
		f, err := NewAttachmentSnapshot(project, r.Name, data)
		if err != nil || f.Ref().ID != r.ID {
			return nil, errAttachmentBytes
		}
		remaining -= len(data)
		files = append(files, f)
	}
	return files, nil
}

func (c *Client) captureKey(project ProjectID, slot string) ([32]byte, error) {
	if c.closed {
		return [32]byte{}, errWriteClosed
	}
	if c.env.Local.URL() == "" || !validAttachmentProject(project) || slot == "" {
		return [32]byte{}, errWriteFields
	}
	return sha256.Sum256([]byte(c.env.Local.Device() + "\x00" + string(project) + "\x00" + slot)), nil
}

// SaveCaptures replaces the entire private selection for this draft slot
// on the client thread. Use a stable slot per draft and reuse it on reopen.
// An empty list discards the slot. Neither saving nor discarding calls Tau.
func (c *Client) SaveCaptures(project ProjectID, slot string, files []AttachmentSnapshot) error {
	key, err := c.captureKey(project, slot)
	if err != nil {
		return err
	}
	if err := checkCaptures(project, files); err != nil {
		return err
	}
	var data []byte
	if len(files) != 0 {
		data = []byte(captureValue(files))
	}
	if err := c.env.Local.WriteCapture(key, data); err != nil {
		return errCaptureSave
	}
	return nil
}

// LoadCaptures returns the exact private selection, or nil for an empty slot.
func (c *Client) LoadCaptures(project ProjectID, slot string) ([]AttachmentSnapshot, error) {
	key, err := c.captureKey(project, slot)
	if err != nil {
		return nil, err
	}
	data, err := c.env.Local.ReadCapture(key)
	if err != nil {
		return nil, errAttachmentRead
	}
	return readCaptures(project, string(data))
}
