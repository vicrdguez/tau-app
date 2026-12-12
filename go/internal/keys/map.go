package keys

import (
	"slices"
	"strings"
	"time"
)

type Context string

const (
	Global       Context = "global"
	List         Context = "list"
	Sidebar      Context = "sidebar"
	Metrics      Context = "metrics"
	Reader       Context = "reader"
	Chart        Context = "chart"
	Conversation Context = "conversation"
	Decision     Context = "decision"
	Project      Context = "project"
	Editor       Context = "editor"
	Composer     Context = "composer"
	Note         Context = "note"
	Field        Context = "field"
	Connect      Context = "connect"
	Start        Context = "start"
	Hint         Context = "hint"
	Picker       Context = "picker"
	Bind         Context = "bind"
	Readback     Context = "readback"
	Reply        Context = "reply"
	Confirm      Context = "confirm"
	Outbox       Context = "outbox"
	Server       Context = "server"
	Peek         Context = "peek"
	Settings     Context = "settings"
)

var pages = []Context{Global, List, Sidebar, Metrics, Reader, Chart, Conversation, Decision, Project,
	Editor, Composer, Note, Field, Connect, Start, Hint}
var floats = []Context{Picker, Bind, Readback, Reply, Confirm, Outbox, Server, Peek, Settings}

type Mode string

const (
	Normal       Mode = "n"
	Visual       Mode = "v"
	Insert       Mode = "i"
	CommandMode  Mode = "c"
	HintMode     Mode = "h"
	ReadbackMode Mode = "rb"
	PeekMode     Mode = "ho"
	OutboxMode   Mode = "ob"
	ServerMode   Mode = "sv"
)

var modes = []Mode{Normal, Visual, Insert, CommandMode, HintMode, ReadbackMode, PeekMode, OutboxMode, ServerMode}

type CommandID string
type Tier string

const (
	Local  Tier = "local"
	Write  Tier = "write"
	Decide Tier = "decide"
)

// Entry is palette, ex and settings metadata. The handler is owned by the app.
// An Ex beginning with '-' isn't a palette entry or an ex command.
type Entry struct {
	ID         CommandID
	Ex, Desc   string
	Tier       Tier
	Kind       string
	Contexts   []Context
	Countable  bool
	Repeatable bool
	Jump       bool
	Bindings   []Binding
}

// Binding describes both the design's key and the key this device types.
// Command is empty for a builtin delegated to the host.
type Binding struct {
	Command  CommandID
	Context  Context
	Mode     Mode
	Design   []Key
	Sequence []Key
	Fixed    string // reason settings cannot move it; empty if movable
}

type binding struct {
	Binding
	shadow  bool
	operand string // a derived yank continuation, not another settings binding
}

type scope struct {
	ctx  Context
	mode Mode
}

// Map is immutable once returned by Load. Resolvers may share it.
type Map struct {
	parent   map[Context]Context
	commands map[CommandID]int
	entries  []Entry
	bindings []binding
	active   map[scope][]int
	groups   map[string]string
	leader   Key
	delay    time.Duration
	alphabet []rune
}

func (m *Map) inherits(ctx, from Context) bool {
	for c := ctx; c != ""; c = m.parent[c] {
		if c == from {
			return true
		}
	}
	return false
}

func (m *Map) root(ctx Context) Context {
	for m.parent[ctx] != "" {
		ctx = m.parent[ctx]
	}
	return ctx
}

// Applies reports where a command may act (also for a non-key invocation).
// The app still owns drawn-state preconditions, such as an open decision.
func (m *Map) Applies(id CommandID, ctx Context) bool {
	i, ok := m.commands[id]
	return ok && offeredIn(id, ctx) && slices.ContainsFunc(m.entries[i].Contexts, func(from Context) bool { return m.inherits(ctx, from) })
}

// Entries returns catalogue rows in keymap order, with effective keys. Callers
// can use Applies to dim palette rows and ActiveBindings to light a chip.
func (m *Map) Entries() []Entry {
	out := slices.Clone(m.entries)
	for i := range out {
		out[i].Contexts = slices.Clone(out[i].Contexts)
	}
	for _, b := range m.bindings {
		if b.Command != "" && b.operand == "" {
			i := m.commands[b.Command]
			out[i].Bindings = append(out[i].Bindings, copyBinding(b.Binding))
		}
	}
	return out
}

// EntriesFor removes catalogue entries intentionally omitted in a context.
// Ordinary inapplicable commands remain visible with their disabled reasons.
func (m *Map) EntriesFor(ctx Context) []Entry {
	return slices.DeleteFunc(m.Entries(), func(e Entry) bool { return !offeredIn(e.ID, ctx) })
}

func offeredIn(id CommandID, ctx Context) bool {
	// Conversation describes its objects as continuations of yank, not as
	// a standalone command that can be run from the palette.
	return ctx != Conversation || id != "textobject.tau"
}

// ActiveBindings returns the effective, unshadowed keys for this region and
// mode, including builtins. A command can have a binding here but not Apply.
func (m *Map) ActiveBindings(ctx Context, mode Mode) []Binding {
	var out []Binding
	for _, i := range m.active[scope{ctx, mode}] {
		out = append(out, copyBinding(m.bindings[i].Binding))
	}
	return out
}

func copyBinding(b Binding) Binding {
	b.Design = slices.Clone(b.Design)
	b.Sequence = slices.Clone(b.Sequence)
	return b
}

func (m *Map) keyMatches(pattern, typed Key) bool {
	return pattern == typed || (pattern == label && len(typed) == 1 && slices.Contains(m.alphabet, rune(typed[0])))
}

func (m *Map) extends(pattern, prefix []Key) bool {
	if len(pattern) < len(prefix) {
		return false
	}
	for i, k := range prefix {
		if !m.keyMatches(pattern[i], k) {
			return false
		}
	}
	return true
}

func (m *Map) overlaps(a, b []Key) bool { return m.extends(a, b) || m.extends(b, a) }

func (m *Map) shadowing(inner, outer binding) bool {
	return inner.shadow && inner.Context != outer.Context && m.inherits(inner.Context, outer.Context)
}

func (m *Map) indexBindings() {
	m.active = make(map[scope][]int)
	for ctx := range m.parent {
		for _, mode := range modes {
			var candidates []int
			for i, b := range m.bindings {
				if mode == b.Mode && m.inherits(ctx, b.Context) && readerBuiltinAvailable(ctx, b) {
					candidates = append(candidates, i)
				}
			}
			for _, i := range candidates {
				b := m.bindings[i]
				hidden := slices.ContainsFunc(candidates, func(j int) bool {
					s := m.bindings[j]
					if b.Command == "" && s.Command == "hint.select" && builtinPair(b, s) {
						return m.extends(s.Sequence, b.Sequence)
					}
					return m.shadowing(s, b) && m.overlaps(s.Sequence, b.Sequence)
				})
				if !hidden {
					k := scope{ctx, mode}
					if k == (scope{Conversation, Normal}) && b.Command == "yank" {
						m.addConversationYanks(k, b)
					} else {
						m.active[k] = append(m.active[k], i)
					}
				}
			}
		}
	}
}

// Expand only the effective Normal operator, after overrides. The same
// resolver pins its first key, cancels on Escape/focus changes and supplies
// which-key. A bad operand is never replayed as Compose or another command.
func (m *Map) addConversationYanks(k scope, b binding) {
	add := func(keys []Key, desc string) {
		continuation := b
		continuation.Design = append(slices.Clone(b.Design), keys...)
		continuation.Sequence = append(slices.Clone(b.Sequence), keys...)
		continuation.operand = desc
		m.active[k] = append(m.active[k], len(m.bindings))
		m.bindings = append(m.bindings, continuation)
	}
	add([]Key{"y"}, "copy block")
	for _, prefix := range []Key{"i", "a"} {
		for _, obj := range []struct {
			key  Key
			desc string
		}{{"p", "copy block"}, {"m", "copy message"}, {"w", "copy first word"}, {"s", "copy first sentence"}} {
			add([]Key{prefix, obj.key}, obj.desc)
		}
	}
}

// The shared table still describes character reading for other contexts.
func readerBuiltinAvailable(ctx Context, b binding) bool {
	if b.operand != "" {
		return false // indexed once, alongside their base operator
	}
	if ctx == Conversation && b.Context == Reader && b.Command == "" {
		switch Written(b.Design) {
		case "h", "l", "w", "b", "e", "0", "$", "(", ")", "*", "#", "zh", "zl":
			return false
		}
	}
	return true
}

// WhichEntry is one continuation from the same bindings the resolver uses.
// Apps can additionally dim a command for drawn-state preconditions.
type WhichEntry struct {
	Key     Key
	Desc    string
	Group   bool
	Applies bool
	Command CommandID
}

type WhichKey struct {
	Prefix  []Key
	Label   string
	Entries []WhichEntry
}

// The display order in grammar.md §5. Unlisted continuations follow in table order.
var groupOrder = map[string]string{
	"<leader>": "acopmrthn.;y", "<leader>a": "dr", "<leader>c": "nxcmtf", "<leader>o": "hctfpms",
	"<leader>p": "barof", "<leader>m": "nwsr", "<leader>r": "utcp", "<leader>t": "fshbd", "<leader>h": "kts",
}

func (m *Map) whichKey(k scope, prefix []Key) *WhichKey {
	if len(prefix) == 0 {
		return nil
	}
	live := m.active[k]
	continues := func(b binding) bool {
		return b.Command != "" && b.Mode == k.mode && len(b.Sequence) > len(prefix) && m.extends(b.Sequence, prefix)
	}
	if !slices.ContainsFunc(live, func(i int) bool { return continues(m.bindings[i]) }) {
		return nil // e.g. the editor's builtin d -> dd is not a which-key group
	}
	root := m.root(k.ctx)
	wk := &WhichKey{Prefix: slices.Clone(prefix), Label: m.groups[Written(prefix)]}
	for i, b := range m.bindings {
		if !continues(b) || m.root(b.Context) != root || b.operand != "" && k != (scope{Conversation, Normal}) {
			continue
		}
		key := b.Sequence[len(prefix)]
		group := len(b.Sequence) > len(prefix)+1
		e := WhichEntry{Key: key, Applies: slices.Contains(live, i) && m.Applies(b.Command, k.ctx), Group: group}
		if group {
			e.Desc = m.groups[Written(b.Sequence[:len(prefix)+1])]
			if e.Desc == "" {
				e.Desc = Display(b.Sequence[:len(prefix)+1])
			}
		} else {
			e.Command = b.Command
			e.Desc = b.operand
			if e.Desc == "" {
				e.Desc = m.entries[m.commands[b.Command]].Desc
			}
		}
		j := slices.IndexFunc(wk.Entries, func(old WhichEntry) bool { return old.Key == key && old.Group == group })
		if j < 0 {
			wk.Entries = append(wk.Entries, e)
		} else if !wk.Entries[j].Applies && e.Applies {
			wk.Entries[j] = e
		}
	}
	order := groupOrder[Written(prefix)]
	rank := func(k Key) int {
		if n := strings.Index(order, string(k)); n >= 0 {
			return n
		}
		return len(order)
	}
	slices.SortStableFunc(wk.Entries, func(a, b WhichEntry) int {
		if a.Group != b.Group {
			if a.Group {
				return -1
			}
			return 1
		}
		return rank(a.Key) - rank(b.Key)
	})
	return wk
}

// HintLabels deals n prefix-free labels in home-row order. Each deal has one
// width, so a label cannot accidentally pick a target before its last key.
func (m *Map) HintLabels(n int) []string {
	if n <= 0 {
		return nil
	}
	base := len(m.alphabet)
	width := 1
	for x := n - 1; x >= base; x /= base {
		width++
	}
	out := make([]string, n)
	buf := make([]rune, width)
	for i := range out {
		x := i
		for j := width - 1; j >= 0; j-- {
			buf[j] = m.alphabet[x%base]
			x /= base
		}
		out[i] = string(buf)
	}
	return out
}
