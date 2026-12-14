package app

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/content"
)

// ReaderPin is the target to capture at the first key of a shell command.
// The conversation reference disambiguates equal entry IDs across projects.
type ReaderPin struct {
	Ref  client.ConvRef
	Stop ReaderStop
}

type ReaderJump uint8

const (
	ReaderAllStops ReaderJump = iota
	ReaderMessages
	ReaderTools
)

type ReaderActionKind uint8

const (
	ReaderActivate ReaderActionKind = iota + 1
	ReaderOlder
	ReaderContinue
)

type ReaderAction struct {
	Kind ReaderActionKind
	Pin  ReaderPin
	Task client.TaskID // for Continue, the run seen on the clicked row
}

// ReaderMarkdown is a draw request, not a whole second Markdown view. Start
// is the byte offset in the content block, available to the selection adapter.
// Streaming requests have no cursor stop.
type ReaderMarkdown struct {
	Pin       ReaderPin
	EntryKind client.EntryKind
	Source    string
	Document  string // full content block, e.g. for its reference definitions
	Start     int
	ClipEnd   int // nonzero only for the final visible row; byte end in Document
	Streaming bool
	Muted     bool
	Read      func() string // per-block source for a mounted streaming surface
	Done      func() bool   // true when this block is no longer the tail
	display   func() string
	extraGap  func() float32
}

type ReaderOptions struct {
	// Variant is read in style bindings so palette changes need no remount.
	Variant        func() Variant
	Measure        func() float32 // text width in DIPs; nil uses the spec's 840
	Motion         bool
	MotionEnabled  func() bool // live preference; falls back to Motion
	Now            func() time.Time
	InColumn       bool // the host provides a measured column and its outer margins
	Markdown       func(ReaderMarkdown)
	StreamMarkdown func(ReaderMarkdown)
	CursorActive   func() bool
	Selected       func(ReaderStop) bool
	OnAnchor       func(ReaderPin, ui.Element)
	OnPress        func()
	ContinueWhy    func(client.TaskID) string
	OnSelect       func(ReaderPin)
	OnAction       func(ReaderAction)
}

// ReaderNavigation belongs to a reader slot, not the server model. Keep one
// across remounts to remember each conversation's cursor/disclosures and to
// keep an explicit pause even when switching conversations at the end.
type ReaderNavigation struct {
	paused *ui.Signal[bool]
	byRef  map[client.ConvRef]*readerPosition
}

type readerPosition struct {
	cursor *ui.Signal[ReaderStop]
	folds  *ui.Signal[folds]
}

func (n *ReaderNavigation) Paused() bool { return n.paused != nil && n.paused.Peek() }

// ConversationReader is the mounted reader. The shell owns keys and routes;
// this handle exposes only transcript operations and stable pins.
type ConversationReader struct {
	ref         client.ConvRef
	store       *ui.Store[client.Model]
	nav         *ReaderNavigation
	position    *readerPosition
	options     ReaderOptions
	chosen      *ui.Selector[ReaderStop]
	cursor      *ui.Memo[ReaderStop]
	rows        *ui.Memo[[]item]
	visible     *ui.Memo[[]item]
	list        *ui.ListElement[item, ReaderStop]
	now         *ui.Signal[int64]
	derivations uint64 // wake-budget diagnostic; incremented only by the row memo
}

// MountConversationReader draws the native transcript and its working line.
// Mount under a height-bounded stage (not a ScrollView). Remount on ref change
// with the same nav; there is no window, composer, keymap or transport here.
func MountConversationReader(store *ui.Store[client.Model], ref client.ConvRef, nav *ReaderNavigation, options ReaderOptions) *ConversationReader {
	if nav.paused == nil {
		nav.paused = ui.NewSignal(false)
		nav.byRef = make(map[client.ConvRef]*readerPosition)
	}
	p := nav.byRef[ref]
	if p == nil {
		p = &readerPosition{cursor: ui.NewSignal(ReaderStop{}), folds: ui.NewSignalFunc(folds(nil), maps.Equal)}
		nav.byRef[ref] = p
	}
	r := &ConversationReader{ref: ref, store: store, nav: nav, position: p, options: options}
	structure := store.SelectFunc(func(m *client.Model) shown {
		c := r.conv(m)
		s := shown{Entries: c.Entries, Blocks: c.Blocks, Tools: c.Tools, Gap: c.Gap, State: c.Live.State, Writing: c.Live.Writing}
		if s.State == client.Failed || s.State == client.Stopped {
			s.Task, s.Reason, s.Detail = c.Live.Task, c.Live.Reason, c.Live.Detail
		}
		return s
	}, sameShown)
	r.rows = ui.NewMemoFunc(func() []item {
		r.derivations++
		return readerTranscript(structure.Get(), p.folds.Get())
	}, slices.Equal)
	r.visible = ui.NewMemoFunc(func() []item {
		all := r.rows.Get()
		for i, row := range all {
			if row.Hidden {
				out := slices.Clone(all[:i])
				for _, rest := range all[i+1:] {
					if !rest.Hidden {
						out = append(out, rest)
					}
				}
				return out
			}
		}
		return all
	}, slices.Equal)
	r.cursor = ui.NewMemo(func() ReaderStop {
		key, rows := p.cursor.Get(), r.visible.Get()
		if key.selectable() && slices.ContainsFunc(rows, func(row item) bool { return row.Key == key }) {
			return key
		}
		return lastStop(rows)
	})
	r.chosen = ui.NewSelector(r.cursor)
	r.body()
	if i := r.index(p.cursor.Peek()); i >= 0 {
		r.list.HoldPlace()
		r.list.ScrollTo(i, style.Start)
	}
	return r
}

// Clip a whole message block before splitting it into keyboard stops. Retain
// the original in Block.Text for source actions; only Source is painted.
func readerTranscript(s shown, f folds) []item {
	type cut struct {
		original string
		end      int
		lines    int
	}
	var cuts map[ReaderStop]cut
	for i, b := range s.Blocks {
		if b.Kind != client.TextBlock {
			continue
		}
		prefix, omitted := content.Clip(b.Text)
		if omitted == 0 {
			continue
		}
		entry := slices.IndexFunc(s.Entries, func(e client.Entry) bool { return e.ID == b.Entry })
		if entry < 0 || s.Entries[entry].Kind == client.Result || s.Entries[entry].Kind == client.Chrome {
			continue
		}
		if cuts == nil {
			s.Blocks = slices.Clone(s.Blocks)
			cuts = make(map[ReaderStop]cut)
		}
		cuts[ReaderStop{Entry: b.Entry, Block: b.Index}] = cut{b.Text, len(prefix), omitted}
		s.Blocks[i].Text = prefix
	}
	rows := transcript(s, f)
	foldLongReaderInputs(rows, s.Blocks, f)
	for i := len(rows) - 1; len(cuts) != 0 && i >= 0; i-- {
		row := &rows[i]
		if row.Key.Kind != ReaderText {
			continue
		}
		if c, ok := cuts[ReaderStop{Entry: row.Key.Entry, Block: row.Key.Block}]; ok {
			row.Block.Text = c.original
			if c.lines != 0 {
				row.ClipEnd = c.end
				row.Label = fmt.Sprintf("… %d more lines", c.lines)
				// The omission line interrupts the prose before the next row.
				if i+1 < len(rows) {
					rows[i+1].MarkdownGap = 0
				}
				c.lines = 0
				cuts[ReaderStop{Entry: row.Key.Entry, Block: row.Key.Block}] = c
			}
		}
	}
	return rows
}

func foldLongReaderInputs(rows []item, blocks []client.Block, f folds) {
	const linesBeforeFold = 12
	inputs := make(map[client.EntryID]int)
	for _, b := range blocks {
		if b.Kind == client.TextBlock && b.Text != "" {
			inputs[b.Entry] += strings.Count(strings.TrimSuffix(b.Text, "\n"), "\n") + 1
		}
	}
	for i := range rows {
		head := &rows[i]
		if head.Key.Kind != ReaderHead || !head.InputLane || inputs[head.Entry.ID] <= linesBeforeFold {
			continue
		}
		head.Foldable, head.Open = true, f[head.Key]
		head.Label = fmt.Sprintf("%d lines", inputs[head.Entry.ID])
		if head.Open {
			continue
		}
		for j := i + 1; j < len(rows) && rows[j].InputLane && rows[j].Entry.ID == head.Entry.ID; j++ {
			body := &rows[j]
			if body.Key.Kind == ReaderText && head.Source == "" {
				line, _, _ := strings.Cut(body.Source, "\n")
				head.Source = plainLabel(line)
			}
			body.Hidden = true
		}
		head.EndMessage = true
	}
}

func (r *ConversationReader) conv(m *client.Model) client.Conv {
	for _, c := range m.Open {
		if c.Ref == r.ref {
			return c
		}
	}
	return client.Conv{}
}

func sameShown(a, b shown) bool {
	return a.Gap == b.Gap && a.State == b.State && a.Writing == b.Writing && a.Task == b.Task && a.Reason == b.Reason && a.Detail == b.Detail &&
		slices.Equal(a.Entries, b.Entries) && slices.Equal(a.Blocks, b.Blocks) &&
		slices.EqualFunc(a.Tools, b.Tools, func(x, y client.Tool) bool { return x.Call == y.Call })
}

func (r *ConversationReader) pin(s ReaderStop) ReaderPin { return ReaderPin{Ref: r.ref, Stop: s} }

// Cursor returns the explicit cursor pin, or the last stop if the reader
// opened following the end without a saved cursor.
func (r *ConversationReader) Cursor() ReaderPin {
	return r.pin(r.cursor.Peek())
}

func lastStop(rows []item) ReaderStop {
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i].Key.selectable() {
			return rows[i].Key
		}
	}
	return ReaderStop{}
}

// Stops returns a snapshot for motions such as gg and for shell hints.
func (r *ConversationReader) Stops() []ReaderStop { return stops(r.visible.Peek()) }

func (r *ConversationReader) index(s ReaderStop) int {
	return slices.IndexFunc(r.visible.Peek(), func(i item) bool { return i.Key == s })
}

func (r *ConversationReader) action(kind ReaderActionKind, p ReaderPin) {
	if r.options.OnAction != nil {
		r.options.OnAction(ReaderAction{Kind: kind, Pin: p})
	}
}

func (r *ConversationReader) selectRow(key ReaderStop) {
	r.position.cursor.Set(key)
	if r.options.OnSelect != nil {
		r.options.OnSelect(r.pin(key))
	}
}

// Select reveals a real stop without requesting history. Selecting a stop
// already in view does not interrupt follow.
func (r *ConversationReader) Select(key ReaderStop) bool {
	i := r.index(key)
	if !key.selectable() || i < 0 || !r.list.Valid() {
		return false
	}
	r.selectRow(key)
	first, last := r.list.Visible()
	if i < first || i >= last {
		r.list.HoldPlace()
		align := style.Start
		if i >= last {
			align = style.End
		}
		r.list.ScrollTo(i, align)
	}
	return true
}

// Only an explicit move to the top (or a retry) asks for older history.
// Holding the top stop also keeps it in place when a delayed page arrives.
func (r *ConversationReader) moveToTop() {
	if !r.list.Valid() {
		return
	}
	if keys := r.Stops(); len(keys) != 0 {
		r.selectRow(keys[0])
		r.list.HoldPlace()
		r.list.ScrollTo(0, style.Start)
	}
	r.requestOlder(true)
}

func (r *ConversationReader) requestOlder(allowRetry bool) {
	if !r.list.Valid() {
		return
	}
	m := r.store.Peek()
	c := r.conv(&m)
	if (allowRetry || c.OlderError == "") && canRequestOlder(&m, c) {
		r.action(ReaderOlder, r.Cursor())
	}
}

func canRequestOlder(m *client.Model, c client.Conv) bool {
	return c.ReceivedAt.Present && !c.OlderDone && !c.OlderPending && c.StreamRefusal.Code == "" &&
		m.Authorization.Code == "" && m.Link.State != client.Revoked
}

// Move implements the transcript walk and message/tool jumps. Count can be
// negative. The shell maps j/k and the jump commands to this method.
func (r *ConversationReader) Move(count int, jump ReaderJump) bool {
	if count == 0 {
		return false
	}
	keys := r.Stops()
	if len(keys) == 0 {
		return false
	}
	from := slices.Index(keys, r.Cursor().Stop)
	at := from
	dir := 1
	if count < 0 {
		dir = -1
	}
	for i := at + dir; i >= 0 && i < len(keys); i += dir {
		s := keys[i]
		if jump == ReaderMessages && s.Kind != ReaderHead || jump == ReaderTools && s.Kind != ReaderTool && s.Kind != ReaderToolGroup {
			continue
		}
		at = i
		count -= dir
		if count == 0 {
			break
		}
	}
	if dir < 0 && at == 0 {
		r.moveToTop()
		return at != from
	}
	if at < 0 || at == from {
		return false
	}
	if at == len(keys)-1 && !r.nav.Paused() {
		r.ScrollToEnd()
		return true
	}
	return r.Select(keys[at])
}

// Activate uses the pinned stop, not the row's current index or cursor. A
// disclosure is local; other activations are routed to the shell.
func (r *ConversationReader) Activate(p ReaderPin) bool {
	if p.Ref != r.ref || !p.Stop.selectable() || !r.list.Valid() {
		return false
	}
	i := r.index(p.Stop)
	if i < 0 {
		return false
	}
	row := r.visible.Peek()[i]
	if row.Foldable {
		return r.SetFold(p, !row.Open)
	}
	r.action(ReaderActivate, p)
	return true
}

func (r *ConversationReader) SetFold(p ReaderPin, open bool) bool {
	if p.Ref != r.ref || !r.list.Valid() {
		return false
	}
	for _, row := range r.rows.Peek() {
		if row.Key != p.Stop || !row.Foldable {
			continue
		}
		if row.Open != open {
			f := maps.Clone(r.position.folds.Peek())
			if f == nil {
				f = make(folds)
			}
			f[row.Key] = open
			r.list.HoldPlace()
			r.position.folds.Set(f)
		}
		if !row.Hidden {
			r.Select(p.Stop)
		}
		return true
	}
	return false
}

func (r *ConversationReader) FoldAll(open bool) {
	if !r.list.Valid() {
		return
	}
	f := make(folds)
	for _, row := range r.rows.Peek() {
		if row.Foldable {
			f[row.Key] = open
		}
	}
	r.list.HoldPlace()
	r.position.folds.Set(f)
}

func (r *ConversationReader) AtEnd() bool { return r.list.AtEnd() }

// ScrollToEnd is G and the latest badge's action. It resumes follow even
// when the current viewport already shows the end.
func (r *ConversationReader) ScrollToEnd() {
	if !r.list.Valid() {
		return
	}
	r.nav.paused.Set(false)
	r.list.ScrollToEnd()
	r.position.cursor.Set(ReaderStop{})
	if key := lastStop(r.visible.Peek()); key.selectable() && r.options.OnSelect != nil {
		r.options.OnSelect(r.pin(key))
	}
}

func (r *ConversationReader) ToggleFollow() {
	if !r.list.Valid() {
		return
	}
	if r.nav.Paused() || !r.AtEnd() {
		r.ScrollToEnd()
		return
	}
	r.nav.paused.Set(true)
	r.list.HoldPlace()
}

func (r *ConversationReader) holdIfPaused() {
	if r.list != nil && r.nav.Paused() {
		r.list.HoldPlace()
	}
}
