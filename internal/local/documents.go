package local

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"unicode/utf8"
)

// Document names are fixed, not paths supplied by callers. Each holds one
// whole, private JSON snapshot. Callers own the meaning of their data (in
// particular, the client alone encodes and decodes the outbox's exact bodies).
type Document string

const (
	Outbox         Document = "outbox.json"
	Workspace      Document = "workspace.json"
	ComposerDrafts Document = "composer-drafts.json"
	Notes          Document = "decision-notes.json"
	Places         Document = "places.json"
	Metrics        Document = "metrics.json"
	Start          Document = "start.json"
	Home           Document = "home.json" // hidden faults and failed runs, and the since-you-left base
	Labels         Document = "labels.json"
	Jumps          Document = "jumps.json"
	ProjectOptions Document = "project-options.json"
)

// Read returns a detached snapshot, or nil for a missing document. Unreadable
// or invalid documents are errors, not empty defaults.
func (s Server) Read(doc Document) ([]byte, error) {
	if !doc.validName() {
		return nil, errors.New("local: unknown document")
	}
	data, err := s.profile.store.read(slug(s.url), string(doc))
	if err != nil || data == nil {
		return nil, err
	}
	if err := doc.validate(data); err != nil {
		return nil, err
	}
	return data, nil
}

// Write persists the exact bytes before returning nil. For write-before-send,
// the client must not send until this call succeeds. A sync error can be
// reported after replacement; the caller still must not send. Existing
// unreadable or invalid snapshots are never replaced.
func (s Server) Write(doc Document, data []byte) error {
	if !doc.validName() {
		return errors.New("local: unknown document")
	}
	if err := doc.validate(data); err != nil {
		return err
	}
	if _, err := s.Read(doc); err != nil {
		return err
	}
	return s.profile.store.write(slug(s.url), string(doc), data)
}

func (doc Document) validName() bool {
	switch doc {
	case Outbox, Workspace, ComposerDrafts, Notes, Places, Metrics, Start, Home, Labels, Jumps, ProjectOptions:
		return true
	}
	return false
}

func (doc Document) validate(data []byte) error {
	trim := bytes.TrimSpace(data)
	if utf8.Valid(data) && json.Valid(data) && (trim[0] == '{' || (doc == Outbox || doc == Jumps) && trim[0] == '[') &&
		(doc != Metrics || validMetrics(data)) {
		return nil
	}
	return fmt.Errorf("local: invalid %s", doc)
}

// The Metrics board needs to distinguish not-yet-pinned from a damaged
// metrics.json. Check its local shape without re-encoding or normalizing pins.
func validMetrics(data []byte) bool {
	type plot struct{ Stat, Mark string }
	type chart struct {
		Project, Metric string
		Range           *string
		By              *string
		Filters         map[string]json.RawMessage
		Plot            *plot
	}
	var board struct {
		Pins     []*chart
		Unpinned *chart
	}
	if json.Unmarshal(data, &board) != nil || board.Pins == nil {
		return false
	}
	valid := func(c *chart) bool {
		if c.Project == "" || c.Metric == "" {
			return false
		}
		if c.Range != nil && *c.Range != "1h" && *c.Range != "24h" && *c.Range != "7d" {
			return false
		}
		for _, filter := range c.Filters {
			if !validFilter(filter) {
				return false
			}
		}
		if c.Plot != nil {
			switch c.Plot.Stat {
			case "total", "count", "mean", "min", "max":
			default:
				return false
			}
			switch c.Plot.Mark {
			case "bars", "line", "band":
			default:
				return false
			}
		}
		return true
	}
	for _, c := range board.Pins {
		if c == nil || !valid(c) {
			return false
		}
	}
	return board.Unpinned == nil || valid(board.Unpinned)
}

func validFilter(value json.RawMessage) bool {
	scalar := func(v json.RawMessage) bool {
		// RawMessages from the decoder are already valid JSON, with any
		// whitespace outside the value excluded.
		return v[0] != 'n' && v[0] != '{' && v[0] != '['
	}
	if value[0] != '[' {
		return scalar(value)
	}
	var all []json.RawMessage
	if json.Unmarshal(value, &all) != nil {
		return false
	}
	for _, v := range all {
		if !scalar(v) {
			return false
		}
	}
	return true
}
