package main

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"

	"github.com/egoist/mygo/ui/markdown/parser"

	"tau/internal/client"
	"tau/internal/content"
)

// A draft needs both the server's basis entry and the exact source. A
// reused entry ID, even with the same block text, cannot acquire old notes.
type decisionDraftKey struct {
	Ref   client.DecisionRef
	Entry client.EntryID
	Hash  string
}

type decisionBasis struct {
	key      decisionDraftKey
	family   decisionDraftFamily
	source   string
	passages []decisionPassage
}

// The zero target means the whole document; all other targets name exact
// half-open byte ranges in the source, including any original CRLFs.
type noteTarget struct{ Start, End int }

type decisionPassage struct {
	target  noteTarget
	inline  inlineDecisionFigure
	figures []decisionFigure
}

func newDecisionBasis(row client.Decision) *decisionBasis {
	if !row.HasText {
		return nil
	}
	sum := sha256.Sum256([]byte(row.Text))
	basis := &decisionBasis{
		key:    decisionDraftKey{row.Ref, row.Basis, hex.EncodeToString(sum[:])},
		family: decisionDraftFamily{row.Conv.ID, row.Subject}, source: row.Text,
	}
	doc := parser.New(content.MarkdownExtensions)
	doc.Set(basis.source)
	for p := range content.Passages(doc) {
		basis.passages = append(basis.passages, decisionPassage{
			target: noteTarget(p.ByteSpan), inline: standaloneFigure(doc, p.Block), figures: passageFigures(doc, p.Block),
		})
	}
	return basis
}

func (b *decisionBasis) has(target noteTarget) bool {
	return b != nil && b.key.Entry != 0 && (target == (noteTarget{}) ||
		slices.ContainsFunc(b.passages, func(p decisionPassage) bool { return p.target == target }))
}

func (b *decisionBasis) quote(target noteTarget) string { return b.source[target.Start:target.End] }
