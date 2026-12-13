package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
	"github.com/egoist/mygo/ui/syntax"

	"tau/internal/content"
)

type MarkdownKind uint8

const (
	MarkdownTranscript MarkdownKind = iota
	MarkdownRecord
	MarkdownBasis
	MarkdownPeek
	MarkdownInput
	MarkdownThinking
)

// Done selects a native Stream instead of a View for a non-basis surface.
// Clipped says the caller already cut the source at the display line limit.
// ConfirmLink opens the guarded URL confirmation for a native click or gx.
type MarkdownOptions struct {
	Kind        MarkdownKind
	Variant     func() Variant
	Done        func() bool
	Clipped     bool
	ColumnWidth func() float32
	ConfirmLink func(string)
	Passages    func() []MarkdownPassage
	Figure      func(MarkdownFigure)
	// BelowBlock gets the ordered source blocks even before their views mount.
	BelowBlock func(block MarkdownBlock, sourceBlocks func() []MarkdownBlock)
}

type MarkdownSurface struct {
	Element ui.Element

	opts     MarkdownOptions
	read     func() string
	document func() []MarkdownBlock
	basis    func() []MarkdownBlock
}

const markdownExtensions = content.MarkdownExtensions

func MountMarkdown(source func() string, opts MarkdownOptions) *MarkdownSurface {
	if opts.Variant == nil {
		opts.Variant = func() Variant { return defaultVariant }
	}
	s := &MarkdownSurface{opts: opts, read: source}
	s.Element = ui.Themed(func() *ui.Theme { return markdownPalette(opts.Variant()) }).
		Style(style.Background(style.Transparent), style.MinWidth(0))
	width := opts.ColumnWidth
	if width == nil {
		size := s.Element.Size()
		width = func() float32 { return size.Get().Width }
	}
	options := func(raw func() string, share, clipped bool) *markdown.Options {
		muted := opts.Kind == MarkdownThinking || opts.Kind == MarkdownTranscript && opts.Done != nil
		theme := tauMarkdownTheme(ui.Untrack(opts.Variant), opts.Kind, muted)
		// The pin has one line-height ratio per view. Committed heading
		// rows and basis headings already have their own view.
		if opts.Done == nil || share {
			d := markdownDocument(ui.Untrack(raw))
			if d.Len() == 2 && d.Block(1).Kind == parser.Heading {
				h := markdownHeading(opts.Kind, d.Block(1).Level)
				theme.LineHeight = h.Line / h.Size
			}
		}
		return &markdown.Options{
			Theme: theme, Extensions: markdownExtensions,
			// Even when no confirmation handler is supplied, keep mygo
			// from launching the URL directly.
			OnLink: func(dest string) { s.activatePreparedLink(raw(), dest) },
			Reveal: &markdown.Reveal{Unit: markdown.AtOnce, Fade: -1}, WrapCode: true,
			ShareSelection: share,
			Code: map[string]func(*markdown.CodeBlockView){
				"mermaid": diagram(opts.Variant, width, func(line int) string { return mermaidFallback(raw(), line, clipped) }),
			},
		}
	}
	// mygo snapshots font metrics and syntax colours when it mounts Markdown.
	// Rebuild only when the type family changes. Light/dark switches within
	// a family update the existing text, stream and selection in place.
	s.Element.Children(func() {
		ui.DynamicOn(func() bool { return opts.Variant().inkPaper() }, func(_ bool) {
			if opts.Kind == MarkdownBasis {
				s.mountBasisBlocks(source, options)
			} else {
				// Only the changed view observes streaming text. Reader metadata is
				// evaluated on demand, not as part of each text update.
				s.document = func() []MarkdownBlock { return markdownBlocks(source()) }
				opt := options(source, false, opts.Clipped)
				display := ui.NewMemo(func() string { return markdownDisplay(source(), opts.Clipped) })
				if opts.Done != nil {
					markdown.Stream(display.Get, opts.Done, opt).Style(style.MinWidth(0))
				} else {
					markdown.View(display.Get, opt).Style(style.MinWidth(0))
				}
			}
		})
		omitted := ui.NewMemo(func() int { _, n := content.Clip(source()); return n })
		ui.Show(func() bool { return omitted.Get() != 0 }, func() {
			ui.Text(func() string { return fmt.Sprintf("… %d more lines", omitted.Get()) }).
				Style(Type("ui.small").Style(), style.TextColor(func() style.Color { return opts.Variant().Color("fg.muted") })).Unselectable()
		})
	})
	return s
}

// Source returns the unmodified input, not the text prepared for display.
func (s *MarkdownSurface) Source() string { return s.read() }

func markdownBody(kind MarkdownKind) TypeStyle {
	if kind == MarkdownPeek {
		return Type("peek.body")
	}
	return Type("prose")
}

func markdownHeading(kind MarkdownKind, level int) TypeStyle {
	if kind == MarkdownPeek {
		return Type("peek.h" + string(rune('0'+min(level, 3))))
	}
	return Type("prose.h" + string(rune('0'+level)))
}

func markdownHeadingRole(level int, kind MarkdownKind) string {
	switch level {
	case 1:
		return "content.h1"
	case 2:
		return "content.h2"
	case 5, 6:
		if kind != MarkdownPeek {
			return "fg.alt"
		}
	}
	return "fg.default"
}

// Palette colors remain reactive after mygo snapshots the Options theme.
func markdownPalette(v Variant) *ui.Theme {
	t := v.UITheme()
	t.SurfaceHover = v.Color("surface.code")
	t.SurfacePressed = v.Color("content.h1")
	t.Success = v.Color("content.h2")
	t.AccentHover = v.Color("kind.link")
	t.AccentPressed = v.Color("content.strong")
	t.Warning = v.Color("syntax.constant")
	t.Danger = v.Color("syntax.diff.minus")
	return t
}

func tauMarkdownTheme(v Variant, kind MarkdownKind, muted bool) *markdown.Theme {
	light, dark := EmberLight, Ember
	if v.inkPaper() {
		light, dark = Paper, Ink
	}
	pair := func(role string) style.Color { return style.LightDark(light.Color(role), dark.Color(role)) }
	alt := pair("fg.alt")
	p := style.Palette
	body, mono := markdownBody(kind), Type("mono")
	rule := p.BorderStrong
	th := &markdown.Theme{
		Font: v.font(), FontSize: body.Size, LineHeight: body.Line / body.Size,
		CodeFont: mono.Family, CodeSize: mono.Size / body.Size, CodeLineHeight: mono.Line / mono.Size,
		Text: p.Text, Muted: p.TextMuted, Link: p.AccentHover,
		Strong: p.AccentPressed, StrongWeight: style.Bold,
		Code: pair("kind.code"), CodeBackground: p.SurfaceHover,
		InlineCodeSize: Type("prose.code").Size / body.Size,
		BlockSpacing:   12 / body.Size, ListIndent: 24 / body.Size,
		QuoteText: alt, QuoteBar: rule, Rule: rule,
		Alerts:              [5]style.Color{rule, rule, rule, rule, rule},
		CodeBlockBackground: p.SurfaceHover, CodeBlockBorder: p.Border,
		CodeColors:  markdownNativeCodeColors(pair),
		TableBorder: p.Border, TableHeader: p.Surface,
		TableCellPadding: [2]float32{12 / body.Size, 6 / body.Size},
		Checkbox:         alt,
	}
	for i := range th.Headings {
		h := markdownHeading(kind, i+1)
		ink := p.Text
		switch markdownHeadingRole(i+1, kind) {
		case "content.h1":
			ink = p.SurfacePressed
		case "content.h2":
			ink = p.Success
		case "fg.alt":
			ink = alt
		}
		if muted {
			ink = p.TextMuted
		}
		th.Headings[i] = markdown.HeadingStyle{
			Size: h.Size / body.Size, Weight: h.Weight, Color: ink,
			Top: 18 / body.Size, Bottom: 8 / body.Size, Rule: i == 0,
		}
	}
	if muted {
		th.Text = p.TextMuted
	}
	return th
}

func markdownNativeCodeColors(pair func(string) style.Color) *markdown.CodeColors {
	return markdownCodeColors(func(role string) style.Color {
		switch role {
		case "fg.default":
			return style.Palette.Text
		case "syntax.comment":
			return style.Palette.TextMuted
		case "syntax.constant":
			return style.Palette.Warning
		case "syntax.diff.minus":
			return style.Palette.Danger
		default:
			return pair(role)
		}
	})
}

func tauCodeColors(v Variant) *markdown.CodeColors { return markdownCodeColors(v.Color) }

func markdownCodeColors(ink func(string) style.Color) *markdown.CodeColors {
	cc := &markdown.CodeColors{Text: ink("fg.default")}
	for _, t := range []struct {
		kind  syntax.TokenKind
		token string
	}{
		{syntax.TokenKeyword, "keyword"}, {syntax.TokenString, "string"},
		{syntax.TokenNumber, "constant"}, {syntax.TokenConstant, "constant"},
		{syntax.TokenComment, "comment"}, {syntax.TokenType, "type"},
		{syntax.TokenFunction, "function"}, {syntax.TokenProperty, "variable"},
		{syntax.TokenPunctuation, "punct"}, {syntax.TokenInserted, "diff.plus"},
		{syntax.TokenDeleted, "diff.minus"},
	} {
		cc.Tokens[t.kind].Color = ink("syntax." + t.token)
	}
	return cc
}

// SourceLine still identifies the raw opener: a synthetic close is only
// appended at the cut. It enables code Copy, not drawing a partial diagram.
func mermaidFallback(raw string, line int, clipped bool) string {
	raw, omitted := content.Clip(raw)
	d := markdownDocument(raw)
	for i := 1; i < d.Len(); i++ {
		b := d.Block(i)
		if b.Kind != parser.CodeBlock || strings.Count(raw[:b.Start], "\n")+strings.Count(raw[:b.Start], "\r")-strings.Count(raw[:b.Start], "\r\n")+1 != line {
			continue
		}
		if b.Open && (clipped || omitted > 0) {
			return "diagram not drawn · source was clipped"
		}
		code := strings.ReplaceAll(d.Lines(i), "\n", "")
		if content.Escape(code) != code || content.Escape(b.Info()) != b.Info() {
			return unsafeDiagramSource
		}
		break
	}
	return ""
}
