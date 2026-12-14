package main

import (
	"encoding/json"
	"slices"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/local"
)

type startDraft struct {
	Choice startChoice    `json:"choice"`
	Text   string         `json:"text,omitempty"`
	Create client.WriteID `json:"create,omitempty"`
}

type startDrafts struct {
	// The preview profile seeds these fields using the device document.
	LastProject  client.ProjectID                 `json:"lastProject,omitempty"`
	LastWorkflow map[client.ProjectID]startChoice `json:"lastWorkflow,omitempty"`
	StartDraft   json.RawMessage                  `json:"startDraft,omitempty"`
	Drafts       map[client.ProjectID]startDraft  `json:"drafts,omitempty"`
}

func (d startDrafts) get(project client.ProjectID) startDraft {
	if draft, ok := d.Drafts[project]; ok {
		return draft
	}
	return startDraft{Choice: d.LastWorkflow[project]}
}

type composerDraft struct {
	Target client.ConvRef `json:"target"`
	Text   string         `json:"text"`
}

type composerDrafts struct {
	Drafts []composerDraft `json:"drafts"`
}

func loadDrafts[T any](server local.Server, doc local.Document) (T, error) {
	var value T
	raw, err := server.Read(doc)
	if err == nil && raw != nil {
		err = json.Unmarshal(raw, &value)
	}
	return value, err
}

func saveDrafts[T any](server local.Server, doc local.Document, value T) error {
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return server.Write(doc, b)
}

func (a *app) keepStart(project client.ProjectID, draft startDraft) error {
	drafts, err := loadDrafts[startDrafts](a.server, local.Start)
	if err != nil {
		return err
	}
	if drafts.Drafts == nil {
		drafts.Drafts = make(map[client.ProjectID]startDraft)
	}
	drafts.Drafts[project] = draft
	return saveDrafts(a.server, local.Start, drafts)
}

func (d *composerDrafts) get(ref client.ConvRef) (int, string) {
	for i, draft := range d.Drafts {
		if draft.Target == ref {
			return i, draft.Text
		}
	}
	return -1, ""
}

func (a *app) keepComposer(ref client.ConvRef, text string) error {
	doc, err := loadDrafts[composerDrafts](a.server, local.ComposerDrafts)
	if err != nil {
		return err
	}
	i, old := doc.get(ref)
	if old == text {
		return nil
	}
	switch {
	case text == "":
		doc.Drafts = slices.Delete(doc.Drafts, i, i+1)
	case i == -1:
		doc.Drafts = append(doc.Drafts, composerDraft{Target: ref, Text: text})
	default:
		doc.Drafts[i].Text = text
	}
	return saveDrafts(a.server, local.ComposerDrafts, doc)
}

// Consume success for the matching saved prompt even if its form went away.
// This observes the client's outbox; it neither opens routes nor sends input.
func (a *app) observeWork() {
	completed := a.model.SelectFunc(func(m *client.Model) []client.Pending {
		var done []client.Pending
		for _, p := range m.Outbox {
			if p.Kind == "create" && p.State == client.WriteDone {
				done = append(done, p)
			}
		}
		return done
	}, slices.Equal)
	ui.WatchFunc(completed.Get, func(done, _ []client.Pending) {
		if len(done) == 0 {
			return
		}
		drafts, err := loadDrafts[startDrafts](a.server, local.Start)
		if err != nil {
			return // shown on the next Start form, don't replace an unreadable file
		}
		for _, p := range done {
			project := p.Conv.Project
			if d := drafts.Drafts[project]; d.Create == p.ID {
				d.Text, d.Create = "", ""
				// A failed cleanup leaves the old ID in place, so Start can
				// continue to recognize this as a submitted prompt.
				_ = a.keepStart(project, d)
			}
		}
	}, slices.Equal)
}
