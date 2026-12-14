package keys_test

import (
	"testing"
	"time"

	"tau/internal/keys"
)

func TestBlockReaderScopes(t *testing.T) {
	m := load(t)
	for _, ctx := range []keys.Context{keys.Conversation, keys.Decision} {
		for _, mode := range []keys.Mode{keys.Normal, keys.Visual} {
			for _, s := range []string{"h", "l", "w", "b", "e", "0", "$", "*", "#", "(", ")", "zl", "zh", "<Left>", "<Right>"} {
				if r := press(t, m, ctx, mode, s); r.Kind != keys.Unbound {
					t.Errorf("%s/%s %s resolved to %+v", ctx, mode, s, r)
				}
			}
			for _, s := range []string{"j", "k", "gg", "G", "{", "}", "H", "M", "L", "<C-d>", "<C-u>", "<C-f>", "<C-b>", "<C-e>", "<C-y>", "zz", "zt", "zb", "n", "N", "/", "?", "v", "V"} {
				if r := press(t, m, ctx, mode, s); r.Kind != keys.Builtin {
					t.Errorf("%s/%s %s lost block builtin: %+v", ctx, mode, s, r)
				}
			}
			if ctx == keys.Conversation {
				for _, s := range []string{"<Up>", "<Down>"} {
					if r := press(t, m, ctx, mode, s); r.Kind != keys.Builtin {
						t.Errorf("%s/%s %s lost block builtin: %+v", ctx, mode, s, r)
					}
				}
			}
		}
	}
	for _, ctx := range []keys.Context{keys.Composer, keys.Start, keys.Field, keys.Note} {
		for _, s := range []string{"h", "l", "w", "b", "e", "0", "$"} {
			if r := press(t, m, ctx, keys.Normal, s); r.Kind != keys.Builtin {
				t.Errorf("%s %s lost its text builtin: %+v", ctx, s, r)
			}
		}
	}
	command(t, press(t, m, keys.Conversation, keys.Normal, "za"), "fold.toggle")
	command(t, press(t, m, keys.Conversation, keys.Normal, "gx"), "link.external")
	command(t, press(t, m, keys.Conversation, keys.Normal, "gs"), "hint.pane")
}

func TestAssistantHistoryKeys(t *testing.T) {
	m := load(t)
	command(t, press(t, m, keys.Conversation, keys.Normal, "Q"), "assistant.history")
	for _, scope := range []struct {
		ctx  keys.Context
		mode keys.Mode
	}{{keys.Conversation, keys.Visual}, {keys.Composer, keys.Normal}, {keys.Composer, keys.Insert}, {keys.Decision, keys.Normal}} {
		if got := press(t, m, scope.ctx, scope.mode, "Q"); got.Kind != keys.Unbound {
			t.Errorf("Q intercepted in %s/%s: %+v", scope.ctx, scope.mode, got)
		}
	}
	history := keys.Context("assistant_history")
	command(t, press(t, m, history, keys.Normal, "j"), "assistant.history_move")
	if got := press(t, m, history, keys.Normal, "<Down>"); got.Kind != keys.Builtin {
		t.Errorf("native Down Arrow is not a History motion: %+v", got)
	}
	command(t, press(t, m, history, keys.Normal, "<CR>"), "assistant.history_jump")
	command(t, press(t, m, history, keys.Normal, "<Esc>"), "float.close")
	for _, seq := range []string{"i", "G", "<leader>cx", "<D-CR>"} {
		if got := press(t, m, history, keys.Normal, seq); got.Kind == keys.Command || got.Kind == keys.Builtin {
			t.Errorf("reader/composer key %s leaked into History: %+v", seq, got)
		}
	}
}

func TestConversationKeyYankPrefixes(t *testing.T) {
	m := load(t)
	for _, seq := range []string{"yy", "yip", "yap", "yim", "yam"} {
		command(t, press(t, m, keys.Conversation, keys.Normal, seq), "yank")
	}
	for _, seq := range []string{"i", "a", "o"} {
		command(t, press(t, m, keys.Conversation, keys.Normal, seq), "composer.focus")
	}
	command(t, press(t, m, keys.Conversation, keys.Visual, "y"), "yank")
	var r keys.Resolver
	start := time.Unix(0, 0)
	for _, k := range []keys.Key{"y", "i"} {
		if got := r.Press(m, keys.Conversation, keys.Normal, k, false, start); got.Kind != keys.Pending {
			t.Fatalf("%s in yank prefix = %+v", k, got)
		}
	}
	wk := r.WhichKey(start.Add(time.Second))
	if wk == nil || len(wk.Entries) != 2 {
		t.Fatalf("yi help = %+v, want exactly the two supported objects", wk)
	}
	for _, e := range wk.Entries {
		if !e.Applies || e.Command != "yank" || e.Desc == "yank text" {
			t.Errorf("unhelpful yank object: %+v", e)
		}
	}
	if got := r.Press(m, keys.Conversation, keys.Normal, "g", false, start); got.Kind != keys.Unbound || r.Shown() != "" {
		t.Errorf("invalid object started a new command: %+v", got)
	}
}
