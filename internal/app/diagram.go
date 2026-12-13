package app

import (
	"errors"
	"fmt"
	"image/color"
	"math"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"tuios.dev/sketch"
)

// diagram is the Markdown Code["mermaid"] hook. The getters are read in
// bindings: pass the current Ember variant and the usable text column width
// in DIPs (reading measure, decision basis, or the padded peek).
func diagram(variant func() Variant, columnWidth func() float32, fallback func(int) string) func(*markdown.CodeBlockView) {
	muted := style.TextColor(func() style.Color { return variant().Color("fg.muted") })
	small := Type("ui.small").Style()
	return func(b *markdown.CodeBlockView) {
		ui.Show(b.Open, func() {
			markdown.DefaultCodeBlock(b)
		}, func() {
			rendered := ui.NewMemo(func() drawn {
				code := b.Code()
				if fallback != nil {
					if note := fallback(b.SourceLine()); note != "" {
						return drawn{note: note}
					}
				}
				return draw(code, columnWidth(), variant())
			})
			ui.Show(func() bool { return rendered.Get().svg != nil }, func() {
				ui.Column().Role(ui.RoleGroup).Label("Code, " + b.Language).Children(func() {
					ui.Row().Style(style.Align(style.Center)).Children(func() {
						ui.Text(b.Language).Style(small, muted).Unselectable()
						ui.Spacer()
						b.CopyButton()
					})
					ui.Image(func() ui.ImageSource { return rendered.Get().svg }).
						Style(style.AlignSelf(style.Start), style.MaxWidth(style.Percent(100)),
							style.Width(func() float32 { return rendered.Get().width }),
							style.Height(func() float32 { return rendered.Get().height })).
						Label("Mermaid diagram")
				})
			}, func() {
				markdown.DefaultCodeBlock(b)
				diagramFailureReason(func() string { return rendered.Get().note }, muted)
			})
		})
	}
}

func diagramFailureReason(reason func() string, muted style.Attr) {
	ui.Text(reason).Style(Type("ui.small").Style(), muted).Unselectable()
}

const unsafeDiagramSource = "diagram not drawn · source contains hidden or control characters"

const drawingNotShown = "diagram not drawn · the drawing couldn't be shown"

type drawn struct {
	svg           *ui.SVG
	width, height float32
	note          string
}

func draw(code string, width float32, variant Variant) drawn {
	out, err := diagramSVG(code, width, variant)
	if err != nil {
		return drawn{note: notDrawn(err)}
	}
	svg, err := ui.ParseSVG([]byte(out.Data))
	if err != nil {
		return drawn{note: notDrawn(err)}
	}
	w, h := svg.Size()
	if !positiveFinite(w) || !positiveFinite(h) {
		return drawn{note: drawingNotShown}
	}
	if positiveFinite(width) && w > width {
		h *= width / w
		w = width
	}
	return drawn{svg: svg, width: w, height: h}
}

func positiveFinite(x float32) bool { return x > 0 && x <= math.MaxFloat32 }

func diagramSVG(code string, width float32, variant Variant) (sketch.SVG, error) {
	off := false
	opt := sketch.RenderOptions{
		Theme:         sketchTheme(variant),
		Links:         &off,
		Images:        &off,
		AutoDirection: &off, // preserve the author's direction when fitting the column
		Limit:         50_000,
		MaxEdges:      5_000,
		OutputLimit:   4_000_000,
	}
	if positiveFinite(width) {
		maxWidth := float64(width)
		opt.MaxWidth = &maxWidth
	}
	return sketch.Render(code, opt)
}

func sketchTheme(v Variant) *sketch.Theme {
	c := func(token string) color.Color {
		s := v.Color(token)
		return color.NRGBA{R: s.R, G: s.G, B: s.B, A: s.A}
	}
	return &sketch.Theme{
		Bg:         color.Transparent,
		Fg:         c("fg.default"),
		Muted:      c("fg.muted"),
		Line:       c("rule.focus"),
		Border:     c("rule.focus"),
		Surface:    c("surface.code"),
		SurfaceAlt: c("surface.sunken"),
		Accent:     c("state.attn"),
		Critical:   c("text.failed"),
		Series: [8]color.Color{
			c("kind.you"), c("kind.literal"), c("text.ok"), c("text.failed"),
			c("kind.worker"), c("kind.code"), c("kind.link"), c("fg.alt"),
		},
		Font:     Type("prose").Family,
		FontMono: Type("mono").Family,
	}
}

func notDrawn(err error) string {
	const lead = "diagram not drawn · "
	var e *sketch.Error
	if errors.As(err, &e) {
		switch e.Code {
		case sketch.CodeSyntax:
			if e.Line > 0 && e.Column > 0 {
				return fmt.Sprintf("%ssyntax error at line %d, column %d", lead, e.Line, e.Column)
			}
			return lead + "syntax error"
		case sketch.CodeSemantic:
			return lead + "the diagram isn't valid"
		case sketch.CodeLimit:
			return lead + "too large to draw"
		case sketch.CodeUnsupported:
			if e.Type != "" {
				return lead + e.Type + " diagrams aren't drawn here"
			}
			return lead + "no diagram type found"
		}
	}
	return drawingNotShown
}
