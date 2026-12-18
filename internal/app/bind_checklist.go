package app

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/content"
	"tau/internal/keys"
)

type projectAction uint8

const (
	projectBind projectAction = iota
	projectAdd
	projectRemove
)

type bindPart uint8

const (
	bindName bindPart = iota
	bindDirectory
	bindExtensions
)

type checklistExtension struct {
	id   client.ExtensionID
	kind string
}
type bindProblem struct {
	part    bindPart
	message string
}

type projectChecklist struct {
	mode    projectAction
	id      client.ProjectID
	text    [2]*ui.Signal[string]
	inputs  [2]*ui.TextInputElement
	part    *ui.Signal[bindPart]
	problem *ui.Signal[bindProblem]
	rows    *ui.Signal[[]checklistExtension]
	cursor  *ui.Signal[client.ExtensionID]
	ticks   *ui.Signal[map[client.ExtensionID]bool]
	frozen  bool
}

// OpenBind is also the start page's explicit no-projects action.
func (p *ProjectDetail) OpenBind(a *App) { p.openChecklist(a, projectBind, "") }

func (p *ProjectDetail) openChecklist(a *App, action projectAction, id client.ProjectID) {
	if action != projectBind {
		pr, ok := projectByID(a.Model.Peek(), id)
		if !ok {
			a.Say(fmt.Sprintf("Can't find %s in the projects list.", id))
			return
		}
		if action == projectRemove && len(pr.Extensions) == 0 {
			a.Say(fmt.Sprintf("%s has no extensions to remove.", id))
			return
		}
	}
	part, mode, title := bindExtensions, keys.CommandMode, "Add extensions"
	subtitle := "to " + content.Plain(string(id))
	switch action {
	case projectBind:
		part, mode, title, subtitle = bindName, keys.Insert, "Bind a project", ""
	case projectRemove:
		title, subtitle = "Remove extensions", "from "+content.Plain(string(id))
	}
	rows := a.Model.SelectFunc(func(m *client.Model) []checklistExtension { return checklistRows(*m, action, id) }, slices.Equal)
	f := &projectChecklist{
		mode: action, id: id, part: ui.NewSignal(part).OwnedWrite(), problem: ui.NewSignal(bindProblem{}).OwnedWrite(),
		rows: ui.NewSignalFunc(rows.Get(), slices.Equal).OwnedWrite(), cursor: ui.NewSignal(client.ExtensionID("")).OwnedWrite(),
		ticks: ui.NewSignalFunc(map[client.ExtensionID]bool{}, maps.Equal).OwnedWrite(),
	}
	if action == projectBind {
		f.text = [2]*ui.Signal[string]{ui.NewSignal("").OwnedWrite(), ui.NewSignal("").OwnedWrite()}
	}
	f.updateRows(rows.Get())
	if c := p.opts.Client; c != nil {
		c.RefreshCatalogue()
	}
	a.Float(Float{Ctx: keys.Bind, Mode: mode, Title: title, Keep: a.Target(StageRegion),
		Head: func() {
			ui.Row().Style(style.Align(style.Center), style.Gap(10)).Children(func() {
				a.text(title, "float.title", "fg.default")
				if subtitle != "" {
					a.text(subtitle, "ui.small", "fg.muted")
				}
			})
		},
		Body: func() {
			ui.WatchFunc(rows.Get, func(r, _ []checklistExtension) { f.updateRows(r) }, slices.Equal)
			f.view(a)
		},
		Foot: func() { f.foot(a) },
		Run: map[keys.CommandID]Handler{"bind.keys": func(a *App, r Run) {
			if len(r.Keys) != 1 {
				return
			}
			f.key(a, r.Keys[0], func() { p.confirmChecklist(a, f) })
		}},
		Builtin: func(a *App, r Run) bool {
			// The native arrows are checklist motion, not text-field motion.
			if f.part.Peek() != bindExtensions || len(r.Keys) != 1 {
				return false
			}
			switch r.Keys[0] {
			case "<Up>":
				f.move(-1)
				return true
			case "<Down>":
				f.move(1)
				return true
			}
			return false
		},
	})
}

func checklistRows(m client.Model, action projectAction, id client.ProjectID) []checklistExtension {
	var rows []checklistExtension
	pr, _ := projectByID(m, id)
	if action == projectRemove {
		for _, ext := range pr.Extensions {
			kind := extensionKind(m.Extensions, ext.ID)
			if ext.Missing {
				kind = "missing on the server"
			}
			rows = append(rows, checklistExtension{ext.ID, kind})
		}
	} else {
		for _, ext := range m.Extensions {
			if action == projectAdd && slices.ContainsFunc(pr.Extensions, func(x client.ProjectExtension) bool { return x.ID == ext.ID }) {
				continue
			}
			rows = append(rows, checklistExtension{ext.ID, extensionKind(m.Extensions, ext.ID)})
		}
	}
	return rows
}

func (f *projectChecklist) updateRows(rows []checklistExtension) {
	if f.frozen {
		return
	}
	f.rows.Set(rows)
	if len(rows) == 0 {
		f.cursor.Set("")
		return
	}
	if !slices.ContainsFunc(rows, func(x checklistExtension) bool { return x.id == f.cursor.Peek() }) {
		f.cursor.Set(rows[0].id)
	}
}

func (f *projectChecklist) view(a *App) {
	region := ui.Untrack(func() *regionState { return a.region(FloatRegion) })
	active := func() bool { return region != nil && a.active() == region }
	selected := f.part.Peek()
	directory := a.Model.Select(directoryStatus)
	ui.Column().Style(style.PaddingX(24), style.PaddingY(8), style.Gap(4)).Children(func() {
		if f.mode == projectBind {
			f.drawInput(a, bindName, "name", active)
			f.drawInput(a, bindDirectory, "working directory", active)
			a.text("extensions", "group", "state.stale")
		} else {
			ui.Text(directory.Get).Role(ui.RoleStatus).Style(Type("ui.small").Style(), style.TextColor(a.paint("state.stale")))
		}
		ui.Show(func() bool { return len(f.rows.Get()) == 0 }, func() {
			catalogue := a.Model.Select(func(m *client.Model) bool { return m.ExtensionsAt.Present })
			ui.Text(func() string {
				if !catalogue.Get() && f.mode != projectRemove {
					return "Extensions not received."
				}
				if f.mode != projectBind && directory.Get() != "" {
					return "No extensions in held data."
				}
				if f.mode == projectAdd {
					return "No extensions to add."
				}
				return "No extensions."
			}).Style(Type("ui").Style(), style.TextColor(a.paint("fg.alt")))
		})
		ui.For(f.rows, func(e checklistExtension) client.ExtensionID { return e.id }, func(e checklistExtension) {
			selected := func() bool { return f.part.Get() == bindExtensions && f.cursor.Get() == e.id }
			row := ui.Row().Role(ui.RoleButton).Label(content.Plain(string(e.id))).Style(style.Align(style.Center), style.Gap(10), style.Height(30),
				style.PaddingX(8), style.BorderWidth(0, 0, 0, 2), style.BorderColor(func() style.Color {
					if selected() {
						return a.Color("state.attn")
					}
					return style.Color{}
				}), style.Background(func() style.Color {
					if selected() {
						return a.Color("surface.cursor.side")
					}
					return style.Color{}
				})).OnClick(func() {
				if !active() {
					return
				}
				f.focus(a, bindExtensions)
				f.cursor.Set(e.id)
				f.toggle()
			})
			row.Children(func() {
				ui.Text(func() string {
					if f.ticks.Get()[e.id] {
						return "☑"
					}
					return "☐"
				}).Style(Type("ui").Style(), style.TextColor(a.paint("state.local")))
				a.text(content.Plain(string(e.id)), "mono", "fg.default")
				a.text(e.kind, "ui.small", "fg.alt")
			})
			ui.Watch(selected, func(show, _ bool) {
				if show {
					row.ScrollIntoView(ui.ScrollIntoViewOptions{})
				}
			})
		})
	})
	if active() && f.mode == projectBind {
		// A nested confirmation remounts the body. Keep the actual part as
		// the shell's opener focus, not the first native text input.
		target := region.host
		if selected != bindExtensions {
			target = f.inputs[selected].Element
		}
		region.preferFocus(target)
		target.AutoFocus(ui.FocusOptions{PreventScroll: true})
	}
}

func (f *projectChecklist) drawInput(a *App, part bindPart, label string, active func() bool) {
	ui.Row().Style(style.Align(style.Center), style.Gap(10)).Children(func() {
		a.text(label, "ui.small", "state.stale").Style(style.Width(112))
		input := ui.TextInput(f.text[part])
		input.Label(label).Style(style.Grow(1), style.MinWidth(0))
		f.inputs[part] = input
		a.FocusInput(FloatRegion, input.Element)
		input.OnClick(func() {
			if active() && f.part.Peek() != part {
				f.focus(a, part)
			}
		})
	})
	if part == bindDirectory {
		a.text("a path on the server", "ui.small", "fg.alt").Style(style.MarginLeft(122))
	}
	ui.Show(func() bool { e := f.problem.Get(); return e.part == part && e.message != "" }, func() {
		ui.Text(func() string { return "× " + f.problem.Get().message }).Style(Type("ui.small").Style(),
			style.TextColor(a.paint("text.failed")), style.MarginLeft(122))
	})
}

func (f *projectChecklist) foot(a *App) {
	chip := func(design, label string) {
		a.Chip("bind.keys", ChipOptions{Region: FloatRegion, Design: design, Label: label})
	}
	ui.Row().Style(style.Justify(style.End), style.Gap(16)).Children(func() {
		ui.Show(func() bool { return f.part.Get() != bindExtensions }, func() {
			chip("<Tab>", "next")
			// The first Escape goes to the checklist, whose Escape cancels.
			chip("<Esc>", keys.Display([]keys.Key{"<Esc>"})+" cancel")
		})
		ui.Show(func() bool { return f.part.Get() == bindExtensions }, func() {
			chip("<Space>", "toggle")
			chip("<CR>", [...]string{"bind", "add", "remove"}[f.mode])
			chip("<Esc>", "cancel")
		})
	})
}

func (f *projectChecklist) focus(a *App, part bindPart) {
	f.part.Set(part)
	if part == bindExtensions {
		a.SetScope(FloatRegion, keys.Bind, keys.CommandMode)
		region := a.region(FloatRegion)
		region.preferFocus(region.host)
		region.host.Focus(ui.FocusOptions{PreventScroll: true})
	} else {
		a.SetScope(FloatRegion, keys.Bind, keys.Insert)
		if el := f.inputs[part]; el != nil && el.Valid() {
			el.Focus()
			el.ScrollIntoView(ui.ScrollIntoViewOptions{})
		}
	}
}

func (f *projectChecklist) key(a *App, key keys.Key, confirm func()) {
	part := f.part.Peek()
	if key == "<Tab>" || key == "<S-Tab>" || key == "<CR>" && part != bindExtensions {
		if f.mode == projectBind {
			by := bindPart(1)
			if key == "<S-Tab>" {
				by = 2
			}
			f.focus(a, (part+by)%3)
		}
		return
	}
	if part != bindExtensions {
		switch key {
		case "<Esc>":
			f.focus(a, bindExtensions)
		case "<C-w>", "<C-u>", "<BS>":
			f.erase(part, key)
		}
		return
	}
	switch key {
	case "<Esc>", "<C-c>":
		a.CloseFloat()
	case "j", "<C-j>", "<C-n>":
		f.move(1)
	case "k", "<C-k>", "<C-p>":
		f.move(-1)
	case " ":
		f.toggle()
	case "<CR>":
		confirm()
	}
}

func (f *projectChecklist) erase(part bindPart, key keys.Key) {
	el := f.inputs[part]
	if el == nil {
		return
	}
	start, end := el.TextSelection()
	if start == end {
		text := []rune(f.text[part].Peek())
		switch key {
		case "<BS>":
			start = max(0, start-1)
		case "<C-u>":
			start = 0
		case "<C-w>":
			for start > 0 && unicode.IsSpace(text[start-1]) {
				start--
			}
			for start > 0 && !unicode.IsSpace(text[start-1]) {
				start--
			}
		}
	}
	el.ReplaceText(start, end, "")
}

func (f *projectChecklist) move(by int) {
	rows := f.rows.Peek()
	if len(rows) == 0 {
		return
	}
	f.frozen = true
	at := slices.IndexFunc(rows, func(x checklistExtension) bool { return x.id == f.cursor.Peek() })
	f.cursor.Set(rows[min(len(rows)-1, max(0, at+by))].id)
}

func (f *projectChecklist) toggle() {
	id := f.cursor.Peek()
	if id == "" {
		return
	}
	f.frozen = true
	ticks := maps.Clone(f.ticks.Peek())
	ticks[id] = !ticks[id]
	f.ticks.Set(ticks)
}

var bindingName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

func projectExtensionNames(rows []client.ProjectExtension) string {
	names := make([]string, 0, len(rows))
	for _, row := range rows {
		names = append(names, string(row.ID))
	}
	return strings.Join(names, " · ")
}

func (p *ProjectDetail) confirmChecklist(a *App, f *projectChecklist) {
	ids := make([]client.ExtensionID, 0)
	var names []string
	for _, row := range f.rows.Peek() {
		if f.ticks.Peek()[row.id] {
			ids = append(ids, row.id)
			names = append(names, content.Plain(string(row.id)))
		}
	}
	var w client.Write
	id := f.id
	var sentence, yes, kind string
	list := strings.Join(names, ", ")
	switch f.mode {
	case projectBind:
		name, dir := strings.TrimSpace(f.text[bindName].Peek()), strings.TrimSpace(f.text[bindDirectory].Peek())
		if !bindingName.MatchString(name) {
			f.problem.Set(bindProblem{bindName, "Use 1–63 lowercase letters, digits or hyphens; begin with a letter or digit."})
			f.focus(a, bindName)
			return
		}
		// This is a server path, not a directory on this host. Never Stat or
		// resolve it with filepath.Abs, even if the same path exists locally.
		if !strings.HasPrefix(dir, "/") || strings.ContainsRune(dir, 0) {
			f.problem.Set(bindProblem{bindDirectory, "Use an absolute path on the server."})
			f.focus(a, bindDirectory)
			return
		}
		f.problem.Set(bindProblem{})
		id = client.ProjectID(name)
		w, yes, kind = client.Bind{Project: id, Workdir: dir, Extensions: ids}, "binds", "bind"
		if len(ids) == 0 {
			sentence = fmt.Sprintf("Bind %s with no extensions? Its conversations get the coding tools only. A project can't be unbound.", name)
		} else {
			sentence = fmt.Sprintf("Bind %s with %s? A project can't be unbound.", name, list)
		}
	case projectAdd:
		if len(ids) == 0 {
			return
		}
		w, yes, kind = client.AddExtensions{Project: id, Extensions: ids}, "adds", "addExtensions"
		sentence = fmt.Sprintf("Add %s to %s?", list, content.Plain(string(id)))
	case projectRemove:
		if len(ids) == 0 {
			return
		}
		w, yes, kind = client.RemoveExtensions{Project: id, Extensions: ids}, "removes", "removeExtensions"
		whose, back := "their", "them"
		if len(ids) == 1 {
			whose, back = "its", "it"
		}
		sentence = fmt.Sprintf("Remove %s from %s? Its conversations stop using %s tools, and %s unfinished tasks wait until you add %s back.", list, content.Plain(string(id)), whose, whose, back)
	}
	f.frozen = true
	confirmSession(a, "Confirm", sentence, yes, func() {
		if f.mode != projectBind {
			if _, ok := projectByID(a.Model.Peek(), id); !ok {
				a.Say(fmt.Sprintf("Can't find %s in the projects list.", id))
				return
			}
		}
		if p.sendProject(a, w, projectAttempt{project: id, kind: kind}) {
			a.CloseFloat()
		}
	})
}
