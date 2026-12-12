package keys

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/BurntSushi/toml"
)

// Load compiles the design's keymap and applies the [keys] section of settings
// to it. Unrelated settings are ignored. A bad design is fatal; bad overrides
// are reported by source line, and the surviving moves apply as one batch.
func Load(keymap, settings []byte) (*Map, []OverrideError, error) {
	m, err := loadDesign(keymap)
	if err != nil {
		return nil, nil, err
	}
	problems := m.override(settings)
	m.indexBindings()
	return m, problems, nil
}

type rawMap struct {
	Meta struct {
		Schema       int
		Leader       string
		Delay        int64  `toml:"whichkey_delay_ms"`
		Alphabet     string `toml:"hint_alphabet"`
		JumplistSize int    `toml:"jumplist_size"`
	}
	Contexts map[Context]Context
	Groups   map[string]string
	Builtin  map[string][]string
	Command  []rawCommand
}

type rawCommand struct {
	ID              CommandID
	Ex, Desc, Kind  string
	Note, Effect    string
	Object          string
	Tier            Tier
	Ctx             []Context
	Wire            []string
	Chars           map[string]string
	Countable, Jump bool
	LocalOnly       bool `toml:"local_only"`
	ConfirmLocal    bool `toml:"confirm_local"`
	Repeatable      *bool
	Keys            []rawBinding
}

type rawBinding struct {
	Mode         Mode
	Ctx          Context
	Seq, Shadows string
	AliasOf      CommandID `toml:"alias_of"`
	TUI          string
	TUIAlt       string `toml:"tui_alt"`
}

func loadDesign(data []byte) (*Map, error) {
	var raw rawMap
	md, err := toml.Decode(string(data), &raw)
	if err != nil {
		return nil, fmt.Errorf("KL0 keymap.toml: %w", err)
	}
	if extra := md.Undecoded(); len(extra) != 0 {
		return nil, fmt.Errorf("KL0 unknown keymap field %s", extra[0])
	}
	leaderSeq, err := Parse(raw.Meta.Leader)
	if err != nil || len(leaderSeq) != 1 || leaderSeq[0] != space || raw.Meta.Schema != 1 || raw.Meta.Delay <= 0 || raw.Meta.Delay > math.MaxInt64/int64(time.Millisecond) {
		return nil, fmt.Errorf("KL0 invalid keymap [meta]")
	}
	m := &Map{parent: raw.Contexts, commands: make(map[CommandID]int), groups: make(map[string]string),
		leader: leaderSeq[0], delay: time.Duration(raw.Meta.Delay) * time.Millisecond, alphabet: []rune(raw.Meta.Alphabet)}
	if len(m.alphabet) < 2 {
		return nil, fmt.Errorf("KL0 hint alphabet needs at least two letters")
	}
	for i, r := range m.alphabet {
		if r < 'a' || r > 'z' || slices.Contains(m.alphabet[:i], r) {
			return nil, fmt.Errorf("KL0 invalid or duplicate hint letter %q", r)
		}
	}
	if err := m.checkContexts(); err != nil {
		return nil, err
	}
	for s, desc := range raw.Groups {
		prefix, err := parse(s, m.leader)
		if err != nil || desc == "" || m.groups[Written(prefix)] != "" {
			return nil, fmt.Errorf("KL8 invalid or duplicate which-key group %q", s)
		}
		m.groups[Written(prefix)] = desc
	}
	if err := m.addCommands(raw.Command); err != nil {
		return nil, err
	}
	if err := m.addBuiltins(raw.Builtin); err != nil {
		return nil, err
	}
	if err := m.checkBindings(); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *Map) checkContexts() error {
	for _, ctx := range append(slices.Clone(pages), floats...) {
		if _, ok := m.parent[ctx]; !ok {
			return fmt.Errorf("KL0 missing context %s", ctx)
		}
	}
	for ctx, parent := range m.parent {
		if !slices.Contains(pages, ctx) && !slices.Contains(floats, ctx) {
			return fmt.Errorf("KL0 unknown context %s", ctx)
		}
		if _, ok := m.parent[parent]; parent != "" && !ok {
			return fmt.Errorf("KL0 unknown parent %s of %s", parent, ctx)
		}
		if slices.Contains(floats, ctx) && parent != "" {
			return fmt.Errorf("FK13 float %s must be a root", ctx)
		}
		if ctx == Global && parent != "" {
			return fmt.Errorf("KL0 global must be a root")
		}
	}
	for ctx := range m.parent {
		for at, depth := ctx, 0; at != ""; at, depth = m.parent[at], depth+1 {
			if depth == len(m.parent) {
				return fmt.Errorf("KL0 context cycle at %s", ctx)
			}
		}
		if slices.Contains(pages, ctx) && m.root(ctx) != Global {
			return fmt.Errorf("KL0 %s must inherit global", ctx)
		}
	}
	for child, parent := range m.parent {
		switch parent {
		case Decision:
			return fmt.Errorf("KL4 %s cannot inherit answer authority from decision", child)
		case Conversation:
			return fmt.Errorf("FK8 %s cannot inherit run control from conversation", child)
		case Composer, Start:
			return fmt.Errorf("FK7 %s cannot inherit send keys from %s", child, parent)
		}
	}
	return nil
}

func (m *Map) addCommands(commands []rawCommand) error {
	exNames := make(map[string]bool)
	for _, c := range commands {
		if _, exists := m.commands[c.ID]; c.ID == "" || exists || c.Ex == "" || exNames[c.Ex] {
			return fmt.Errorf("KL1 missing or duplicate command id/ex: %q / %q", c.ID, c.Ex)
		}
		if !strings.HasPrefix(c.Ex, "-") {
			exNames[c.Ex] = true
		}
		if !slices.Contains([]string{"command", "motion", "operator", "textobject", "modal"}, c.Kind) ||
			(c.Tier != Local && c.Tier != Write && c.Tier != Decide) || len(c.Ctx) == 0 {
			return fmt.Errorf("KL0 %s: invalid kind, tier or context", c.ID)
		}
		if c.Desc == "" || utf8.RuneCountInString(c.Desc) > 32 {
			return fmt.Errorf("KL8 %s: description must have 1–32 characters", c.ID)
		}
		for _, ctx := range c.Ctx {
			if _, ok := m.parent[ctx]; !ok {
				return fmt.Errorf("KL0 %s: unknown context %s", c.ID, ctx)
			}
		}
		if err := checkAuthority(c); err != nil {
			return err
		}
		m.commands[c.ID] = len(m.entries)
		m.entries = append(m.entries, Entry{ID: c.ID, Ex: c.Ex, Desc: c.Desc, Tier: c.Tier, Kind: c.Kind,
			Contexts: c.Ctx, Countable: c.Countable, Jump: c.Jump,
			Repeatable: c.Tier == Local && c.ID != "readback.confirm" && c.ID != "confirm.keys" && c.ID != "hint.select" && (c.Repeatable == nil || *c.Repeatable)})
		for _, k := range c.Keys {
			b, err := m.commandBinding(c, k)
			if err != nil {
				return err
			}
			m.bindings = append(m.bindings, b)
		}
	}
	for _, c := range commands {
		for _, k := range c.Keys {
			if k.AliasOf == "" {
				continue
			}
			i, ok := m.commands[k.AliasOf]
			if !ok || m.entries[i].Tier != c.Tier || !m.Applies(k.AliasOf, k.Ctx) {
				return fmt.Errorf("KL16 %s: invalid alias of %s", c.ID, k.AliasOf)
			}
		}
	}
	return nil
}

func (m *Map) commandBinding(c rawCommand, k rawBinding) (binding, error) {
	bad := func(rule, why string) (binding, error) {
		return binding{}, fmt.Errorf("%s %s %s in %s/%s: %s", rule, c.ID, k.Seq, k.Ctx, k.Mode, why)
	}
	parsed, err := parse(k.Seq, m.leader)
	if _, ok := m.parent[k.Ctx]; err != nil || !ok || !slices.Contains(modes, k.Mode) || (k.Shadows != "" && k.Shadows != "parent") {
		return bad("KL0", "invalid key, context, mode or shadows")
	}
	if k.TUIAlt != "" {
		if _, err := parse(k.TUIAlt, m.leader); err != nil {
			return bad("KL0", "invalid terminal alternative")
		}
	}
	if slices.Contains(parsed, label) && (c.ID != "hint.select" || k.Mode != HintMode || k.Ctx != Hint || len(parsed) != 1) {
		return bad("KL0", "<label> is the hint selection key only")
	}
	if !slices.ContainsFunc(c.Ctx, func(ctx Context) bool { return m.inherits(k.Ctx, ctx) || m.inherits(ctx, k.Ctx) }) {
		if k.Mode == Insert {
			return bad("KL14", "Insert binding cannot apply in this context")
		}
		return bad("KL2", "binding can never apply in this context")
	}
	if (k.Mode == Normal || k.Mode == Visual) && digit(parsed[0]) && parsed[0] != "0" {
		return bad("KL2", "starts with a count digit")
	}
	if m.bareSend(c.ID, k.Ctx, parsed) {
		return bad("FK7", "bare Enter cannot send from a composer")
	}
	if reserved(c.Tier, k.Mode, parsed) {
		return bad("KL5", "reserved local key")
	}
	b := binding{Binding: Binding{Command: c.ID, Context: k.Ctx, Mode: k.Mode, Design: parsed, Sequence: parsed}, shadow: k.Shadows == "parent"}
	b.Fixed = fixed(b, c.Tier)
	return b, nil
}

// Builtin scopes and the editor's nested grammar are distinct. At the top
// level d/dd, c/cc and y/yy may both be delegated to edit, but text objects
// aren't top-level bindings and never hide Insert/Append.
var builtinScopes = map[string][]scope{
	"list_motions": {{List, Normal}}, "reader_motions": {{Reader, Normal}, {Reader, Visual}},
	"editor_normal": {{Editor, Normal}, {Editor, Visual}}, "editor_insert": {{Editor, Insert}},
	"visual": {{Global, Visual}}, "hint": {{Hint, HintMode}},
	"editor_textobjects": nil, "timeout_ok": nil, "pending": nil,
}

func (m *Map) addBuiltins(sets map[string][]string) error {
	if !slices.Equal(sets["timeout_ok"], []string{"jk"}) || !slices.Equal(sets["pending"], []string{"<Esc>"}) {
		return fmt.Errorf("KL0 only Insert jk is timed and Esc cancels a pending prefix")
	}
	for _, name := range slices.Sorted(maps.Keys(builtinScopes)) {
		if len(sets[name]) == 0 {
			return fmt.Errorf("KL0 missing builtin set %s", name)
		}
		for _, s := range sets[name] {
			parsed, err := parse(s, m.leader)
			if err != nil || slices.Contains(parsed, label) {
				return fmt.Errorf("KL0 invalid builtin %s key %q", name, s)
			}
			if name == "editor_insert" && slices.Equal(parsed, []Key{"j", "k"}) {
				continue // InsertEscape owns the only timed binding.
			}
			for _, k := range builtinScopes[name] {
				m.bindings = append(m.bindings, binding{Binding: Binding{Context: k.ctx, Mode: k.mode, Design: parsed, Sequence: parsed, Fixed: "builtin key"}})
			}
		}
	}
	// Physical arrows walk the same stops as j/k in the Go Conversation.
	for _, mode := range []Mode{Normal, Visual} {
		for _, key := range []Key{"<Up>", "<Down>"} {
			seq := []Key{key}
			m.bindings = append(m.bindings, binding{Binding: Binding{Context: Conversation, Mode: mode, Design: seq, Sequence: seq, Fixed: "builtin key"}})
		}
	}
	for name := range sets {
		if _, ok := builtinScopes[name]; !ok {
			return fmt.Errorf("KL0 unknown builtin set %s", name)
		}
	}
	return nil
}
