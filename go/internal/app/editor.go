package app

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"tau/go/internal/edit"
	"tau/go/internal/keys"
)

type compositionPhase uint8

const (
	compositionNone compositionPhase = iota
	compositionMarked
	compositionSettling // observed the end, but native has not applied it yet
)

type editorMount struct {
	ctx  *ui.Context
	root ui.Element
	key  editor.InputEvent // at most one text event claims this key down
	jEnd int               // byte offset after the provisional native j

	composition    compositionPhase
	cancelOnCommit bool
	textUnseen     bool // the native replacement bypassed State.OnInput
	posted         bool
}

func (f *ModalField) mountEditor() ui.Element {
	m := &editorMount{ctx: ui.Current()}
	f.mount = m
	if f.grammar.Mode() == edit.Insert && f.stop == nil {
		f.openGroup() // BeginInsert may have been called before first mount
	}
	m.root = editor.View(&f.state).ObserveInput(f.capture).OnFocusLeave(func() {
		f.endInput(m, true)
	})
	ui.OnCleanup(func() {
		f.endInput(m, false)
		if f.mount == m {
			f.mount = nil
		}
	})
	// Version and Selection are mygo's observable hooks. Publish after the
	// handler, when native has finished updating both the buffer and caret.
	type stamp struct {
		version uint64
		seln    editor.Selection
	}
	ui.Watch(func() stamp {
		return stamp{f.state.Version(), f.state.Selection()}
	}, func(_, _ stamp) { f.sampleLater(m) })
	return m.root
}

func (f *ModalField) endInput(m *editorMount, preserveSearch bool) {
	if f.mount != m {
		return
	}
	// Native blur unmarks text in place. Settling the session here keeps
	// that draft, closes the transaction and invalidates any queued input.
	m.composition, m.cancelOnCommit, m.textUnseen = compositionNone, false, false
	m.key = editor.InputEvent{}
	f.leave(preserveSearch)
}

func (f *ModalField) leave(preserveSearch bool) {
	f.clearJK()
	f.observeNative()
	f.resolver.Reset()
	if preserveSearch && f.search {
		return
	}
	f.search = false
	for f.grammar.Pending() || f.grammar.Mode() != edit.Normal {
		f.step("<Esc>", false)
	}
	f.closeGroup()
}

func (f *ModalField) read() FieldSnapshot {
	s := f.state.Selection()
	return FieldSnapshot{f.state.Buffer.String(), edit.Selection(s), f.grammar.Mode()}
}

func (f *ModalField) observeNative() {
	if f.mount != nil && f.mount.composition != compositionNone {
		return
	}
	before := f.snapshot.Peek()
	after := f.read()
	if f.lines == edit.SingleLine {
		var breaks []editor.Edit
		for i, r := range after.Text {
			if r == '\n' || r == '\r' {
				breaks = append(breaks, editor.Edit{Start: i, End: i + 1, Text: " "})
			}
		}
		if len(breaks) != 0 {
			f.state.Buffer.Edit(breaks...)
			f.state.Select(after.Selection.Anchor, after.Selection.Head)
			after = f.read()
		}
	}
	if m := f.mount; m != nil && f.unjk != nil && after.Selection != (edit.Selection{Anchor: m.jEnd, Head: m.jEnd}) {
		f.clearJK()
	}
	f.grammar.ObserveNative(before.Text, before.Selection, after.Text, after.Selection)
	f.snapshot.Set(after)
}

func (f *ModalField) apply(p edit.Plan) {
	if p.Group == edit.BeginGroup && f.mount != nil {
		f.openGroup()
	}
	change := func() {
		if x := p.Edit; x != nil {
			f.state.Buffer.Edit(editor.Edit{Start: x.Start, End: x.End, Text: x.Text})
		}
		if f.state.Selection() != editor.Selection(p.Selection) {
			f.state.Select(p.Selection.Anchor, p.Selection.Head)
		}
	}
	if p.Group == edit.OneGroup {
		f.state.Buffer.Transact(change)
	} else {
		change()
	}
	if p.Group == edit.EndGroup {
		f.closeGroup()
	}
	if noIME := p.Mode != edit.Insert; noIME != f.state.NoInputMethod {
		f.state.NoInputMethod = noIME
		f.state.CursorShape = editor.CursorBar
		if noIME {
			f.state.CursorShape = editor.CursorBlock
		}
		f.state.Refresh()
	}
	f.snapshot.Set(f.read()) // the grammar already recorded this edit
}

func (f *ModalField) openGroup() {
	// Transact holds no lock during its callback and groups all edits to
	// this buffer. Keep it on a goroutine: native focus callbacks can run
	// with different OS-thread lock counts. Only the UI thread edits.
	buffer := f.state.Buffer
	ready, finish, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		buffer.Transact(func() {
			close(ready)
			<-finish
		})
		close(done)
	}()
	<-ready // the first edit must be inside the transaction
	f.stop = func() {
		close(finish)
		<-done // the next edit must not join this transaction
	}
}

func (f *ModalField) closeGroup() {
	if stop := f.stop; stop != nil {
		f.stop = nil
		stop()
	}
}

func (f *ModalField) history(cmd editor.Command, count int) {
	// Close before undoing. Undo is not another splice of the dot recipe,
	// and subsequent Insert cannot append to this native transaction.
	f.leave(false)
	s := f.read()
	// Native transactions can retain both halves of a cancelled composition
	// or jk. Undo and redo count draft changes, not those empty steps.
	for count > 0 && f.state.Run(cmd) {
		if after := f.read(); after.Text != s.Text {
			s = after
			count--
		}
	}
	at := edit.NormalCaret(s.Text, s.Selection.Head)
	f.state.Select(at, at)
	f.snapshot.Set(f.read())
}

var nativeEditing = [...]editor.Command{
	edit.Backspace: editor.Backspace, edit.DeleteForward: editor.Delete,
	edit.MoveRight: editor.MoveRight, edit.MoveDown: editor.MoveDown, edit.MoveUp: editor.MoveUp,
}

func (f *ModalField) capture(ev ui.InputEvent) {
	m := f.mount
	f.clearUnseenText(m)
	switch ev.Kind {
	case ui.InputKeyUp:
		if ev.Key == m.key.Key {
			m.key = editor.InputEvent{}
		}
	case ui.InputCompose:
		m.key = editor.InputEvent{}
		f.clearJK()
		if ev.Text == "" {
			if m.composition != compositionNone {
				m.composition = compositionSettling
				f.sampleLater(m)
			}
		} else if f.grammar.Mode() == edit.Insert {
			if m.composition == compositionNone {
				f.observeNative()
			}
			m.composition = compositionMarked
		}
	case ui.InputText:
		// Tester/surface text commits a mark directly; native clients can
		// announce its end with InputCompose("") immediately before InputText.
		if m.composition != compositionNone {
			m.composition = compositionSettling
		}
		m.textUnseen = true
		f.sampleLater(m)
	}
}

func (f *ModalField) sampleLater(m *editorMount) {
	if m.posted {
		return
	}
	m.posted = true
	m.ctx.Post(func() {
		if f.mount != m {
			return
		}
		m.posted = false
		if m.composition == compositionMarked {
			return
		}
		m.composition = compositionNone
		f.observeNative()
		f.clearUnseenText(m)
		if m.cancelOnCommit {
			m.cancelOnCommit = false
			f.leave(false)
		}
	})
}

func (f *ModalField) clearUnseenText(m *editorMount) {
	if m.textUnseen {
		// A named replacement away from the caret bypasses State.OnInput.
		m.key, m.textUnseen = editor.InputEvent{}, false
		f.clearJK()
	}
}

func (f *ModalField) input(ev editor.InputEvent) bool {
	m := f.mount
	if m.composition != compositionNone {
		// The input method owns candidate keys. Also veto host shortcuts
		// such as Cmd-Enter which the system sends through during preedit.
		return ev.Kind == editor.InputKeyDown || ev.Kind == editor.InputCommand
	}
	switch ev.Kind {
	case editor.InputText, editor.InputKeyDown, editor.InputCommand, editor.InputPointerDown:
		f.observeNative()
	default:
		return false
	}
	switch ev.Kind {
	case editor.InputText:
		key := m.key
		m.key, m.textUnseen = editor.InputEvent{}, false
		if f.grammar.Mode() == edit.Insert {
			return f.insertText(ev.Text, key)
		}
		if r, n := utf8.DecodeRuneInString(ev.Text); n == len(ev.Text) && unicode.IsPrint(r) {
			f.route(keys.Key(ev.Text), key.Repeat)
		}
		return true // Normal text never falls into the buffer
	case editor.InputKeyDown:
		if ev.Key == ui.KeyUnknown {
			return false // raw modifier/position events don't type text
		}
		m.key = ev
		if ev.Mods != 0 || ev.Repeat || ev.Key != ui.KeyJ && ev.Key != ui.KeyK {
			f.clearJK()
		}
		return f.keyDown(ev)
	case editor.InputCommand:
		f.clearJK()
		m.key = editor.InputEvent{}
		switch ev.Text {
		case "undo":
			f.history(editor.Undo, 1)
		case "redo":
			f.history(editor.Redo, 1)
		case "paste", "pasteAndMatchStyle":
			f.paste()
		default:
			return false
		}
		return true
	case editor.InputPointerDown:
		m.key = editor.InputEvent{}
		f.clearJK()
		f.resolver.Reset()
		if f.grammar.Mode() != edit.Insert {
			f.leave(false)
		}
	}
	return false
}

func (f *ModalField) insertText(s string, key editor.InputEvent) bool {
	sel := f.snapshot.Peek().Selection
	source := keys.Other
	switch {
	case sel.Anchor != sel.Head:
		source = keys.Replacement
	case key.Mods == 0 && (key.Key == ui.KeyJ && s == "j" || key.Key == ui.KeyK && s == "k"):
		source = keys.Typed
		if key.Repeat {
			source = keys.RepeatedText
		}
	}
	m := f.mount
	now := m.ctx.Now()
	result := f.jk.Feed(source, s, now)
	f.cancelJKTimer()
	if result.Leave {
		at := m.jEnd - 1
		f.state.Buffer.Edit(editor.Edit{Start: at, End: m.jEnd})
		f.state.Select(at, at)
		f.observeNative() // net out j in the same native undo group and dot recipe
		f.step("jk", false)
		return true
	}
	// Even a pending j enters the buffer through native typing. System
	// replacement and preedit ranges must address text that includes it.
	if at, ok := f.jk.Deadline(); ok {
		m.jEnd = sel.Head + 1
		f.unjk = m.ctx.After(at.Sub(now), func() {
			f.unjk = nil
			f.jk.Tick(m.ctx.Now())
		})
	}
	return false
}

func (f *ModalField) cancelJKTimer() {
	if f.unjk != nil {
		f.unjk()
		f.unjk = nil
	}
}

func (f *ModalField) clearJK() {
	f.cancelJKTimer()
	f.jk.Flush()
}

func (f *ModalField) paste() {
	if f.opts.OnPaste != nil && f.opts.OnPaste(f.mount.ctx.Clipboard()) {
		return
	}
	paste := func() {
		f.state.Run(editor.Paste)
		f.observeNative()
	}
	if f.grammar.Mode() == edit.Insert {
		paste()
	} else {
		f.leave(false)
		f.state.Buffer.Transact(paste)
	}
}

func (f *ModalField) keyDown(ev editor.InputEvent) bool {
	if ev.Key == ui.KeyZ {
		switch ev.Mods {
		case ui.Cmd:
			f.history(editor.Undo, 1)
			return true
		case ui.Cmd | ui.Shift:
			f.history(editor.Redo, 1)
			return true
		}
	}
	key, types := editorKey(ev.Key, ev.Mods)
	// Plain characters go through InputText so the OS keyboard layout, not
	// our keycode mapping, supplies punctuation and shifted letters.
	if key != "" && f.route(key, ev.Repeat) {
		return true
	}
	if ev.Mods == ui.Cmd {
		switch ev.Key {
		case ui.KeyV:
			f.paste()
			return true
		case ui.KeyA, ui.KeyC, ui.KeyX:
			return false // native selection and clipboard commands
		}
	}
	if f.lines == edit.SingleLine && ev.Key == ui.KeyTab && ev.Mods&^ui.Shift == 0 {
		if f.opts.OnFocusMove != nil {
			f.opts.OnFocusMove(ev.Mods == ui.Shift)
			return true
		}
		return false
	}
	if types {
		return false
	}
	if f.grammar.Mode() == edit.Insert {
		switch ev.Key {
		case ui.KeyLeft, ui.KeyRight, ui.KeyUp, ui.KeyDown, ui.KeyHome, ui.KeyEnd,
			ui.KeyPageUp, ui.KeyPageDown, ui.KeyBackspace, ui.KeyDelete:
			return false // native navigation/selection and grapheme deletion
		}
	}
	return true // don't let the default code editor insert lines or start chords
}

func singleLine(s string) string {
	return strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(s)
}

var namedEditorKeys = map[ui.Key]string{
	ui.KeyEnter: "CR", ui.KeyEscape: "Esc", ui.KeyTab: "Tab", ui.KeyBackspace: "BS", ui.KeyDelete: "Del",
	ui.KeyLeft: "Left", ui.KeyRight: "Right", ui.KeyUp: "Up", ui.KeyDown: "Down",
	ui.KeyHome: "Home", ui.KeyEnd: "End", ui.KeyPageUp: "PageUp", ui.KeyPageDown: "PageDown",
}

var punctuationKeys = map[ui.Key]string{
	ui.KeySpace: "Space", ui.KeyMinus: "-", ui.KeyEqual: "=", ui.KeyComma: ",", ui.KeyPeriod: ".",
	ui.KeySlash: "/", ui.KeySemicolon: ";", ui.KeyQuote: "'", ui.KeyBracketLeft: "[", ui.KeyBracketRight: "]",
	ui.KeyBackslash: "\\", ui.KeyBackquote: "`",
}

func editorKey(key ui.Key, mods ui.Modifiers) (token keys.Key, types bool) {
	name, named := namedEditorKeys[key]
	if !named {
		switch {
		case key >= ui.KeyA && key <= ui.KeyZ:
			name = string(rune('a' + key - ui.KeyA))
		case key >= ui.Key0 && key <= ui.Key9:
			name = string(rune('0' + key - ui.Key0))
		default:
			name = punctuationKeys[key]
		}
		types = name != "" && mods&^(ui.Shift|ui.Alt) == 0
		if types && mods&ui.Alt == 0 || name == "" {
			return "", types
		}
	}
	var chord strings.Builder
	chord.WriteByte('<')
	for _, m := range []struct {
		mod  ui.Modifiers
		name string
	}{{ui.Ctrl, "C-"}, {ui.Alt, "M-"}, {ui.Super, "D-"}, {ui.Shift, "S-"}} {
		if mods&m.mod != 0 {
			chord.WriteString(m.name)
		}
	}
	chord.WriteString(name)
	chord.WriteByte('>')
	return keys.Key(chord.String()), types
}
