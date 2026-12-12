package keys_test

import (
	"strings"
	"testing"

	"tau/go/internal/keys"
)

func TestOverrideCannotMoveLocalCommandIntoAnswerPrefix(t *testing.T) {
	m, problems := load(t, `
[keys]
"help.keys" = { "<leader>hk" = "<Space>ax" }
"open.home" = { "<leader>oh" = "<Space>oc" }
"open.conversations" = { "<leader>oc" = "<leader>oh" }
`)
	if len(problems) != 1 || problems[0].Line != 3 || !strings.Contains(problems[0].Reason, "answer") {
		t.Fatalf("non-authority override into answer prefix: %v", problems)
	}
	command(t, press(t, m, keys.Decision, keys.Normal, "<leader>ad"), "auth.answer")
	command(t, press(t, m, keys.List, keys.Normal, "<leader>oc"), "open.home")
	command(t, press(t, m, keys.List, keys.Normal, "<leader>oh"), "open.conversations")
}
