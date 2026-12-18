package app

import (
	"errors"
	"slices"

	"tau/internal/attachfiles"
	"tau/internal/client"
)

const startAttachmentSlot = "start"

var errAttachmentDraft = errors.New("The attachment draft could not be saved on this device.")
var errAttachmentMissing = errors.New("Device copy unavailable · remove the attachment or restore the draft before sending.")

type attachmentDraftSlot struct {
	client  *client.Client
	project client.ProjectID
	name    string
}

func captureRefs(files []client.AttachmentSnapshot) []client.SnapshotRef {
	out := make([]client.SnapshotRef, 0, len(files))
	for _, file := range files {
		out = append(out, file.Ref())
	}
	return out
}

func selectAttachmentCaptures(refs []client.SnapshotRef, files []client.AttachmentSnapshot) ([]client.AttachmentSnapshot, error) {
	var out []client.AttachmentSnapshot
	for _, ref := range refs {
		i := slices.IndexFunc(files, func(file client.AttachmentSnapshot) bool { return file.Ref() == ref })
		if i < 0 {
			return nil, errAttachmentMissing
		}
		out = append(out, files[i])
	}
	return out, nil
}

func (d attachmentDraftSlot) read(refs []client.SnapshotRef) ([]client.AttachmentSnapshot, error) {
	if len(refs) == 0 {
		return nil, nil
	}
	files, err := d.client.LoadCaptures(d.project, d.name)
	if err != nil {
		return nil, err
	}
	return selectAttachmentCaptures(refs, files)
}

func (d attachmentDraftSlot) add(refs []client.SnapshotRef, selected []attachfiles.Snapshot, save func([]client.SnapshotRef) error) error {
	old, err := d.read(refs)
	if err != nil {
		return err
	}
	count, size := len(old)+len(selected), 0
	for _, f := range old {
		size += len(f.Bytes())
	}
	for _, f := range selected {
		size += len(f.Bytes)
	}
	if count > attachfiles.MaxFiles || size > attachfiles.MaxBytes {
		return errors.New("Use at most 128 attachments and 16 MiB in this draft.")
	}
	files := slices.Clone(old)
	for _, file := range selected {
		f, err := client.NewAttachmentSnapshot(d.project, file.Name, file.Bytes)
		if err != nil {
			return err
		}
		files = append(files, f)
	}
	if err := d.client.SaveCaptures(d.project, d.name, files); err != nil {
		return err
	}
	// Save bytes before publishing references. A crash between the two
	// saves leaves extra bytes, not a draft that appears safe to send.
	if err := save(captureRefs(files)); err != nil {
		return errors.Join(err, d.client.SaveCaptures(d.project, d.name, old))
	}
	return nil
}

func (d attachmentDraftSlot) remove(refs []client.SnapshotRef, i int, save func([]client.SnapshotRef) error) error {
	next := slices.Delete(slices.Clone(refs), i, i+1)
	// Let the user remove a broken reference too. Reclaim the bytes when
	// the remaining refs can be resolved, or when the draft becomes empty.
	if err := save(next); err != nil {
		return err
	}
	files, err := d.read(next)
	if err != nil {
		return nil
	}
	return d.client.SaveCaptures(d.project, d.name, files)
}
