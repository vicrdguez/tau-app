package keys_test

import (
	"go/parser"
	"go/token"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BurntSushi/toml"
	"tau/design"
	"tau/go/internal/keys"
)

func TestKeymapLintRejectsRealMutants(t *testing.T) {
	var mutants struct {
		Mutant []struct{ Name, Rule, Find, Replace string }
	}
	if _, err := toml.DecodeFile("../../../design/tools/keymap-mutants.toml", &mutants); err != nil {
		t.Fatal(err)
	}
	if len(mutants.Mutant) < 10 {
		t.Fatal("missing the design's lint mutants")
	}
	for _, m := range mutants.Mutant {
		t.Run(m.Rule+"/"+m.Name, func(t *testing.T) { rejectMutant(t, m.Find, m.Replace, m.Rule) })
	}
}

func rejectMutant(t *testing.T, find, replace, rule string) {
	t.Helper()
	designText := string(design.Keymap)
	if !strings.Contains(designText, find) {
		t.Fatalf("mutation has no occurrence of %q", find)
	}
	m, _, err := keys.Load([]byte(strings.Replace(designText, find, replace, 1)), nil)
	if err == nil || m != nil || !strings.Contains(err.Error(), rule) {
		t.Fatalf("mutated %q: map present = %v; want %s diagnostic, got %v", find, m != nil, rule, err)
	}
}

func TestFK2NoHostTriggerAndDeadBindings(t *testing.T) {
	tests := []struct{ name, find, replace, rule string }{
		{"host trigger", `id = "open.home"`, "id = \"open.home\"\non = \"inbox\"", "KL0"},
		{"context cycle", `list = "global"`, `list = "sidebar"`, "KL0"},
		{"dead count key", `seq = "<leader>oh" }`, `seq = "2h" }`, "KL2"},
		{"builtin clang", `seq = "<leader>oh" }`, `seq = "gg" }`, "KL2"},
		{"unlabelled branch", `seq = "<leader>oh" }`, `seq = "<leader>zh" }`, "KL8"},
		{"escape in Visual", `{ mode = "v", ctx = "global", seq = ":" }`, `{ mode = "v", ctx = "global", seq = "<Esc>" }`, "KL2"},
		{"FK13 outbox falls through", `outbox = ""`, `outbox = "global"`, "FK13"},
		{"FA8 decision inherited by list", `list = "global"`, `list = "decision"`, "KL4"},
		{"FA8 countable answer", "countable = false\nnote = \"Opens the readback", "countable = true\nnote = \"Opens the readback", "KL4"},
		{"FA8 confirm is not y", `{ mode = "rb", ctx = "readback", seq = "y" }`, `{ mode = "rb", ctx = "readback", seq = "<CR>" }`, "FA8"},
		{"FK8 stop can act from list", "ctx = [\"conversation\"]\nwire = [\"stop\"]", "ctx = [\"list\"]\nwire = [\"stop\"]", "FK8"},
		{"FK7 editor write is Enter", `seq = "<D-CR>", tui_alt = "<CR>"`, `seq = "<CR>", tui_alt = "<CR>"`, "FK7"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			find, replace := tc.find, tc.replace
			if tc.rule == "FK7" {
				find = `{ mode = "n", ctx = "composer", ` + find + " }"
				replace = `{ mode = "n", ctx = "composer", ` + replace + " }"
			}
			rejectMutant(t, find, replace, tc.rule)
		})
	}
}

func TestOverridesSwapEntriesAndWhichKeyAtomically(t *testing.T) {
	m, problems := load(t, `
[keys]
"open.home" = { "<leader>oh" = "<Space>oc" }
"open.conversations" = { "<leader>oc" = "<leader>oh" }
"item.next" = { "[b" = "[o" }
"start.project" = { "<M-p>" = "<M-m>" }
`)
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	command(t, press(t, m, keys.List, keys.Normal, "<leader>oc"), "open.home")
	command(t, press(t, m, keys.List, keys.Normal, "<leader>oh"), "open.conversations")
	for _, mode := range []keys.Mode{keys.Normal, keys.Insert} {
		command(t, press(t, m, keys.Start, mode, "<M-m>"), "start.project")
		if got := press(t, m, keys.Start, mode, "<M-p>"); got.Kind != keys.Unbound {
			t.Fatal(got)
		}
	}
	got := press(t, m, keys.List, keys.Normal, "[o")
	command(t, got, "item.next")
	if keys.Written(got.Keys) != "[o" || keys.Written(got.Run.Keys) != "[b" {
		t.Fatal(got)
	}
	var sawEntry bool
	for _, e := range m.Entries() {
		if e.ID == "open.home" && e.Ex == "home" && e.Desc == "home" && len(e.Bindings) == 1 {
			b := e.Bindings[0]
			sawEntry = keys.Written(b.Sequence) == "<leader>oc" && keys.Written(b.Design) == "<leader>oh" && b.Fixed == ""
			// Returned rows must not mutate a shared map.
			b.Sequence[0] = "z"
		}
	}
	if !sawEntry {
		t.Fatal("palette/settings did not get the effective home key")
	}
	var r keys.Resolver
	for _, k := range seq(t, "<leader>o") {
		r.Press(m, keys.List, keys.Normal, k, false, epoch)
	}
	wk := r.WhichKey(epoch.Add(300 * time.Millisecond))
	if wk == nil || !slices.ContainsFunc(wk.Entries, func(e keys.WhichEntry) bool {
		return e.Key == "c" && e.Command == "open.home" && e.Desc == "home" && e.Applies
	}) {
		t.Fatal(wk)
	}
}

func TestOverridesRejectOnlyConflictingLinesIncludingCascades(t *testing.T) {
	m, problems := load(t, `[keys]
"open.home" = { "<leader>oh" = "<leader>oc" }
"open.conversations" = { "<leader>oc" = "<leader>oz" }
"open.timeline" = { "<leader>ot" = "<leader>oz" }
"wrong.command" = { "x" = "X" }
"item.next" = { "[b" = 7, "]b" = "]o" }
"start.workflow" = 3
"open.faults" = { "<leader>ff" = "<leader>ox" }
`)
	var lines []int
	for _, e := range problems {
		lines = append(lines, e.Line)
		if e.Error() == "" {
			t.Fatal(e)
		}
	}
	if !slices.Equal(lines, []int{2, 3, 4, 5, 6, 7, 8}) {
		t.Fatalf("got lines %v: %v", lines, problems)
	}
	command(t, press(t, m, keys.List, keys.Normal, "<leader>oh"), "open.home")
	command(t, press(t, m, keys.List, keys.Normal, "<leader>oc"), "open.conversations")
	command(t, press(t, m, keys.List, keys.Normal, "<leader>ot"), "open.timeline")
	command(t, press(t, m, keys.List, keys.Normal, "]o"), "item.next")
	command(t, press(t, m, keys.List, keys.Normal, "[b"), "item.next")
}

func TestOverridesProtectedAndUnreachable(t *testing.T) {
	for _, tc := range []struct{ id, from, to, reason string }{
		{"auth.answer", "<leader>ad", "<leader>ax", "authority"},
		{"readback.pick", "1", "a", "authority"},
		{"confirm.keys", "y", "a", "authority"},
		{"reply.keys", "q", "a", "authority"},
		{"start.send", "<D-CR>", "<C-g>", "send"},
		{"composer.send", "<D-CR>", "<CR>", "send"},
		{"float.close", "<Esc>", "Q", "exit"},
		{"float.close", "q", "Q", "exit"},
		{"picker.keys", "<C-c>", "<C-g>", "exit"},
		{"open.home", "<leader>oh", "<C-[>", "exit"},
		{"open.home", "<leader>oh", "<Esc>", "exit"},
		{"hint.select", "<label>", "a", "hint"},
		{"settings.keys", "<C-x>", "<C-g>", "settings"},
		{"view.close", "x", "X", "parent"},
		{"chart.limits", "K", "<C-g>", "parent"},
		{"start.project", "<M-p>", "p", "Insert"},
		{"open.home", "<leader>oh", "2h", "count"},
		{"open.home", "<leader>oh", "<leader>o", "overlap"},
		{"open.home", "<leader>oh", "<leader>zh", "group"},
		{"open.home", "<leader>oh", "gg", "overlap"},
		{"project.bind", "<leader>pb", "dd", "reserved"},
		{"open.home", "<leader>oh", "<Q-x>", "key"},
	} {
		t.Run(tc.id+"/"+tc.to, func(t *testing.T) {
			_, problems := load(t, "theme = 'ember'\n[keys.\""+tc.id+"\"]\n'"+tc.from+"' = '"+tc.to+"'\n")
			if len(problems) != 1 || problems[0].Line != 3 || !strings.Contains(problems[0].Error(), tc.reason) {
				t.Fatalf("want line 3 refusal (%s), got %v", tc.reason, problems)
			}
		})
	}
	m, problems := load(t, `[keys."open.home"]
"<Space>oh" = "H"
"<leader>oh" = "Q"
`)
	if len(problems) != 2 || problems[0].Line != 2 || problems[1].Line != 3 {
		t.Fatal(problems)
	}
	command(t, press(t, m, keys.List, keys.Normal, "<leader>oh"), "open.home")
}

func TestOverridesMalformedTOMLLeavesDefault(t *testing.T) {
	m, problems := load(t, "[keys]\n\"open.home\" = {\n")
	if len(problems) != 1 || problems[0].Line < 2 {
		t.Fatal(problems)
	}
	command(t, press(t, m, keys.List, keys.Normal, "<leader>oh"), "open.home")
}

func TestKeysPackageHasNoAppOrUI(t *testing.T) {
	// The package uses the embedded design only through caller-supplied bytes.
	sources, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range sources {
		if !strings.HasSuffix(f.Name(), ".go") || strings.HasSuffix(f.Name(), "_test.go") {
			continue
		}
		ast, err := parser.ParseFile(token.NewFileSet(), f.Name(), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range ast.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			root, _, _ := strings.Cut(path, "/")
			if path != "github.com/BurntSushi/toml" && (strings.Contains(root, ".") || root == "tau" || root == "os" || root == "net") {
				t.Errorf("%s crosses the pure keys boundary: %s", f.Name(), path)
			}
		}
	}
}
