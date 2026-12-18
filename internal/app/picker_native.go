package app

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/content"
	"tau/internal/keys"
)

// PickerRow is one selectable result. ID must be stable and unique in the
// picker, independent of query or row order. Nonempty Why makes it inert.
type PickerRow struct {
	ID, Group, Label, Detail, Meta, Why string
	Icon, Color                         string         // optional mark and label color token
	Keys                                []keys.Binding // glyphs and accessible names from the effective bindings
}

func (r PickerRow) Matches(query string) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return true
	}
	for _, s := range []string{r.Label, r.Detail, r.Meta, r.Group} {
		if strings.Contains(strings.ToLower(s), q) {
			return true
		}
	}
	return slices.ContainsFunc(r.Keys, func(b keys.Binding) bool {
		return strings.Contains(strings.ToLower(keys.Display(b.Sequence)), q) ||
			strings.Contains(strings.ToLower(keys.Written(b.Sequence)), q)
	})
}

// PickerOptions describes a page's actual choices. Rows receives the committed
// query, and may read signals; the visible order freezes after cursor movement
// until the query changes. Choose receives the drawn choice after close.
type PickerOptions struct {
	Title, Subtitle, Meta, Label, Placeholder, Noun, Initial string // Noun is singular
	Keep                                                     Target
	Rows                                                     func(query string) []PickerRow
	Choose                                                   func(PickerRow)
	Refresh                                                  func()              // e.g. refresh the catalogue in a model picker
	resultStatus                                             func(string) string // nonempty while results are unresolved
}

func (a *App) Pick(o PickerOptions) { a.openPicker(o, pickerControls{}) }

type pickerControls struct {
	settings            bool
	prefix, verb, empty string
	handle              func(*picker, keys.Key, bool) bool
	choose              func(*picker, PickerRow, bool)
	status              func() string
	liveResults         bool // append new hits without moving the drawn choice
	mount               func(*picker)
	icon                func(string)
}

type picker struct {
	a               *App
	o               PickerOptions
	c               pickerControls
	query, selected *ui.Signal[string]
	frozen          *ui.Signal[*pickerFreeze]
	displayed       func() []PickerRow
	input           *ui.TextInputElement
	owner           *regionState
}

type pickerFreeze struct {
	query string
	rows  []PickerRow
}

func (a *App) openPicker(o PickerOptions, c pickerControls) {
	if o.Label == "" {
		o.Label = "Filter " + o.Noun + "s"
	}
	if o.Placeholder == "" {
		o.Placeholder = "type to filter"
	}
	p := &picker{a: a, o: o, c: c, query: ui.NewSignal(""), selected: ui.NewSignal(""), frozen: ui.NewSignal[*pickerFreeze](nil)}
	ctx, modal := keys.Picker, keys.CommandID("picker.keys")
	if c.settings {
		ctx, modal = keys.Settings, "settings.keys"
	}
	run := map[keys.CommandID]Handler{modal: func(_ *App, r Run) {
		if len(r.Keys) == 1 {
			p.key(r.Keys[0], r.Repeat)
		}
	}}
	if o.Refresh != nil && !c.settings {
		run["picker.refresh-models"] = func(_ *App, r Run) {
			if !r.Repeat && p.ready() {
				o.Refresh()
			}
		}
	}
	a.Float(Float{
		Title: o.Title, Ctx: ctx, Keep: o.Keep, Run: run, Head: p.head, Body: p.body, Foot: p.foot,
		Builtin: func(_ *App, r Run) bool {
			if len(r.Keys) != 1 {
				return false
			}
			switch r.Keys[0] {
			case "<Down>", "<Up>", "<Left>", "<Right>":
				return p.key(r.Keys[0], r.Repeat)
			case "<Tab>", "<S-Tab>":
				return true // the stage doesn't get a tab stop
			}
			return false
		},
	})
	p.owner = a.active()
}

func (p *picker) ready() bool {
	return p.a.active() == p.owner && (p.input == nil || !p.input.Composing())
}

func (p *picker) rows() []PickerRow {
	if f := p.frozen.Get(); f != nil && f.query == p.query.Get() {
		// Freeze identity and order, not authority. Re-read live rows; if
		// one vanished, leave its old label but make it inert.
		rows := p.o.Rows(p.query.Get())
		live := byPickerID(rows)
		out := make([]PickerRow, 0, len(f.rows))
		for _, old := range f.rows {
			if r, ok := live[old.ID]; ok {
				out = append(out, r)
				delete(live, old.ID)
			} else {
				old.Why = "no longer available"
				out = append(out, old)
			}
		}
		if p.c.liveResults {
			for _, r := range rows {
				if _, fresh := live[r.ID]; fresh {
					out = append(out, r)
				}
			}
		}
		return out
	}
	return p.o.Rows(p.query.Get())
}

func byPickerID(rows []PickerRow) map[string]PickerRow {
	out := make(map[string]PickerRow, len(rows))
	for _, r := range rows {
		out[r.ID] = r
	}
	return out
}

func (p *picker) current(rows []PickerRow) int {
	if len(rows) == 0 {
		return -1
	}
	if i := slices.IndexFunc(rows, func(r PickerRow) bool { return r.ID == p.selected.Get() }); i >= 0 {
		return i
	}
	if p.query.Get() == "" {
		if i := slices.IndexFunc(rows, func(r PickerRow) bool { return r.ID == p.o.Initial }); i >= 0 {
			return i
		}
	}
	return 0
}

func (p *picker) changeQuery(s string) {
	p.frozen.Set(nil)
	p.selected.Set("")
	p.query.Set(s)
	if p.input != nil {
		p.input.SetTextSelection(len(s), len(s))
	}
}

func (p *picker) move(by int) {
	rows := p.visible()
	if i := p.current(rows); i >= 0 {
		if !p.c.settings { // Settings has a fixed order and presents newly available update actions live.
			p.frozen.Set(&pickerFreeze{p.query.Peek(), slices.Clone(rows)})
		}
		p.selected.Set(rows[max(0, min(len(rows)-1, i+by))].ID)
	}
}

func (p *picker) visible() []PickerRow {
	if p.displayed != nil {
		return p.displayed()
	}
	return p.rows()
}

func (p *picker) key(k keys.Key, repeat bool) bool {
	if !p.ready() {
		return false
	}
	if p.c.handle != nil && p.c.handle(p, k, repeat) {
		return true
	}
	switch k {
	case "<Esc>", "<C-c>":
		p.a.CloseFloat()
	case "<C-j>", "<Down>":
		p.move(1)
	case "<C-k>", "<Up>":
		p.move(-1)
	case "<C-n>":
		p.move(max(1, int(p.a.width.Get().Height*.4/30)-3))
	case "<C-p>":
		p.move(-max(1, int(p.a.width.Get().Height*.4/30)-3))
	case "<CR>":
		if !repeat {
			rows := p.visible()
			if i := p.current(rows); i >= 0 {
				p.choose(rows[i], false)
			} else if p.c.choose != nil {
				p.c.choose(p, PickerRow{}, false)
			}
		}
	case "<Tab>":
		// Only the command line completes; all other pickers keep focus.
	default:
		return false
	}
	return true
}

func (p *picker) choose(row PickerRow, click bool) {
	if !p.ready() {
		return
	}
	if p.c.choose != nil {
		p.c.choose(p, row, click)
		return
	}
	// Pointer events carry the identity the user clicked, not its index.
	// Recheck that choice before closing (a live catalogue can remove it).
	for _, live := range p.rows() {
		if live.ID == row.ID {
			if live.Why == "" && p.o.Choose != nil {
				p.a.CloseFloat()
				p.o.Choose(live)
			}
			return
		}
	}
}

func (p *picker) head() {
	a, o := p.a, p.o
	ui.Row().Style(style.Align(style.Center), style.Gap(12)).Children(func() {
		a.text(o.Title, "float.title", "fg.default")
		if o.Subtitle != "" {
			a.text(o.Subtitle, "ui.small", "fg.muted").Style(style.Grow(1), style.MinWidth(0))
		}
		if o.Meta != "" {
			if o.Subtitle == "" {
				ui.Box().Style(style.Grow(1))
			}
			a.text(o.Meta, "ui.small", "fg.muted")
		}
	})
}

type pickerLine struct {
	row   PickerRow
	group string
}

func (p *picker) body() {
	a := p.a
	if p.c.mount != nil {
		p.c.mount(p)
	}
	rows := ui.NewMemoFunc(p.rows, func(a, b []PickerRow) bool {
		return slices.EqualFunc(a, b, func(a, b PickerRow) bool {
			return a.ID == b.ID && a.Group == b.Group && a.Label == b.Label && a.Detail == b.Detail &&
				a.Meta == b.Meta && a.Why == b.Why && a.Icon == b.Icon && a.Color == b.Color &&
				slices.EqualFunc(a.Keys, b.Keys, func(x, y keys.Binding) bool { return slices.Equal(x.Sequence, y.Sequence) })
		})
	})
	p.displayed = rows.Get
	ui.OnCleanup(func() { p.displayed = nil })
	selected := ui.NewMemo(func() string {
		r := rows.Get()
		if i := p.current(r); i >= 0 {
			return r[i].ID
		}
		return ""
	})
	ui.Show(func() bool { return len(rows.Get()) == 0 }, func() {
		ui.Text(func() string {
			if p.resultsPending() != "" {
				return "No matches in held data"
			}
			q := content.Escape(p.query.Get())
			if p.c.empty != "" {
				if q == "" {
					return p.c.empty
				}
				return fmt.Sprintf("Nothing matches %q", q)
			}
			return fmt.Sprintf("No %s matches %q", p.o.Noun, q)
		}).Style(Type("ui").Style(), style.Height(30), style.PaddingX(24), style.TextColor(a.paint("fg.alt")))
	})
	lines := func() []pickerLine {
		rows := rows.Get()
		out := make([]pickerLine, 0, len(rows))
		group := ""
		for i, r := range rows {
			if r.Group != "" && group != r.Group {
				count := 1
				for j := i + 1; j < len(rows) && rows[j].Group == r.Group; j++ {
					count++
				}
				out = append(out, pickerLine{group: fmt.Sprintf("%s %d", r.Group, count), row: PickerRow{ID: r.Group}})
			}
			group = r.Group
			out = append(out, pickerLine{row: r})
		}
		return out
	}
	ui.For(lines, func(l pickerLine) string {
		if l.group != "" {
			return "group:" + l.row.ID
		}
		return "row:" + l.row.ID
	}, func(line pickerLine) {
		if line.group != "" {
			a.text(line.group, "ui.small", "kind.you").Style(style.PaddingX(24), style.PaddingTop(12))
			return
		}
		isSelected := func() bool { return selected.Get() == line.row.ID }
		fg := func() style.Color {
			r := line.row
			if r.Why != "" {
				return a.Color("fg.muted")
			}
			if r.Color != "" {
				return a.Color(r.Color)
			}
			return a.Color("fg.default")
		}
		el := ui.Row().Style(style.Height(30), style.Align(style.Center), style.Gap(10), style.PaddingX(24),
			style.Dynamic(func() style.Attr {
				if isSelected() {
					return style.Of(style.Background(a.Color("surface.cursor.side")), style.BorderWidth(0, 0, 0, 2), style.BorderColor(a.Color("state.attn")), style.PaddingLeft(22))
				}
				return style.Attr{}
			}))
		if p.o.Choose != nil || p.c.choose != nil {
			el.Role(ui.RoleButton).TabStop(false).
				Label(line.row.Label).
				Description(pickerDescription(line.row)).
				Disabled(line.row.Why != "").DimDisabled(false).
				OnClick(func() { p.choose(line.row, true) })
		} else if len(line.row.Keys) > 0 {
			el.Role(ui.RoleGroup).Label(line.row.Label).Description(pickerDescription(line.row))
		}
		el.Children(func() {
			if line.row.Icon != "" {
				if p.c.icon != nil {
					p.c.icon(line.row.Icon)
				} else {
					a.text(line.row.Icon, "ui.small", "fg.muted").AccessHidden(true)
				}
			}
			ui.Text(line.row.Label).Style(Type("ui").Style(), style.TextColor(fg), style.Grow(1), style.MinWidth(0), style.MaxLines(1))
			if s := line.row.Detail; s != "" {
				a.text(s, "ui.small", "kind.literal").Style(style.MaxLines(1))
			}
			if s := line.row.Meta; s != "" {
				el := a.text(s, "ui.small", "fg.muted").Style(style.MaxLines(1))
				if line.row.Icon != "" {
					el.Style(style.Width(160), style.Shrink(0), style.TextColor(a.paint("kind.worker")))
				}
			}
			for _, b := range line.row.Keys {
				keyCapsule(func() string { return keys.Display(b.Sequence) }, a.paint("kind.literal"), a.paint("surface.cursor.side"))
			}
			if s := line.row.Why; s != "" {
				a.text(s, "ui.small", "fg.muted").Style(style.MaxLines(1))
			}
		})
		ui.Watch(func() ui.Size {
			if isSelected() {
				return a.width.Get()
			}
			return ui.Size{}
		}, func(size, _ ui.Size) {
			if size != (ui.Size{}) {
				el.ScrollIntoView(ui.ScrollIntoViewOptions{})
			}
		})
	})
	// Query editing resets cursor and the freeze, including native paste, IME
	// commits and undo. IME preedit does not modify the committed signal.
	ui.Watch(p.query.Get, func(q, old string) {
		if q != old {
			p.selected.Set("")
			p.frozen.Set(nil)
		}
	})
}

func pickerDescription(r PickerRow) string {
	parts := []string{r.Detail, r.Meta, r.Why}
	for _, b := range r.Keys {
		parts = append(parts, keys.Spoken(b.Sequence))
	}
	return strings.TrimSpace(strings.Join(parts, " "))
}

func (p *picker) resultsPending() string {
	if p.o.resultStatus != nil {
		return p.o.resultStatus(p.query.Get())
	}
	return ""
}

func (p *picker) foot() {
	a := p.a
	if p.c.status != nil {
		ui.Show(func() bool { return p.c.status() != "" }, func() {
			ui.Text(p.c.status).Style(Type("ui.small").Style(), style.TextColor(a.paint("fg.alt")))
		})
	}
	ui.Row().Style(style.Align(style.Center), style.Gap(10)).Children(func() {
		if p.c.prefix != "" {
			a.text(p.c.prefix, "float.input", "fg.default")
		}
		field := ui.TextInput(p.query).Placeholder(p.o.Placeholder)
		field.Label(p.o.Label).Style(Type("float.input").Style(), style.Grow(1), style.MinWidth(30), style.TextColor(a.paint("fg.default")))
		p.input = field
		a.FocusInput(FloatRegion, field.Element)
		ui.Text(func() string {
			if pending := p.resultsPending(); pending != "" {
				return pending
			}
			n, q := len(p.visible()), p.query.Get()
			total := n
			if strings.TrimSpace(q) != "" {
				total = len(p.o.Rows(""))
			}
			noun := p.o.Noun
			if total != 1 {
				noun += "s"
			}
			if strings.TrimSpace(q) != "" {
				return fmt.Sprintf("%d of %d %s", n, total, noun)
			}
			return fmt.Sprintf("%d %s", total, noun)
		}).Style(Type("ui.small").Style(), style.TextColor(a.paint("fg.muted")))
		modal := keys.CommandID("picker.keys")
		if p.c.settings {
			modal = "settings.keys"
		}
		hint := func(design, word string, on func() bool) {
			ui.Row().Style(style.Align(style.Center), style.Gap(6)).Children(func() {
				keyCapsule(func() string {
					for _, b := range a.catalog.entries[modal].Bindings {
						if keys.Written(b.Design) == design {
							return keys.Display(b.Sequence)
						}
					}
					return ""
				}, func() style.Color {
					if on() {
						return a.Color("kind.literal")
					}
					return a.Color("fg.muted")
				}, a.paint("surface.cursor.side"))
				a.text(word, "ui.small", "fg.muted")
			})
		}
		active := func() bool { return true }
		if p.c.prefix != "" {
			hint("<Tab>", "complete", func() bool { return len(p.visible()) > 0 })
		}
		if p.o.Choose != nil || p.c.choose != nil {
			word := p.c.verb
			if word == "" {
				word = "choose"
			}
			hint("<CR>", word, func() bool {
				r := p.visible()
				i := p.current(r)
				return i >= 0 && r[i].Why == ""
			})
		}
		hint("<Esc>", "back", active)
	})
}
