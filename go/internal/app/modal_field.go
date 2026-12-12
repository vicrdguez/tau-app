package app

import (
	"strconv"
	"sync"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"tau/design"
	"tau/go/internal/edit"
	"tau/go/internal/keys"
)

// FieldSnapshot is the committed draft. Selection is directed, in UTF-8 bytes.
// While the input method has marked text, both text and selection describe the
// draft before that composition.
type FieldSnapshot struct {
	Text      string
	Selection edit.Selection
	Mode      edit.Mode
}

// ModalFieldOptions configures a composer, start, note, option or connect field.
// The host owns command eligibility, picker/search UI, commits and focus moves.
// OnCommand sees resolved screen and global bindings, including Normal Esc
// (float.close). A single-line field's Enter calls OnCommit instead.
type ModalFieldOptions struct {
	Context            keys.Context
	Keys               *keys.Map // nil uses the embedded desktop keymap
	Text               string
	Selection          edit.Selection
	Label, Placeholder string
	Variant            Variant
	OnCommand          func(keys.Run)
	OnCommit           func(FieldSnapshot)
	OnFocusMove        func(backward bool)
	OnSearch           func(edit.Direction)
	// OnPaste may take a non-text representation and leave text to the editor.
	OnPaste func(ui.Clipboard) bool
}

// ModalField owns one native buffer, selection and grammar. Keep it for the
// lifetime of the draft; mount View at most once at a time on the UI thread.
type ModalField struct {
	opts     ModalFieldOptions
	lines    edit.Lines
	state    editor.State
	grammar  *edit.Grammar
	snapshot *ui.Signal[FieldSnapshot]
	resolver keys.Resolver
	search   bool

	mount *editorMount
	stop  func() // closes the current native Insert transaction
	jk    keys.InsertEscape
	unjk  func()
}

var defaultEditorKeys = sync.OnceValue(func() *keys.Map {
	m, _, err := keys.Load(design.Keymap, nil)
	if err != nil {
		panic(err)
	}
	return m
})

func NewModalField(opts ModalFieldOptions) *ModalField {
	if opts.Keys == nil {
		opts.Keys = defaultEditorKeys()
	}
	if opts.Context == "" {
		opts.Context = keys.Editor
	}
	lines := edit.MultiLine
	if opts.Context == keys.Field || opts.Context == keys.Connect {
		lines = edit.SingleLine
		opts.Text = singleLine(opts.Text)
	}
	font, c := Type("prose"), opts.Variant.Color
	f := &ModalField{opts: opts, lines: lines, grammar: edit.New(lines)}
	f.state = editor.State{
		Buffer: editor.NewBuffer(opts.Text), Label: opts.Label, Placeholder: opts.Placeholder,
		Font: editor.Font{Family: font.Family, Size: font.Size, Weight: int(font.Weight)}, LineHeight: font.Line / font.Size,
		SoftWrap: lines == edit.MultiLine, FitContent: true, NoScrollPastEnd: true,
		NoAutoClose: true, NoIndentGuides: true, NoFolding: true, NoActiveLine: true,
		NoInputMethod: true, CursorShape: editor.CursorBlock,
		Bindings: []editor.Binding{{Key: ui.KeyTab}, {Key: ui.KeyTab, Mods: ui.Shift}}, // unused Tab goes to the window
		Theme: &editor.Theme{
			Background: c("surface.read"), Text: c("fg.default"),
			Selection: c("surface.selection"), Cursor: c("state.attn"),
		},
		OnInput: f.input,
	}
	f.state.Select(opts.Selection.Anchor, opts.Selection.Head)
	f.opts.Text = "" // the buffer owns the initial value now
	f.snapshot = ui.NewSignal(f.read()).OwnedWrite()
	return f
}

// View mounts the native field and returns its root for host layout and focus.
func (f *ModalField) View() ui.Element {
	return f.mountEditor().Style(style.MinHeight(Type("prose").Line))
}

// Snapshot is a reactive read for draft persistence, hints, or host commands.
func (f *ModalField) Snapshot() FieldSnapshot { return f.snapshot.Get() }

// Focus gives the mounted editor the keyboard without changing its mode.
func (f *ModalField) Focus() {
	if m := f.mount; m != nil {
		m.root.Focus()
	}
}

// BeginInsert enters Insert at the current selection. Hosts can call it before
// first mount to open a new draft in Insert, or before focusing a mounted field.
func (f *ModalField) BeginInsert() {
	f.observeNative()
	f.resolver.Reset()
	f.search = false
	s := f.snapshot.Peek()
	f.apply(f.grammar.BeginInsert(s.Text, s.Selection))
}

// Cancel leaves modal editing without discarding the draft or undoing history.
// If the input method still owns marked text, it settles first (or the field
// loses focus). No host command is dispatched.
func (f *ModalField) Cancel() {
	if m := f.mount; m != nil && m.composition != compositionNone {
		m.cancelOnCommit = true
		return
	}
	f.leave(false)
}

// SubmitSearch applies the query from the host's search UI. Cancel dismisses
// that outstanding search; blur alone doesn't, since the UI can take focus.
func (f *ModalField) SubmitSearch(query string) {
	if !f.search {
		return
	}
	f.search = false
	f.observeNative()
	s := f.snapshot.Peek()
	f.apply(f.grammar.SubmitSearch(s.Text, s.Selection, query))
}

func (f *ModalField) route(key keys.Key, repeat bool) bool {
	mode := keys.Normal
	switch f.grammar.Mode() {
	case edit.Insert:
		mode = keys.Insert
	case edit.Visual, edit.VisualLine:
		mode = keys.Visual
	}
	// The pure grammar owns operator arguments, including those that happen
	// to spell a host binding. The resolver owns host prefixes and overrides.
	if f.grammar.Pending() {
		return f.step(key, repeat)
	}
	// In Start a pending host chord owns its last key: <leader>y
	// copies the selection, while a standalone y is the Vim operation.
	if mode == keys.Visual && (f.opts.Context != keys.Start || f.resolver.Shown() == "") {
		switch key {
		case "<Esc>", "c", "d", "y": // not prefixes when operating on a selection
			return f.step(key, repeat)
		}
	}
	r := f.resolver.Press(f.opts.Keys, f.opts.Context, mode, key, repeat, f.mount.ctx.Now())
	switch r.Kind {
	case keys.Command:
		switch r.Run.Command {
		case "editor.newline", "field.commit", "connect.submit":
			// Apply the design key, not the override that selected it.
			if r.Run.Command != "editor.newline" {
				f.commit(repeat)
				return true
			}
			return f.step(r.Run.Keys[0], repeat)
		default:
			if f.opts.OnCommand != nil {
				f.opts.OnCommand(r.Run)
			}
			return true
		}
	case keys.Pending, keys.Cancelled, keys.Ignored, keys.Blocked:
		return true
	case keys.Unbound:
		if len(r.Keys) == 1 && r.Keys[0] == "<CR>" {
			switch f.opts.Context {
			case keys.Composer, keys.Note, keys.Start, keys.Field, keys.Connect:
				// These fields bind Enter in the keymap. If it no longer
				// resolves, the old key must not fall back to Vim's commit
				// or newline. Pending operands (e.g. r<CR>) went to Step above.
				return true
			}
		}
		fallthrough
	case keys.Builtin:
		if r.Count != 0 {
			for _, digit := range strconv.Itoa(int(min(9999, r.Count))) {
				f.step(keys.Key(digit), repeat)
			}
		}
		for _, k := range r.Keys {
			if !f.step(k, repeat) {
				// A failed host prefix doesn't replay its last key into Vim.
				return len(r.Keys) > 1
			}
		}
		return true
	}
	return false
}

func (f *ModalField) step(key keys.Key, repeat bool) bool {
	s := f.snapshot.Peek()
	p := f.grammar.Step(s.Text, s.Selection, string(key))
	switch p.Action {
	case edit.Pass:
		return false
	case edit.Consume:
		f.apply(p)
	case edit.Undo:
		f.history(editor.Undo, p.Count)
	case edit.Redo:
		f.history(editor.Redo, p.Count)
	case edit.Native:
		f.state.Run(nativeEditing[p.Native])
		f.observeNative()
	case edit.PromptSearch:
		if f.opts.OnSearch != nil {
			f.search = true
			f.opts.OnSearch(p.Direction)
		} else {
			f.grammar.Step(s.Text, s.Selection, "<Esc>")
		}
	case edit.Commit:
		f.commit(repeat)
	case edit.FocusNext, edit.FocusPrevious:
		if f.opts.OnFocusMove != nil {
			f.opts.OnFocusMove(p.Action == edit.FocusPrevious)
		} else {
			return false // let the window traverse its focus order
		}
	}
	return true
}

func (f *ModalField) commit(repeat bool) {
	if !repeat && f.opts.OnCommit != nil {
		f.opts.OnCommit(f.snapshot.Peek())
	}
}
