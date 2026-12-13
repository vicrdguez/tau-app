package main

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"tau/internal/client"
	"tau/internal/content"
)

type decisionFigure struct {
	id    client.SnapshotID
	label string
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
			id, ok := client.ParseAttachmentSource(n.Dest)
			if !ok || !strings.HasSuffix(string(id), ".png") || seen[id] {
				continue
			}
			label := content.Plain(strings.Join(strings.Fields(parser.PlainText(in[j+1:n.Next])), " "))
			if label == "" {
				label = "Published figure"
			}
			figures = append(figures, decisionFigure{id, label})
			seen[id] = true
		}
		for child := range doc.Children(i) {
			visit(child)
		}
	}
	visit(i)
	return figures
}

func (p *decisionReader) figureView(f decisionFigure, panel ui.Element) {
	close := func() { p.figure.Set(decisionFigure{}) }
	bitmap, failed := ui.NewSignal[*ui.Bitmap](nil), ui.NewSignal(false)
	c := ui.Current()
	var release func()
	active := true
	c.Post(func() {
		if !active {
			return
		}
		// The route supplies the project; the source supplies only a validated
		// immutable attachment ID. No URL loader or local file access.
		cancel, err := p.a.client.GetAttachment(p.ref.Project, f.id, func(data client.AttachmentData, err error) {
			if err != nil || data.Kind() != client.AttachmentPNG {
				failed.Set(true)
				return
			}
			img, err := ui.DecodeBitmap([]byte(data.Bytes()))
			if err != nil {
				failed.Set(true)
				return
			}
			bitmap.Set(img)
		})
		if err != nil {
			failed.Set(true)
			return
		}
		release = cancel
	})
	ui.OnCleanup(func() {
		active = false
		if release != nil {
			release()
		}
	})
	phoneDecisionSheet(panel, "Published figure", 540, close).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			ui.Text(f.label).Role(ui.RoleHeading).Style(style.FontSize(19), style.Grow(1), style.MinWidth(0), style.MaxLines(2))
			decisionAction("Close", close)
		})
		ui.Dynamic(func() {
			switch img := bitmap.Get(); {
			case img != nil:
				ui.Image(img).Label("Published image: "+f.label).Style(style.Width(style.Fill), style.Grow(1), style.Basis(0), style.MinHeight(0))
			case failed.Get():
				errorLine("Couldn't load this figure from " + string(p.ref.Project) + ".")
			default:
				noticeText("Loading published figure…")
			}
		})
	})
}
