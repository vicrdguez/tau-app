package keys_test

import (
	"go/parser"
	"go/token"
	"os"
	"strconv"
	"strings"
	"testing"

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
	m, err := keys.Load([]byte(strings.Replace(designText, find, replace, 1)))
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

func TestKeymapEntriesDoNotShareBindingsWithResolver(t *testing.T) {
	m := load(t)
	for _, e := range m.Entries() {
		if e.ID == "open.home" {
			e.Bindings[0].Sequence[0] = "z"
			e.Bindings[0].Design[0] = "z"
			got := press(t, m, keys.List, keys.Normal, "<leader>oh")
			command(t, got, "open.home")
			if keys.Written(got.Run.Keys) != "<leader>oh" {
				t.Fatal(got.Run)
			}
			return
		}
	}
	t.Fatal("missing Home entry")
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
