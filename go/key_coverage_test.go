package tau_test

import (
	"slices"
	"testing"
	"time"

	"github.com/BurntSushi/toml"

	"tau/design"
	"tau/go/internal/keys"
)

// Catalogue coverage is a test-name inventory. This is a separate contract:
// the resolver must not silently omit keys from the source that the app uses.
func TestKeymapDeclarationsReachResolver(t *testing.T) {
	var source struct {
		Builtin map[string][]string
		Command []struct {
			ID   keys.CommandID
			Ctx  []keys.Context
			Keys []struct {
				Ctx  keys.Context
				Mode keys.Mode
				Seq  string
			}
		}
	}
	if _, err := toml.Decode(string(design.Keymap), &source); err != nil {
		t.Fatal(err)
	}
	m, err := keys.Load(design.Keymap)
	if err != nil {
		t.Fatal(err)
	}
	entries := m.Entries()
	if len(entries) != len(source.Command) {
		t.Errorf("resolver has %d of %d declared commands", len(entries), len(source.Command))
	}
	check := func(ctx keys.Context, mode keys.Mode, id keys.CommandID, spelling string) {
		t.Helper()
		seq, err := keys.Parse(spelling)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(m.ActiveBindings(ctx, mode), func(b keys.Binding) bool {
			return b.Context == ctx && b.Command == id && slices.Equal(b.Sequence, seq)
		}) {
			t.Errorf("%s/%s: declared %q %q missing from active bindings", ctx, mode, id, spelling)
		}
	}
	for _, decl := range source.Command {
		i := slices.IndexFunc(entries, func(e keys.Entry) bool { return e.ID == decl.ID })
		if i < 0 || !slices.Equal(entries[i].Contexts, decl.Ctx) {
			t.Errorf("%s: missing command or changed contexts (want %v)", decl.ID, decl.Ctx)
		}
		for _, b := range decl.Keys {
			if b.Ctx == keys.Conversation && b.Mode == keys.Normal && decl.ID == "yank" {
				// R8 retains the declared operator but resolves it as a prefix.
				// Require every continuation to reach that same command. The
				// mounted audit independently checks clipboard bytes and focus.
				prefix, err := keys.Parse(b.Seq)
				if err != nil {
					t.Fatal(err)
				}
				var resolver keys.Resolver
				for _, k := range prefix {
					if got := resolver.Press(m, b.Ctx, b.Mode, k, false, time.Unix(1, 0)); got.Kind != keys.Pending {
						t.Errorf("%s/%s: declared yank operator %q did not begin a prefix: %+v", b.Ctx, b.Mode, b.Seq, got)
						break
					}
				}
				for _, object := range []string{"y", "ip", "ap", "im", "am"} {
					check(b.Ctx, b.Mode, decl.ID, b.Seq+object)
				}
				continue
			}
			check(b.Ctx, b.Mode, decl.ID, b.Seq)
		}
	}
	// The last four sets use delegated grammar, not a second binding table:
	// edit handles text objects, the adapter handles typed jk, Esc cancels a
	// resolver prefix, and hint.select owns the builtin labels and exit.
	for set, sequences := range source.Builtin {
		for _, seq := range sequences {
			switch set {
			case "reader_motions":
				check(keys.Reader, keys.Normal, "", seq)
				check(keys.Reader, keys.Visual, "", seq)
			case "list_motions":
				check(keys.List, keys.Normal, "", seq)
				check(keys.Project, keys.Normal, "", seq)
			case "editor_normal":
				check(keys.Editor, keys.Normal, "", seq)
				check(keys.Editor, keys.Visual, "", seq)
			case "editor_insert":
				if seq != "jk" {
					check(keys.Editor, keys.Insert, "", seq)
				}
			case "visual":
				check(keys.Global, keys.Visual, "", seq)
			case "hint":
				label, err := keys.Parse(seq)
				if err != nil || len(label) != 1 {
					t.Fatalf("[builtin] hint label %q is not one key: %v", seq, err)
				}
				var resolver keys.Resolver
				r := resolver.Press(m, keys.Hint, keys.HintMode, label[0], false, time.Unix(1, 0))
				if r.Kind != keys.Command || r.Run.Command != "hint.select" || !slices.Equal(r.Run.Keys, label) {
					t.Errorf("[builtin] hint %q did not resolve to its label or exit: %+v", seq, r)
				}
			case "editor_textobjects", "pending", "timeout_ok":
				// These are driven by the grammar, mounted adapter and shell tests.
			default:
				t.Errorf("unaccounted builtin set %q", set)
			}
		}
	}
}
