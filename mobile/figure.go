package main

import (
	"strings"

	"github.com/egoist/mygo/ui/markdown/parser"

	"tau/internal/client"
	"tau/internal/content"
)

type decisionFigure struct {
	id    client.SnapshotID
	label string
}

type inlineDecisionFigure struct {
	decisionFigure
	caption string
}

// Only a whole image paragraph can replace a passage's prose. In particular,
// a link to the same snapshot is inspectable but must not prefetch its bytes.
func standaloneFigure(doc *parser.Document, i int) inlineDecisionFigure {
	if doc.Block(i).Kind != parser.Paragraph {
		return inlineDecisionFigure{}
	}
	in := doc.Inlines(i)
	if len(in) == 0 || in[0].Kind != parser.Image || in[0].Next != len(in) {
		return inlineDecisionFigure{}
	}
	if id := publishedPNG(in[0]); id != "" {
		alt := figureAlt(in[1:])
		return inlineDecisionFigure{namedFigure(id, alt), content.Escape(alt)}
	}
	return inlineDecisionFigure{}
}

func publishedPNG(n parser.Inline) client.SnapshotID {
	if id, ok := client.ParseAttachmentSource(n.Dest); !n.Pending && ok && strings.HasSuffix(string(id), ".png") {
		return id
	}
	return ""
}

func figureAlt(in []parser.Inline) string {
	return strings.Join(strings.Fields(parser.PlainText(in)), " ")
}

func namedFigure(id client.SnapshotID, alt string) decisionFigure {
	label := content.Plain(alt)
	if label == "" {
		label = "Published figure"
	}
	return decisionFigure{id, label}
}

// Inspect only figures in parsed Markdown, never text resembling a URL in
// code or raw HTML. The full document resolves reference-style images too.
func passageFigures(doc *parser.Document, i int) []decisionFigure {
	var figures []decisionFigure
	seen := make(map[client.SnapshotID]bool)
	var visit func(int)
	visit = func(i int) {
		in := doc.Inlines(i)
		for j, n := range in {
			if n.Kind != parser.Image && n.Kind != parser.Link {
				continue
			}
			id := publishedPNG(n)
			if id == "" || seen[id] {
				continue
			}
			figures = append(figures, namedFigure(id, figureAlt(in[j+1:n.Next])))
			seen[id] = true
		}
		for child := range doc.Children(i) {
			visit(child)
		}
	}
	visit(i)
	return figures
}
