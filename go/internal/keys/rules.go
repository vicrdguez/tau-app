package keys

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Call names from client.md §4. This checks the table, not dispatch: keys
// neither depends on the client nor invokes a call.
const wireCalls = "pair projects extensions models options bind addExtensions removeExtensions setOptions create conversations open history input continue stop setModel inbox decision answer timeline faults telemetry metrics"

func checkAuthority(c rawCommand) error {
	for _, call := range c.Wire {
		if !slices.Contains(strings.Fields(wireCalls), call) {
			return fmt.Errorf("KL7 %s: unknown wire call %s", c.ID, call)
		}
	}
	if slices.Contains(c.Wire, "answer") && c.Tier != Decide {
		return fmt.Errorf("KL4g %s: a command that sends answer must be decide-tier", c.ID)
	}
	if c.Tier == Decide || c.ID == "auth.answer" || c.ID == "auth.again" {
		want := "<leader>ad"
		if c.ID == "auth.again" {
			want = "<leader>ar"
		}
		if (c.ID != "auth.answer" && c.ID != "auth.again") || c.Tier != Decide || c.Countable ||
			(c.Repeatable != nil && *c.Repeatable) || !slices.Equal(c.Ctx, []Context{Decision}) ||
			!slices.Equal(c.Wire, []string{"answer"}) || len(c.Keys) != 1 || c.Keys[0].Mode != Normal ||
			(c.Keys[0].Ctx != Decision && c.Keys[0].Ctx != Global) || c.Keys[0].Seq != want {
			return fmt.Errorf("KL4 %s: answer keys are uncounted, fresh Normal keys under <leader>a, only in Decision", c.ID)
		}
	}
	switch c.ID {
	case "readback.confirm", "confirm.keys":
		ctx, want := Readback, []string{"y"}
		if c.ID == "confirm.keys" {
			ctx, want = Confirm, []string{"y", "n", "<Esc>", "q"}
		}
		if c.Tier != Local || c.Countable || (c.Repeatable != nil && *c.Repeatable) || !slices.Equal(c.Ctx, []Context{ctx}) || len(c.Keys) != len(want) {
			return fmt.Errorf("FA8 %s: confirmation only takes a fresh y", c.ID)
		}
		for _, k := range c.Keys {
			if k.Ctx != ctx || k.Mode != ReadbackMode || !slices.Contains(want, k.Seq) {
				return fmt.Errorf("FA8 %s: confirmation only takes a fresh y", c.ID)
			}
		}
	case "conv.stop", "conv.continue":
		if !slices.Equal(c.Ctx, []Context{Conversation}) || c.Tier != Write || c.Countable {
			return fmt.Errorf("FK8 %s: run control applies only in the conversation", c.ID)
		}
	case "composer.send", "start.send":
		ctx := Composer
		if c.ID == "start.send" {
			ctx = Start
		}
		if !slices.Equal(c.Ctx, []Context{ctx}) || c.Tier != Write || c.Countable || len(c.Keys) != 2 ||
			!slices.ContainsFunc(c.Keys, func(k rawBinding) bool { return k.Mode == Normal }) ||
			!slices.ContainsFunc(c.Keys, func(k rawBinding) bool { return k.Mode == Insert }) {
			return fmt.Errorf("FK7 %s: desktop send requires Cmd-Enter in Normal and Insert", c.ID)
		}
		for _, k := range c.Keys {
			if k.Seq != "<D-CR>" || k.Ctx != ctx {
				return fmt.Errorf("FK7 %s: desktop send requires Cmd-Enter in %s", c.ID, ctx)
			}
		}
	}
	return nil
}

// The two named send commands stay on Cmd-Enter, and another write (such
// as follow-up) must not reintroduce bare Enter via an inherited binding.
func (m *Map) bareSend(id CommandID, bound Context, seq []Key) bool {
	if !slices.Equal(seq, []Key{enter}) || m.entries[m.commands[id]].Tier == Local {
		return false
	}
	for _, ctx := range []Context{Composer, Start} {
		if m.inherits(ctx, bound) && m.Applies(id, ctx) {
			return true
		}
	}
	return false
}

func exitKey(k Key) bool {
	_, base := chord(k)
	return base == "Esc" || k == "<C-[>" || k == "<C-c>"
}

func fixed(b binding, tier Tier) string {
	switch {
	case tier == Decide || b.Context == Readback || b.Context == Confirm || b.Context == Reply:
		return "authority keys do not move"
	case b.Command == "composer.send" || b.Command == "start.send":
		return "send stays on Cmd-Enter"
	case slices.ContainsFunc(b.Design, exitKey) || (slices.Equal(b.Design, []Key{"q"}) && (b.Command == "float.close" || slices.Contains(floats, b.Context))):
		return "exit keys do not move"
	case slices.Contains(b.Design, label):
		return "hint labels do not move"
	case b.Context == Settings:
		return "the settings float keeps its own keys"
	case b.shadow:
		return "this key masks a parent binding"
	}
	return ""
}

func reserved(tier Tier, mode Mode, seq []Key) bool {
	if tier == Local {
		return false
	}
	if slices.ContainsFunc(seq, exitKey) {
		return true
	}
	s := Written(seq)
	if slices.Contains([]string{"q", "u", "<C-r>", "."}, s) {
		return true
	}
	return (mode == Normal || mode == Visual) && slices.Contains([]string{"dd", "D", "x", "X", "s", "S", "r", "R", "p", "P", "@", "ZQ"}, s)
}

func (m *Map) bindingRules(b binding) (rule, reason string) {
	if b.Mode == Insert {
		if len(b.Sequence) != 1 {
			return "KL14", "Insert keys must be single keys (except typed jk)"
		}
		k := b.Sequence[0]
		mods, base := chord(k)
		if base != "CR" && !exitKey(k) && k != "<Tab>" && k != "<S-Tab>" {
			r, n := utf8.DecodeRuneInString(base)
			if mods&0b0110 != 0 && n == len(base) && unicode.IsPrint(r) {
				if !slices.ContainsFunc(m.bindings, func(n binding) bool {
					return n.Command == b.Command && n.Mode == Normal && n.Context == b.Context && slices.Equal(n.Sequence, b.Sequence)
				}) {
					return "KL14", "Insert Option/Command chord needs a Normal twin in the same context"
				}
			} else if mods&0b0111 == 0 && k != "<BS>" {
				return "KL14", "Insert cannot bind printable or leader keys"
			}
		}
	}
	for n := 1; n < len(b.Sequence); n++ {
		if m.groups[Written(b.Sequence[:n])] == "" {
			return "KL8", fmt.Sprintf("no which-key group for %s", Display(b.Sequence[:n]))
		}
	}
	return "", ""
}

func (m *Map) checkBindings() error {
	for _, a := range m.bindings {
		if a.Command != "" {
			if rule, why := m.bindingRules(a); rule != "" {
				return fmt.Errorf("%s %s in %s/%s: %s", rule, a.Command, a.Context, a.Mode, why)
			}
		}
	}
	for i, a := range m.bindings {
		shadow := false
		for j, b := range m.bindings {
			if i == j || !m.meet(a, b) || !m.overlaps(a.Sequence, b.Sequence) {
				continue
			}
			if m.shadowing(a, b) {
				shadow = true
			}
			if j < i || m.shadowing(a, b) || m.shadowing(b, a) || builtinPair(a, b) || sameInherited(a, b) {
				continue
			}
			return fmt.Errorf("KL2 %s", describeOverlap(a, b))
		}
		if a.shadow && !shadow {
			return fmt.Errorf("KL2 %s %s shadows no parent key in %s", a.Command, Display(a.Sequence), a.Context)
		}
	}
	return nil
}

func (m *Map) meet(a, b binding) bool {
	return a.Mode == b.Mode && (m.inherits(a.Context, b.Context) || m.inherits(b.Context, a.Context))
}

func sameInherited(a, b binding) bool {
	return a.Command != "" && a.Command == b.Command && a.Context != b.Context && slices.Equal(a.Sequence, b.Sequence)
}

func builtinPair(a, b binding) bool {
	if a.Context == Hint && b.Context == Hint {
		return (a.Command == "hint.select" && b.Command == "") || (b.Command == "hint.select" && a.Command == "")
	}
	if a.Context == Editor && b.Context == Editor && a.Command == "" && b.Command == "" {
		x, y := Written(a.Sequence), Written(b.Sequence)
		return x != y && (x+x == y || y+y == x) && slices.Contains([]string{"d", "c", "y", "dd", "cc", "yy"}, x)
	}
	return false
}

func describeOverlap(a, b binding) string {
	other := string(b.Command)
	if other == "" {
		other = "a builtin"
	}
	return fmt.Sprintf("%s %s in %s/%s overlaps %s %s in %s/%s", a.Command, Display(a.Sequence), a.Context, a.Mode,
		other, Display(b.Sequence), b.Context, b.Mode)
}
