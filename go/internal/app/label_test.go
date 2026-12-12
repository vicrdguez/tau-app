package app

import (
	"strings"
	"testing"
	"unicode/utf8"

	"tau/go/internal/client"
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
		facts      labelFacts
		want       label
	}{
		{"poll skips history", "Polled", labelFacts{}, label{Text: "Polled"}},
		{"other sources are below poll", "Polled", labelFacts{StartText: "Sending", FirstInputEntry: 7}, label{Text: "Polled"}},
		{"sending beats first input", "", labelFacts{StartText: "Sending\rmore", FirstInputEntry: 7}, label{Text: "Sending"}},
		{"verified first input held", "", labelFacts{FirstInputEntry: 7}, label{Text: "first held"}},
		{"known first input outside window", "", labelFacts{FirstInputKnown: true, FirstInput: "from history\nrest"}, label{Text: "from history"}},
		{"unverified first held input is not necessarily first ever", "", labelFacts{}, label{Text: "empty conversation", Muted: true, NeedsFirstInput: true}},
		{"known first input without text", "", labelFacts{FirstInputKnown: true}, label{Text: "empty conversation", Muted: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m.Conversations = []client.ConvRow{polled("p", 2, 0, tc.poll, client.Idle)}
			if got := labelOf(&m, ref, tc.facts); got != tc.want {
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
	if got := labelOf(&m, convRef("p", 1), labelFacts{}).Text; got != "a nameU+0009U+202EU+000A" {
		t.Fatalf("plain label = %q", got)
	}
	if got := labelOf(&m, convRef("p", 2), labelFacts{}).Text; !utf8.ValidString(got) || got != strings.Repeat("😀", 79)+"…" {
		t.Fatalf("want first 79 runes and ellipsis, got %q", got)
	}
}
