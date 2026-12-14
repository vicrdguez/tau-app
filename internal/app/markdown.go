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
	MarkdownAssistant
	MarkdownAssistantInput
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
	BelowBlock  func(block MarkdownBlock, sourceBlocks func() []MarkdownBlock)
	display     func() string        // a live part shares its preparation with the tail's spacing
	basisLayout func(*basisMarkdown) // only the Decision comparison supplies a projection
}

type MarkdownSurface struct {
	Element ui.Element

	opts         MarkdownOptions
	read         func() string
	document     func() []MarkdownBlock
	basis        func() []MarkdownBlock
	sourceBlocks func() []MarkdownBlock
	noteAnchors  func() []MarkdownBlock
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
	fenceTheme := ui.NewMemo(func() *ui.Theme { return markdownFencePalette(opts.Variant()) })
	fence := func(paint func(*markdown.CodeBlockView)) func(*markdown.CodeBlockView) {
		return func(b *markdown.CodeBlockView) {
			ui.Themed(fenceTheme).Style(style.Background(style.Transparent), style.MinWidth(0)).Children(func() { paint(b) })
		}
	}
	options := func(raw func() string, share, clipped bool) *markdown.Options {
		muted := opts.Kind == MarkdownThinking || (opts.Kind == MarkdownTranscript || opts.Kind == MarkdownAssistant) && opts.Done != nil
		theme := tauMarkdownTheme(opts.Kind, muted)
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
			CodeBlock:      fence(func(b *markdown.CodeBlockView) { markdown.DefaultCodeBlock(b) }),
			Code: map[string]func(*markdown.CodeBlockView){
				"mermaid": fence(diagram(opts.Variant, width, func(line int) string { return mermaidFallback(raw(), line, clipped) })),
			},
		}
	}
	s.Element.Children(func() {
		if opts.Kind == MarkdownBasis {
			s.mountBasisBlocks(source, options)
		} else {
			// Only the changed view observes streaming text. Reader metadata is
			// evaluated on demand, not as part of each text update.
			s.document = func() []MarkdownBlock { return markdownBlocks(source()) }
			opt := options(source, false, opts.Clipped)
			display := opts.display
			if display == nil {
				display = ui.NewMemo(func() string { return markdownDisplay(source(), opts.Clipped) }).Get
			}
			look := style.MinWidth(0)
			if opts.Kind == MarkdownAssistant || opts.Kind == MarkdownAssistantInput {
				// Use the bundled lighter Aile face for large chat prose;
				// native font smoothing adds weight at this size.
				look = style.Of(look, style.FontWeight(style.Light))
			}
			if opts.Done != nil {
				markdown.Stream(display, opts.Done, opt).Style(look)
			} else {
				markdown.View(display, opt).Style(look)
			}
		}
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
	body := Type("prose")
	switch kind {
	case MarkdownPeek:
		return Type("peek.body")
	case MarkdownAssistant:
		body.Size, body.Line, body.Weight = 19, 29, style.Light
	case MarkdownAssistantInput:
		body.Size, body.Line, body.Weight = 17, 24, style.Light
	}
	return body
}

func markdownHeading(kind MarkdownKind, level int) TypeStyle {
	if kind == MarkdownPeek {
		return Type("peek.h" + string(rune('0'+min(level, 3))))
	}
	h := Type("prose.h" + string(rune('0'+level)))
	if kind == MarkdownAssistant || kind == MarkdownAssistantInput {
		h.Size += 4
		h.Line += 5
	}
	return h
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

// mygo snapshots markdown.Theme, but resolves its Palette references at
// paint time. The fixed Palette doesn't have room for both sets of
// roles without displacing native UI colors. Each scope borrows slots
// its Markdown renderer doesn't use, leaving selection, focus and
// scrollbar colors intact. Avoid AccentHover/Pressed, which mygo
// replaces when the window is inactive.
func markdownPalette(v Variant) *ui.Theme {
	t := v.UITheme()
	t.SurfaceHover = v.Color("surface.code")
	t.SurfacePressed = v.Color("content.h1")
	// The scope has a transparent background. Keep the original inverse
	// text for native tooltips before borrowing Background for link ink.
	t.InverseText = t.Background
	t.Background = v.Color("kind.link")
	t.AccentText = v.Color("content.strong")
	t.Success = v.Color("content.h2")
	t.Danger = v.Color("fg.alt")
	return t
}

func markdownFencePalette(v Variant) *ui.Theme {
	t := v.UITheme()
	t.SurfaceHover = v.Color("surface.code")
	t.SurfacePressed = v.Color("syntax.keyword")
	t.Surface = v.Color("syntax.type")   // also syntax.function in all five palettes
	t.Success = v.Color("syntax.string") // also syntax.diff.plus
	t.Warning = v.Color("syntax.constant")
	t.AccentText = v.Color("syntax.punct") // also syntax.variable
	t.Danger = v.Color("syntax.diff.minus")
	return t
}

// These metrics also feed mygo's syncKids and syncList for unsplit flows.
const (
	markdownBlockGap   = 12
	markdownHeadingTop = 18
	markdownHeadingEnd = 8
	markdownTightGapEM = 0.25
)

func markdownGap(before, after parser.Kind, tightSiblings bool) float32 {
	switch {
	case before == parser.Root || after == parser.Root:
		return 0
	case after == parser.Heading:
		return markdownHeadingTop
	case before == parser.Heading:
		return markdownHeadingEnd
	case tightSiblings:
		return markdownTightGapEM * markdownBody(MarkdownTranscript).Size
	default:
		return markdownBlockGap
	}
}

func tauMarkdownTheme(kind MarkdownKind, muted bool) *markdown.Theme {
	p := style.Palette
	alt := p.Danger
	body, mono := markdownBody(kind), Type("mono")
	inlineSize, strong := Type("prose.code").Size, style.Bold
	if kind == MarkdownAssistant || kind == MarkdownAssistantInput {
		inlineSize += body.Size - Type("prose").Size
		strong = style.Semibold
	}
	rule := p.BorderStrong
	th := &markdown.Theme{
		Font: body.Family, FontSize: body.Size, LineHeight: body.Line / body.Size,
		CodeFont: mono.Family, CodeSize: mono.Size / body.Size, CodeLineHeight: mono.Line / mono.Size,
		Text: p.Text, Muted: p.TextMuted, Link: p.Background,
		Strong: p.AccentText, StrongWeight: strong,
		Code: p.Warning, CodeBackground: p.SurfaceHover,
		InlineCodeSize: inlineSize / body.Size,
		BlockSpacing:   markdownBlockGap / body.Size, ItemSpacing: markdownTightGapEM, ListIndent: 24 / body.Size,
		QuoteText: alt, QuoteBar: rule, Rule: rule,
		Alerts:              [5]style.Color{rule, rule, rule, rule, rule},
		CodeBlockBackground: p.SurfaceHover, CodeBlockBorder: p.Border,
		CodeColors:  markdownNativeCodeColors(),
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
			Top: markdownHeadingTop / body.Size, Bottom: markdownHeadingEnd / body.Size, Rule: i == 0,
		}
	}
	if muted {
		th.Text = p.TextMuted
	}
	return th
}

func markdownNativeCodeColors() *markdown.CodeColors {
	// These references resolve in markdownFencePalette, including when
	// Mermaid uses mygo's default code block for an open or failed drawing.
	p := style.Palette
	return markdownCodeColors(func(role string) style.Color {
		switch role {
		case "fg.default":
			return p.Text
		case "syntax.comment":
			return p.TextMuted
		case "syntax.keyword":
			return p.SurfacePressed
		case "syntax.string", "syntax.diff.plus":
			return p.Success
		case "syntax.constant":
			return p.Warning
		case "syntax.type", "syntax.function":
			return p.Surface
		case "syntax.punct", "syntax.variable":
			return p.AccentText
		case "syntax.diff.minus":
			return p.Danger
		default:
			panic("unmapped native Markdown color: " + role)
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
