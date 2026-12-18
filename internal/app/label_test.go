package app

import (
	"strings"
	"testing"
	"unicode/utf8"

	"tau/internal/client"
	"tau/internal/conversations"
)

func TestChanges11LabelPriorityAndFirstInputLookup(t *testing.T) {
	ref := convRef("p", 2)
	m := client.Model{
		Conversations: []client.ConvRow{polled("p", 2, 0, "", client.Idle)},
		Open: []client.Conv{{
			Ref: ref, Name: "Stale stream",
			Entries: []client.Entry{{ID: 7, Kind: client.Input}, {ID: 8, Kind: client.Input}},
			Blocks:  []client.Block{{Entry: 7, Kind: client.TextBlock, Text: "first held\r\nrest"}, {Entry: 8, Kind: client.TextBlock, Text: "later held"}},
		}},
	}
	for _, tc := range []struct {
		name, poll string
		facts      conversations.LabelFacts
		want       conversations.Label
	}{
		{"live name beats poll and first input", "Polled", conversations.LabelFacts{StreamLive: true, FirstInputEntry: 7}, conversations.Label{Text: "Stale stream"}},
		{"poll skips history", "Polled", conversations.LabelFacts{}, conversations.Label{Text: "Polled"}},
		{"other sources are below poll", "Polled", conversations.LabelFacts{StartText: "Sending", FirstInputEntry: 7}, conversations.Label{Text: "Polled"}},
		{"sending beats first input", "", conversations.LabelFacts{StartText: "Sending\rmore", FirstInputEntry: 7}, conversations.Label{Text: "Sending"}},
		{"verified first input held", "", conversations.LabelFacts{FirstInputEntry: 7}, conversations.Label{Text: "first held"}},
		{"known first input outside window", "", conversations.LabelFacts{FirstInputKnown: true, FirstInput: "from history\nrest"}, conversations.Label{Text: "from history"}},
		{"unverified first held input is not necessarily first ever", "", conversations.LabelFacts{}, conversations.Label{Text: "Untitled conversation", Muted: true, NeedsFirstInput: true}},
		{"known first input without text", "", conversations.LabelFacts{FirstInputKnown: true}, conversations.Label{Text: "Untitled conversation", Muted: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m.Conversations = []client.ConvRow{polled("p", 2, 0, tc.poll, client.Idle)}
			if got := conversations.LabelOf(&m, ref, tc.facts); got != tc.want {
				t.Fatalf("label = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestChanges13LabelsArePlainAndBoundedByRunes(t *testing.T) {
	m := client.Model{Conversations: []client.ConvRow{
		polled("p", 1, 0, "a `name`\t\u202E\n", client.Idle),
		polled("p", 2, 0, strings.Repeat("😀", 81), client.Idle),
	}}
	if got := conversations.LabelOf(&m, convRef("p", 1), conversations.LabelFacts{}).Text; got != "a nameU+0009U+202EU+000A" {
		t.Fatalf("plain label = %q", got)
	}
	if got := conversations.LabelOf(&m, convRef("p", 2), conversations.LabelFacts{}).Text; !utf8.ValidString(got) || got != strings.Repeat("😀", 79)+"…" {
		t.Fatalf("want first 79 runes and ellipsis, got %q", got)
	}
}
