package keys_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"tau/design"
	"tau/internal/keys"
)

func load(t *testing.T) *keys.Map {
	t.Helper()
	m, err := keys.Load(design.Keymap)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func seq(t *testing.T, s string) []keys.Key {
	t.Helper()
	k, err := keys.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

var epoch = time.Unix(100, 0)

func press(t *testing.T, m *keys.Map, ctx keys.Context, mode keys.Mode, s string) keys.Result {
	t.Helper()
	var r keys.Resolver
	var out keys.Result
	for _, k := range seq(t, s) {
		out = r.Press(m, ctx, mode, k, false, epoch)
	}
	return out
}

func command(t *testing.T, got keys.Result, want keys.CommandID) {
	t.Helper()
	if got.Kind != keys.Command || got.Run.Command != want {
		t.Fatalf("got %+v, want command %s", got, want)
	}
}

func TestOpenAssistantOnlyInNormal(t *testing.T) {
	m := load(t)
	for _, ctx := range []keys.Context{keys.List, keys.Sidebar, keys.Composer} {
		command(t, press(t, m, ctx, keys.Normal, "<leader>oa"), "open.assistant")
	}
	if got := press(t, m, keys.Composer, keys.Insert, "<leader>oa"); got.Kind == keys.Command {
		t.Fatalf("Assistant intercepted typing in Insert: %+v", got)
	}
}

func TestDefaultKeymap(t *testing.T) {
	m := load(t)
	command(t, press(t, m, keys.List, keys.Normal, "<leader>oh"), "open.home")
	for _, test := range []struct {
		ctx  keys.Context
		mode keys.Mode
		seq  string
	}{
		{keys.List, keys.Normal, "gg"}, {keys.Reader, keys.Visual, "<Esc>"},
		{keys.Editor, keys.Normal, "0"}, {keys.Editor, keys.Visual, "w"},
		{keys.Composer, keys.Normal, "x"}, {keys.Composer, keys.Insert, "<C-w>"},
	} {
		if got := press(t, m, test.ctx, test.mode, test.seq); got.Kind != keys.Builtin || !slices.Equal(got.Keys, seq(t, test.seq)) {
			t.Errorf("%v: got %+v, want keys handed to builtin handler", test, got)
		}
	}
	for _, entry := range m.Entries() {
		for _, b := range entry.Bindings {
			// Sample the wildcard with a real hint key; other Entries should resolve as written.
			typed := keys.Written(b.Sequence)
			if typed == "<label>" {
				typed = "a"
			}
			// The design binding is the operator, not a complete yank.
			if b.Context == keys.Conversation && b.Mode == keys.Normal && entry.ID == "yank" {
				typed += "y"
			}
			if got := press(t, m, b.Context, b.Mode, typed); (got.Kind != keys.Command && got.Kind != keys.Blocked) || got.Run.Command != entry.ID {
				t.Errorf("%s %s %s: %+v, want %s", b.Context, b.Mode, typed, got, entry.ID)
			}
		}
	}
}

func TestKeyNotation(t *testing.T) {
	for _, test := range []struct{ in, written, display, spoken string }{
		{"<Space>cn", "<leader>cn", "␣cn", "Space c n"},
		{"<D-Enter>", "<D-CR>", "⌘⏎", "Command-Return"},
		{"<M-p><S-Tab>", "<M-p><S-Tab>", "⌥P S-Tab", "Option-P Shift-Tab"},
		{"<lt>é", "<lt>é", "<é", "Less than é"},
	} {
		k := seq(t, test.in)
		if keys.Written(k) != test.written || keys.Display(k) != test.display || keys.Spoken(k) != test.spoken {
			t.Errorf("%q: %q / %q / %q", test.in, keys.Written(k), keys.Display(k), keys.Spoken(k))
		}
	}
	for _, bad := range []string{"", "<Unknown>", "<Q-x>", "<C-", "<C-C-x>", "\n"} {
		if _, err := keys.Parse(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestFK1CountsAndStarted(t *testing.T) {
	m := load(t)
	var r keys.Resolver
	step := func(k keys.Key) keys.Result { return r.Press(m, keys.List, keys.Normal, k, false, epoch) }
	for i, k := range seq(t, "20]") {
		if got := step(k); got.Kind != keys.Pending || got.Started != (i == 0) {
			t.Fatalf("key %d = %+v", i, got)
		}
	}
	if got := r.Shown(); got != "20]" {
		t.Fatal(got)
	}
	got := step("b")
	command(t, got, "item.next")
	if got.Started || got.Run.Count != 20 || keys.Written(got.Run.Keys) != "]b" {
		t.Fatal(got)
	}
	if got := step("l"); !got.Started || got.Run.Command != "list.open" || got.Run.Count != 0 {
		t.Fatal(got)
	}
	if got := press(t, m, keys.List, keys.Normal, "4<leader>oh"); got.Run.Command != "open.home" || got.Run.Count != 0 {
		t.Fatal(got)
	}
	if got := press(t, m, keys.Editor, keys.Normal, "0"); got.Kind != keys.Builtin || !got.Started || got.Count != 0 {
		t.Fatal(got)
	}
	if got := press(t, m, keys.Reader, keys.Normal, "999999999999999999999j"); got.Kind != keys.Builtin || got.Count != ^uint32(0) {
		t.Fatal(got)
	}
	if got := press(t, m, keys.Readback, keys.ReadbackMode, "2"); got.Run.Command != "readback.pick" || !got.Started || got.Run.Count != 0 {
		t.Fatal(got)
	}
	if got := press(t, m, keys.Start, keys.Insert, "2"); got.Kind != keys.Unbound || got.Started {
		t.Fatal(got)
	}
	// Changing the focus/mode cannot finish a prefix started on another surface.
	step(" ")
	step("a")
	if got := r.Press(m, keys.Decision, keys.Normal, "d", false, epoch); got.Kind != keys.Pending || !got.Started || r.Shown() != "d" {
		t.Fatal(got, r.Shown())
	}
}

func TestUnboundAndCancelledPrefix(t *testing.T) {
	m := load(t)
	var r keys.Resolver
	step := func(k keys.Key) keys.Result { return r.Press(m, keys.List, keys.Normal, k, false, epoch) }
	for _, k := range seq(t, "2g") {
		if got := step(k); got.Kind != keys.Pending {
			t.Fatal(got)
		}
	}
	if got := step("x"); got.Kind != keys.Unbound || got.Started || got.Count != 2 || keys.Written(got.Keys) != "gx" {
		t.Fatalf("unbound suffix must not act on its own: %+v", got)
	}
	for _, s := range []string{"4<Esc>", "<leader>o<Esc>"} {
		if got := press(t, m, keys.List, keys.Normal, s); got.Kind != keys.Cancelled {
			t.Fatal(got)
		}
	}
	command(t, step("<Esc>"), "float.close")
	if got := press(t, m, keys.Composer, keys.Insert, "<leader>"); got.Kind != keys.Unbound {
		t.Fatal(got)
	}
}

func TestFK7SendAndRepeat(t *testing.T) {
	m := load(t)
	for _, s := range []struct {
		ctx keys.Context
		id  keys.CommandID
	}{{keys.Composer, "composer.send"}, {keys.Start, "start.send"}} {
		command(t, press(t, m, s.ctx, keys.Insert, "<CR>"), "editor.newline")
		if got := press(t, m, s.ctx, keys.Normal, "<CR>"); got.Kind != keys.Unbound {
			t.Fatal(got)
		}
		for _, mode := range []keys.Mode{keys.Normal, keys.Insert} {
			command(t, press(t, m, s.ctx, mode, "<D-CR>"), s.id)
			var r keys.Resolver
			if got := r.Press(m, s.ctx, mode, "<D-CR>", true, epoch); got.Kind != keys.Ignored || got.Started {
				t.Fatal(got)
			}
		}
	}
	var r keys.Resolver
	if got := r.Press(m, keys.List, keys.Normal, "j", true, epoch); got.Kind != keys.Builtin || !got.Started {
		t.Fatal(got)
	}
}

func TestFK8RunControlOnlyInConversation(t *testing.T) {
	m := load(t)
	for s, id := range map[string]keys.CommandID{"<leader>cx": "conv.stop", "<leader>cc": "conv.continue"} {
		command(t, press(t, m, keys.Conversation, keys.Normal, s), id)
		for _, ctx := range []keys.Context{keys.List, keys.Sidebar, keys.Decision} {
			if got := press(t, m, ctx, keys.Normal, s); got.Kind != keys.Blocked || got.Run.Command != id {
				t.Errorf("%s resolved in %s: %+v", id, ctx, got)
			}
		}
	}
}

func TestFA8AnswerAuthority(t *testing.T) {
	m := load(t)
	for s, id := range map[string]keys.CommandID{"<leader>ad": "auth.answer", "<leader>ar": "auth.again"} {
		if got := press(t, m, keys.Decision, keys.Normal, "2"+s); got.Kind != keys.Command || got.Run.Command != id || got.Run.Count != 0 {
			t.Fatal(got)
		}
		for _, ctx := range []keys.Context{keys.List, keys.Sidebar, keys.Editor, keys.Outbox} {
			if got := press(t, m, ctx, keys.Normal, s); got.Kind == keys.Command {
				t.Fatalf("answer runnable in %s: %+v", ctx, got)
			}
		}
		var r keys.Resolver
		ks := seq(t, s)
		for _, k := range ks[:2] {
			r.Press(m, keys.Decision, keys.Normal, k, false, epoch)
		}
		if got := r.Press(m, keys.Decision, keys.Normal, ks[2], true, epoch); got.Kind != keys.Ignored {
			t.Fatal(got)
		}
	}
	for ctx, id := range map[keys.Context]keys.CommandID{keys.Readback: "readback.confirm", keys.Confirm: "confirm.keys"} {
		var r keys.Resolver
		if got := r.Press(m, ctx, keys.ReadbackMode, "y", true, epoch); got.Kind != keys.Ignored || got.Started {
			t.Fatal(got)
		}
		if got := r.Press(m, ctx, keys.ReadbackMode, "y", false, epoch); !got.Started || got.Run.Command != id || got.Kind != keys.Command {
			t.Fatal(got)
		}
		if got := press(t, m, ctx, keys.ReadbackMode, "<CR>"); got.Kind != keys.Unbound {
			t.Fatal(got)
		}
	}
	if got := press(t, m, keys.Reply, keys.ReadbackMode, "y"); got.Kind != keys.Unbound {
		t.Fatal(got)
	}
}

func TestInheritedShadowing(t *testing.T) {
	m := load(t)
	command(t, press(t, m, keys.List, keys.Normal, "x"), "row.hide")
	command(t, press(t, m, keys.Sidebar, keys.Normal, "x"), "view.close")
	command(t, press(t, m, keys.Metrics, keys.Normal, "x"), "metrics.unpin")
	command(t, press(t, m, keys.Sidebar, keys.Normal, "[g"), "group.next")
	command(t, press(t, m, keys.Chart, keys.Normal, "j"), "chart.strip")
	if got := press(t, m, keys.Conversation, keys.Normal, "j"); got.Kind != keys.Builtin {
		t.Fatal(got)
	}
}

func TestFK13FloatsAreRoots(t *testing.T) {
	m := load(t)
	for _, tc := range []struct {
		ctx  keys.Context
		mode keys.Mode
		id   keys.CommandID
	}{
		{keys.Picker, keys.CommandMode, "picker.keys"}, {keys.Bind, keys.CommandMode, "bind.keys"},
		{keys.Bind, keys.Insert, "bind.keys"}, {keys.Settings, keys.CommandMode, "settings.keys"},
		{keys.Readback, keys.ReadbackMode, "readback.cancel"}, {keys.Reply, keys.ReadbackMode, "reply.keys"},
		{keys.Confirm, keys.ReadbackMode, "confirm.keys"}, {keys.Outbox, keys.OutboxMode, "outbox.keys"},
		{keys.Peek, keys.PeekMode, "peek.keys"}, {keys.Server, keys.ServerMode, "server.keys"},
	} {
		command(t, press(t, m, tc.ctx, tc.mode, "<Esc>"), tc.id)
		// Also probe Normal/Visual (the global modes), so the badge alone can't mask leakage.
		for _, entry := range m.Entries() {
			for _, b := range entry.Bindings {
				if b.Context != keys.Global {
					continue
				}
				if got := press(t, m, tc.ctx, b.Mode, keys.Written(b.Sequence)); got.Run.Command == entry.ID && got.Kind == keys.Command {
					t.Errorf("%s leaked into %s (%s)", entry.ID, tc.ctx, b.Mode)
				}
			}
		}
	}
}

func TestWhichKeyTimeoutAndScope(t *testing.T) {
	m := load(t)
	var r keys.Resolver
	step := func(k keys.Key, ms int) {
		r.Press(m, keys.List, keys.Normal, k, false, epoch.Add(time.Duration(ms)*time.Millisecond))
	}
	at := func(ms int) *keys.WhichKey { return r.WhichKey(epoch.Add(time.Duration(ms) * time.Millisecond)) }
	step(" ", 0)
	step("o", 200)
	if at(499) != nil || r.Shown() != "␣o" {
		t.Fatal("which-key did not restart its wait")
	}
	if wk := at(500); wk == nil || wk.Label != "open" || len(wk.Entries) == 0 {
		t.Fatal(wk)
	}
	step("h", 501)
	if at(900) != nil {
		t.Fatal("completed prefix still displays tips")
	}
	step("2", 1000)
	if at(1400) != nil {
		t.Fatal("a count alone is not a prefix")
	}
	step(" ", 1500)
	if at(1799) != nil {
		t.Fatal("the count started the delay")
	}
	wk := at(1800)
	var groups, leaves strings.Builder
	if wk == nil || wk.Label != "leader" {
		t.Fatal(wk)
	}
	for _, e := range wk.Entries {
		if e.Group {
			groups.WriteString(string(e.Key))
		} else {
			leaves.WriteString(string(e.Key))
		}
	}
	if groups.String() != "acopmrth" || leaves.String() != "n.;y" {
		t.Fatal(groups.String(), leaves.String())
	}
	step("a", 1810)
	wk = at(1810)
	if wk == nil || wk.Label != "◇ answer" || len(wk.Entries) != 2 || wk.Entries[0].Applies || wk.Entries[1].Applies {
		t.Fatal(wk)
	}
	step("<Esc>", 1811)
	if at(2200) != nil {
		t.Fatal("cancelled prefix still displays tips")
	}
}

func TestHintLabelsGrowWithoutPrefixCollisions(t *testing.T) {
	m := load(t)
	for _, tc := range []struct {
		n, width    int
		first, last string
	}{{9, 1, "a", "l"}, {10, 2, "aa", "sa"}, {81, 2, "aa", "ll"}, {82, 3, "aaa", "saa"}, {730, 4, "aaaa", "saaa"}, {6562, 5, "aaaaa", "saaaa"}} {
		labels := m.HintLabels(tc.n)
		if len(labels) != tc.n || labels[0] != tc.first || labels[tc.n-1] != tc.last {
			t.Fatalf("wrong label range for %d", tc.n)
		}
		seen := make(map[string]bool)
		for _, s := range labels {
			if len(s) != tc.width || seen[s] || strings.Trim(s, "asdfghjkl") != "" {
				t.Fatalf("%q not a distinct, equal-width label for %d", s, tc.n)
			}
			seen[s] = true
		}
	}
	if len(m.HintLabels(0)) != 0 {
		t.Fatal("labels with no targets")
	}
	for _, k := range []string{"a", "j", "l", "<Esc>", "<BS>"} {
		got := press(t, m, keys.Hint, keys.HintMode, k)
		command(t, got, "hint.select")
		if keys.Written(got.Run.Keys) != k {
			t.Fatal(got)
		}
	}
	if got := press(t, m, keys.Hint, keys.HintMode, "z"); got.Kind != keys.Unbound {
		t.Fatal(got)
	}
}

func TestInsertJKTypedOnlyAndTimeout(t *testing.T) {
	var j keys.InsertEscape
	feed := func(source keys.TextSource, value string, ms int) keys.InsertResult {
		return j.Feed(source, value, epoch.Add(time.Duration(ms)*time.Millisecond))
	}
	if got := feed(keys.Typed, "j", 0); got.Pass || got.Leave || got.Before != "" {
		t.Fatal(got)
	}
	if d, ok := j.Deadline(); !ok || d != epoch.Add(300*time.Millisecond) {
		t.Fatal(d, ok)
	}
	if got := j.Tick(epoch.Add(299 * time.Millisecond)); got != "" {
		t.Fatal(got)
	}
	if got := feed(keys.Typed, "k", 299); got.Pass || !got.Leave || got.Before != "" {
		t.Fatal(got)
	}
	if _, ok := j.Deadline(); ok {
		t.Fatal("deadline after escape")
	}
	for _, source := range []keys.TextSource{keys.Paste, keys.Replacement, keys.IME, keys.Other, keys.RepeatedText} {
		if got := feed(source, "jk", 1000); !got.Pass || got.Leave || got.Before != "" {
			t.Fatal(source, got)
		}
		if got := feed(source, "j", 1010); !got.Pass || got.Leave {
			t.Fatal(source, got)
		}
		if got := feed(keys.Typed, "k", 1020); !got.Pass || got.Leave || got.Before != "" {
			t.Fatal(source, got)
		}
		feed(keys.Typed, "j", 1030)
		if got := feed(source, "k", 1040); !got.Pass || got.Leave || got.Before != "j" {
			t.Fatal(source, got)
		}
	}
	feed(keys.Typed, "j", 2000)
	if got := feed(keys.Typed, "k", 2300); !got.Pass || got.Leave || got.Before != "j" {
		t.Fatal(got)
	}
	feed(keys.Typed, "j", 3000)
	if got := j.Tick(epoch.Add(3300 * time.Millisecond)); got != "j" {
		t.Fatal(got)
	}
	if got := feed(keys.Typed, "k", 3301); !got.Pass || got.Leave || got.Before != "" {
		t.Fatal(got)
	}
	feed(keys.Typed, "j", 3400)
	if got := feed(keys.Typed, "j", 3410); got.Pass || got.Leave || got.Before != "j" {
		t.Fatal(got)
	}
	if j.Flush() != "j" || j.Flush() != "" {
		t.Fatal("held text lost or flushed twice")
	}
}
