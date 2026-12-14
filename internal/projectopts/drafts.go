// Package projectopts owns the Project option rules and local draft data. It
// does not read or write storage, send requests or mount native controls.
package projectopts

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"tau/internal/client"
)

type fieldID struct {
	project client.ProjectID
	key     client.OptionKey
}

type draft struct {
	value  client.Scalar
	rev    uint64
	secret bool
}

// Drafts is an immutable snapshot, with a usable empty zero value. A caller
// may publish it reactively without exposing draft values or revision maps.
type Drafts struct {
	fields map[fieldID]draft
	serial uint64
}

// WithEdit returns the next snapshot and whether this edit calls for a device
// save. Even an identical edit gets a new revision while a patch is in flight.
func (d Drafts) WithEdit(project client.ProjectID, op client.Option, value client.Scalar) (Drafts, bool) {
	fields := make(map[fieldID]draft, len(d.fields)+1)
	maps.Copy(fields, d.fields)
	d.serial++
	secret := op.Format == "secret"
	fields[fieldID{project, op.Key}] = draft{value: value, rev: d.serial, secret: secret}
	d.fields = fields
	return d, !secret
}

func (d Drafts) Count(project client.ProjectID, ext client.ExtensionID) int {
	n := 0
	for id := range d.fields {
		if id.project == project && (ext == "" || id.key.Extension == ext) {
			n++
		}
	}
	return n
}

// Keep this explicit document distinct from both the in-memory map and the
// client's private exact-body write journal. A secret reset is memory-only too.
type document struct {
	Drafts []keptDraft `json:"drafts"`
}

type keptDraft struct {
	Project client.ProjectID   `json:"project"`
	Ext     client.ExtensionID `json:"extension"`
	Name    string             `json:"key"`
	Value   client.Scalar      `json:"value"`
}

func Decode(raw []byte) (Drafts, error) {
	var saved document
	if err := json.Unmarshal(raw, &saved); err != nil {
		return Drafts{}, err
	}
	d := Drafts{fields: make(map[fieldID]draft, len(saved.Drafts))}
	for _, ds := range saved.Drafts {
		if ds.Project == "" || ds.Ext == "" || ds.Name == "" || ds.Value.Kind < client.NullScalar || ds.Value.Kind > client.NumberScalar {
			continue
		}
		d.serial++
		d.fields[fieldID{ds.Project, client.OptionKey{Extension: ds.Ext, Name: ds.Name}}] = draft{value: ds.Value, rev: d.serial}
	}
	return d, nil
}

func (d Drafts) Encode(projects []client.Project) []byte {
	var keep []keptDraft
	for id, field := range d.fields {
		if field.secret {
			continue
		}
		// A refreshed schema may newly identify a previously non-secret field.
		if i := slices.IndexFunc(projects, func(p client.Project) bool { return p.ID == id.project }); i >= 0 {
			if op, ok := FindField(projects[i], id.key); ok && op.Format == "secret" {
				continue
			}
		}
		keep = append(keep, keptDraft{id.project, id.key.Extension, id.key.Name, field.value})
	}
	slices.SortFunc(keep, func(a, b keptDraft) int {
		if a.Project != b.Project {
			return strings.Compare(string(a.Project), string(b.Project))
		}
		if a.Ext != b.Ext {
			return strings.Compare(string(a.Ext), string(b.Ext))
		}
		return strings.Compare(a.Name, b.Name)
	})
	raw, _ := json.Marshal(document{Drafts: keep})
	return raw
}

// Patch is one typed write and its receipt evidence. The evidence contains no
// draft values and matches revisions, not the server's echoed values.
type Patch struct {
	Write   client.SetOptions
	Receipt Receipt
}

type Receipt struct {
	id      client.WriteID
	project client.ProjectID
	ext     client.ExtensionID
	fields  map[string]uint64
}

// Sent binds the evidence to the ID returned by the client, after Send succeeds.
func (r Receipt) Sent(id client.WriteID) Receipt {
	r.id = id
	return r
}

// Patches plans one write per available, idle extension in extension order.
// The second result reports stale or unavailable drafts in idle extensions.
func (d Drafts) Patches(pr client.Project, busy func(client.ExtensionID) bool) ([]Patch, bool) {
	byExtension := make(map[client.ExtensionID]Patch)
	unavailable := false
	for id, field := range d.fields {
		if id.project != pr.ID || busy(id.key.Extension) {
			continue
		}
		op, found := AvailableField(pr, id.key)
		if !found || (op.Format == "secret") != field.secret {
			unavailable = true
			continue
		}
		ext := id.key.Extension
		patch, ok := byExtension[ext]
		if !ok {
			patch = Patch{
				Write:   client.SetOptions{Project: pr.ID, Extension: ext, Patch: make(map[string]client.Scalar)},
				Receipt: Receipt{project: pr.ID, ext: ext, fields: make(map[string]uint64)},
			}
			byExtension[ext] = patch
		}
		patch.Write.Patch[id.key.Name] = field.value
		patch.Receipt.fields[id.key.Name] = field.rev
	}
	var patches []Patch
	for _, ext := range slices.Sorted(maps.Keys(byExtension)) {
		patches = append(patches, byExtension[ext])
	}
	return patches, unavailable
}

// Acknowledge applies only the bound successful write. True means the shell
// should save the resulting snapshot, even when every revision has since changed.
func (d Drafts) Acknowledge(r Receipt, row client.Pending) (Drafts, bool) {
	if len(r.fields) == 0 || r.id == "" || r.id != row.ID || row.State != client.WriteDone {
		return d, false
	}
	d.fields = maps.Clone(d.fields)
	for name, rev := range r.fields {
		id := fieldID{r.project, client.OptionKey{Extension: r.ext, Name: name}}
		if d.fields[id].rev == rev {
			delete(d.fields, id)
		}
	}
	return d, true
}
