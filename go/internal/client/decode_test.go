package client

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"tau/design"
)

// fixtureAt finds a value without decoding the surrounding fixture as application data.
func fixtureAt(t *testing.T, path ...any) json.RawMessage {
	t.Helper()
	raw := json.RawMessage(design.Fixture)
	for _, part := range path {
		switch p := part.(type) {
		case string:
			var m map[string]json.RawMessage
			if err := json.Unmarshal(raw, &m); err != nil || m[p] == nil {
				t.Fatalf("fixture %v: no key %q (%v)", path, p, err)
			}
			raw = m[p]
		case int:
			var a []json.RawMessage
			if err := json.Unmarshal(raw, &a); err != nil || p >= len(a) {
				t.Fatalf("fixture %v: no index %d (%v)", path, p, err)
			}
			raw = a[p]
		default:
			t.Fatalf("fixture %v: invalid path segment %v", path, part)
		}
	}
	return raw
}

func mustDecode[T any](t *testing.T) func(T, error) T {
	t.Helper()
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func Test23_FinishedTurnDecode(t *testing.T) {
	v := mustDecode[openRead](t)(decodeOpen("hostile", fixtureAt(t, "hostile", "open hostile #2", "first", "ops", 0, 1)))
	if len(v.Conv.Entries) != 5 {
		t.Fatalf("expected all five entries, got %d", len(v.Conv.Entries))
	}
	input, toolCall, result, last := v.Conv.Entries[0], v.Conv.Entries[2], v.Conv.Entries[3], v.Conv.Entries[4]
	if input.At != (Stamp{1794673800000, true}) || input.Finished || toolCall.Finished || result.Finished ||
		last.Kind != Agent || !last.Finished || last.At != (Stamp{1794673812000, true}) || last.Spent != 0 {
		t.Fatalf("wrong turn facts: input=%+v call=%+v result=%+v last=%+v", input, toolCall, result, last)
	}
}

func Test23_ExactMillisecondsAndBlocklessEntries(t *testing.T) {
	for _, tc := range []struct {
		name, fields string
		at           Stamp
		spent        uint64
		finished     bool
	}{
		{"length", `,"stopReason":"length","timestamp":0,"durationMs":124`, Stamp{0, true}, 124, true},
		{"large", `,"stopReason":"stop","timestamp":9223372036854775807,"durationMs":18446744073709551615`, Stamp{math.MaxInt64, true}, math.MaxUint64, true},
		{"negative time", `,"timestamp":-9223372036854775808,"durationMs":9007199254740993`, Stamp{math.MinInt64, true}, 9007199254740993, false},
		{"absent", ``, Stamp{}, 0, false},
		{"null", `,"timestamp":null,"durationMs":null,"stopReason":null`, Stamp{}, 0, false},
		{"out of bounds", `,"timestamp":9223372036854775808,"durationMs":18446744073709551616`, Stamp{}, 0, false},
		{"wrong types", `,"timestamp":"0","durationMs":1.5,"stopReason":42,"content":{}`, Stamp{}, 0, false},
		{"string content", `,"timestamp":5,"durationMs":10,"stopReason":"stop","content":"not an assistant block"`, Stamp{5, true}, 10, true},
		{"negative span", `,"timestamp":0.1,"durationMs":-1`, Stamp{}, 0, false},
		{"error", `,"stopReason":"error"`, Stamp{}, 0, false},
		{"aborted", `,"stopReason":"aborted"`, Stamp{}, 0, false},
		{"unknown", `,"stopReason":"future"`, Stamp{}, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := fmt.Appendf(nil, `{"conversation":{"id":1},"entries":[{"id":9007199254740993,"conversationId":1,"kind":"pi.assistant","model":[{"role":"assistant"%s}]}]}`, tc.fields)
			v := mustDecode[openRead](t)(decodeOpen("test", raw))
			if len(v.Conv.Entries) != 1 || len(v.Conv.Blocks) != 0 {
				t.Fatalf("blockless entry lost: %+v", v.Conv)
			}
			e := v.Conv.Entries[0]
			if e.ID != 9007199254740993 || e.At != tc.at || e.Spent != tc.spent || e.Finished != tc.finished {
				t.Fatalf("unexpected turn facts: %+v", e)
			}
		})
	}
}

func TestFS2_FixtureToolOutcomeDoesNotComeFromText(t *testing.T) {
	v := mustDecode[openRead](t)(decodeOpen("hostile", fixtureAt(t, "hostile", "open hostile #2", "first", "ops", 0, 1)))
	result := v.Conv.Entries[3]
	if result.Kind != Result || result.Call != "toolu_h1" || !result.IsError {
		t.Fatalf("tool outcome lost: %+v", result)
	}
	var tool, output, spoof bool
	for _, b := range v.Conv.Blocks {
		tool = tool || b.Entry == 6 && b.Kind == ToolCallBlock && b.Call == result.Call && b.Argument == "command" && b.ArgumentText == "npm test"
		output = output || b.Entry == 7 && b.Kind == TextBlock && strings.HasPrefix(b.Text, "✓ exit 0")
		spoof = spoof || b.Entry == 6 && b.Kind == TextBlock && strings.Contains(b.Text, "```\n✓ exit 0\n```")
	}
	if !tool || !output || !spoof {
		t.Fatal("tool call, output and agent text must remain independently typed")
	}
}

func TestFS3_FixtureInputKeepsSourceText(t *testing.T) {
	v := mustDecode[openRead](t)(decodeOpen("hostile", fixtureAt(t, "hostile", "open hostile #2", "first", "ops", 0, 1)))
	e, b := v.Conv.Entries[0], v.Conv.Blocks[0]
	if e.Kind != Input || e.ID != b.Entry || !strings.HasPrefix(b.Text, "# Needs you\nyou: ◆ 3") || !strings.Contains(b.Text, "\u202e! ton did yeht\u202c and a zero\u200bwidth") {
		t.Fatalf("input source or kind lost: %+v %+v", e, b)
	}
}

func TestOpenFixtureLiveToolsTailAndQueue(t *testing.T) {
	get := func(name string) Conv {
		return mustDecode[openRead](t)(decodeOpen("notes-cli", fixtureAt(t, "streams", name, "first", "ops", 0, 1))).Conv
	}
	v := get("open notes-cli #4")
	if v.Ref != (ConvRef{"notes-cli", 4}) || v.Live.State != Running || v.Live.First != 9 || v.Live.Task != 2 || v.Agent.Model != "anthropic/claude-sonnet-4-5" || v.Agent.Thinking != "medium" {
		t.Fatalf("wrong conversation facts: %+v %+v %+v", v.Ref, v.Live, v.Agent)
	}
	if len(v.Queue) != 1 || v.Queue[0].ID != 31 || v.Queue[0].Mode != "steer" || !strings.HasPrefix(v.Queue[0].Text, "Also keep") {
		t.Fatalf("wrong queue: %+v", v.Queue)
	}
	if len(v.Tools) != 1 || v.Tools[0].Call != "toolu_06" || v.Tools[0].Status != "running" || !strings.HasPrefix(v.Tools[0].Output, "> notes-cli@0.9.0 test\n") {
		t.Fatalf("wrong live tool: %+v", v.Tools)
	}
	failed := get("open notes-cli #5")
	if failed.Live.State != Failed || failed.Live.Task != 9 || failed.Live.Reason != "model_error" || !strings.Contains(failed.Live.Detail, "529 overloaded_error") {
		t.Fatalf("wrong failed run: %+v", failed.Live)
	}
	tail := mustDecode[openRead](t)(decodeOpen("render-core", fixtureAt(t, "streams", "open render-core #7", "first", "ops", 0, 1))).Conv
	if tail.Live.State != Running || !tail.Live.Writing || tail.Live.Generation != 1 || tail.Live.TailAt != (Stamp{1794674396000, true}) ||
		len(tail.Tail) != 1 || !strings.HasSuffix(tail.Tail[0].Text, "Second, ") || tail.Tail[0].Entry != 0 {
		t.Fatalf("wrong streaming tail: %+v %+v", tail.Live, tail.Tail)
	}
}

func TestOpenSnapshotsLeavePreviouslyPublishedRowsUnchanged(t *testing.T) {
	// Materialize the fixture's text append only; applying ops is not a decoder responsibility.
	raw := fixtureAt(t, "streams", "open render-core #7", "first", "ops", 0, 1)
	decode := mustDecode[openRead](t)
	old := decode(decodeOpen("render-core", raw)).Conv
	text := old.Tail[0].Text
	var appended string
	if err := json.Unmarshal(fixtureAt(t, "streams", "open render-core #7", "later", 0, "ops", 0, 2), &appended); err != nil {
		t.Fatal(err)
	}
	oldJSON, _ := json.Marshal(text)
	newJSON, _ := json.Marshal(text + appended)
	changed := strings.Replace(string(raw), string(oldJSON), string(newJSON), 1)
	next := decode(decodeOpen("render-core", []byte(changed))).Conv
	if old.Tail[0].Text != text || next.Tail[0].Text != text+appended ||
		!slices.Equal(old.Entries, next.Entries) || !slices.Equal(old.Blocks, next.Blocks) || old.Live != next.Live {
		t.Fatal("tail text update changed an old snapshot or unrelated rows")
	}
}

func TestFM8_AbortedLiveRunIsStopped(t *testing.T) {
	v := mustDecode[openRead](t)(decodeOpen("p", []byte(`{"conversation":{"id":1},"entries":[],"docs":{"pi.live":{"run":null,"runFailure":{"reason":"aborted"}}}}`)))
	if v.Conv.Live.State != Stopped {
		t.Fatalf("aborted run: %+v", v.Conv.Live)
	}
}

func TestFC5_FixtureWindowAndHistoryKeepGapInputs(t *testing.T) {
	window := func(example string) openRead {
		return mustDecode[openRead](t)(decodeOpen("render-core", fixtureAt(t, "examples", example, "first", "ops", 0, 1)))
	}
	reopen := window("gap rule")
	if reopen.Before != 165 || reopen.Conv.Ref != (ConvRef{"render-core", 7}) ||
		len(reopen.Conv.Entries) != 50 || reopen.Conv.Entries[0].ID != 166 || reopen.Conv.Entries[49].ID != 215 || reopen.Conv.Entries[49].Kind != Result {
		t.Fatalf("wrong reopen window: before=%d ref=%v entries=%d", reopen.Before, reopen.Conv.Ref, len(reopen.Conv.Entries))
	}
	if first := window("gap rule, first open"); first.Before != 33 || first.Conv.Entries[0].ID != 34 {
		t.Fatalf("wrong initial window: before=%d entries=%+v", first.Before, first.Conv.Entries)
	}
	for i, want := range []struct {
		size       int
		start, end EntryID
	}{{100, 56, 155}, {10, 156, 165}} {
		h := mustDecode[historyRead](t)(decodeHistory("render-core", fixtureAt(t, "examples", "gap rule", "history", i, "result")))
		if len(h.Entries) != want.size || h.Entries[0].ID != want.start || h.Entries[want.size-1].ID != want.end || (i == 0) != (h.Next != "") {
			t.Fatalf("history page %d: entries=%d next=%q", i, len(h.Entries), h.Next)
		}
	}
	label := mustDecode[historyRead](t)(decodeHistory("render-core", fixtureAt(t, "calls", "history first input render-core #5", "result")))
	if label.Entries[0].Kind != Input || label.Blocks[0].Entry != 20 || !strings.HasPrefix(label.Blocks[0].Text, "The owner approved this design") || label.Next == "" {
		t.Fatal("history lost first input, text or cursor")
	}
}

func TestFC5_WindowAndHistoryKeepValidRows(t *testing.T) {
	const items = `[
		{"id":1,"conversationId":1,"kind":"pi.user","model":[{"content":"first input\nsecond line"}]},
		{"id":2,"kind":"pi.user"},
		{"id":2.5,"conversationId":1,"kind":"pi.user"},
		{"id":3,"conversationId":1},
		{"id":4,"conversationId":2,"kind":"event","data":{"text":"record text"}},
		{"id":5,"conversationId":1,"kind":"pi.assistant","model":[{"content":"not a block","stopReason":"stop"}]},
		{"id":6,"conversationId":1,"kind":"pi.assistant","model":[{"content":[{"type":"text","text":"assistant text"}]}]}
	]`
	check := func(t *testing.T, entries []Entry, blocks []Block) {
		t.Helper()
		wantEntries := []Entry{
			{ID: 1, Conv: ConvRef{"p", 1}, Kind: Input},
			{ID: 4, Conv: ConvRef{"p", 2}, Kind: Record},
			{ID: 5, Conv: ConvRef{"p", 1}, Kind: Agent, Finished: true},
			{ID: 6, Conv: ConvRef{"p", 1}, Kind: Agent},
		}
		if len(entries) != len(wantEntries) {
			t.Fatalf("entries = %+v, want IDs 1, 4, 5, 6", entries)
		}
		for i, want := range wantEntries {
			got := entries[i]
			if got.ID != want.ID || got.Conv != want.Conv || got.Kind != want.Kind || got.Finished != want.Finished {
				t.Errorf("entry %d = %+v, want identity, kind and finish from %+v", i, got, want)
			}
		}
		wantBlocks := []Block{
			{Entry: 1, Kind: TextBlock, Text: "first input\nsecond line"},
			{Entry: 4, Kind: TextBlock, Text: "record text"},
			{Entry: 6, Kind: TextBlock, Text: "assistant text"},
		}
		if !slices.Equal(blocks, wantBlocks) {
			t.Errorf("blocks = %+v, want %+v", blocks, wantBlocks)
		}
	}
	t.Run("window", func(t *testing.T) {
		w := mustDecode[openRead](t)(decodeOpen("p", []byte(`{"conversation":{"id":1},"before":9,"entries":`+items+`}`)))
		check(t, w.Conv.Entries, w.Conv.Blocks)
		if w.Conv.Ref != (ConvRef{"p", 1}) || w.Before != 9 {
			t.Errorf("window ref=%v before=%d, want p/1 before 9", w.Conv.Ref, w.Before)
		}
	})
	t.Run("history including label text", func(t *testing.T) {
		h := mustDecode[historyRead](t)(decodeHistory("p", []byte(`{"items":`+items+`,"next":"cursor"}`)))
		check(t, h.Entries, h.Blocks)
		if h.Next != "cursor" {
			t.Errorf("history cursor = %q, want cursor", h.Next)
		}
	})
}

func TestAssistantStringTailKeepsWritingWithoutBlocks(t *testing.T) {
	w := mustDecode[openRead](t)(decodeOpen("p", []byte(`{"conversation":{"id":1},"entries":[],"docs":{"pi.live":{"generation":{"message":{"content":"not a block"}}}}}`)))
	if !w.Conv.Live.Writing || len(w.Conv.Tail) != 0 {
		t.Fatalf("writing = %t, tail = %+v; want writing without blocks", w.Conv.Live.Writing, w.Conv.Tail)
	}
}

func TestFC14_FixturePagesKeepOwnerCursorAndServerOrder(t *testing.T) {
	get := func(i int) page[ConvRow] {
		return mustDecode[page[ConvRow]](t)(decodeConversations("render-core", fixtureAt(t, "calls", "conversations render-core (two pages)", "pages", i, "result")))
	}
	a, b := get(0), get(1)
	var cursor string
	if err := json.Unmarshal(fixtureAt(t, "calls", "conversations render-core (two pages)", "pages", 1, "request", "cursor"), &cursor); err != nil {
		t.Fatal(err)
	}
	if len(a.Items) != 3 || a.Items[0].Ref.ID != 2 || a.Next != cursor || len(b.Items) != 4 || b.Next != "" || b.Items[0].State != Failed || b.Items[2].State != Running {
		t.Fatalf("wrong pages: %+v %+v", a, b)
	}
	w := ConvRow{Ref: ConvRef{"render-core", 8}, Owner: Owner{Conv: 3, Task: 24, Present: true}, State: Idle}
	if b.Items[3] != w {
		t.Fatalf("owned conversation: got %+v, want %+v", b.Items[3], w)
	}
}

func TestConversationNamesStayOnProjectScopedRefs(t *testing.T) {
	for _, p := range []ProjectID{"a", "b"} {
		polled := mustDecode[page[ConvRow]](t)(decodeConversations(p, []byte(`{"items":[{"conversation":3,"name":"polled","state":"idle"},{"conversation":4,"name":null,"owner":{"conversationId":3},"state":"future"}]}`)))
		open := mustDecode[openRead](t)(decodeOpen(p, []byte(`{"conversation":{"id":3},"name":"new name","entries":[]}`)))
		if polled.Items[0].Ref != (ConvRef{p, 3}) || polled.Items[0].Name != "polled" || open.Conv.Ref != polled.Items[0].Ref || open.Conv.Name != "new name" ||
			polled.Items[1].Name != "" || polled.Items[1].Owner.Present || polled.Items[1].State != UnknownRunState {
			t.Fatalf("wrong named or optional facts: %+v %+v", polled, open)
		}
	}
}

func TestFM13_FixtureInboxSnapshot(t *testing.T) {
	rows := mustDecode[[]Decision](t)(decodeInbox(fixtureAt(t, "streams", "inbox", "first", "ops", 0, 1)))
	var refs []DecisionRef
	for _, row := range rows {
		if row.Status != "open" || row.Conv.ID == 0 || row.Conv.Project != row.Ref.Project || !row.RequestedAt.Present {
			t.Fatalf("wrong inbox facts: %+v", row)
		}
		refs = append(refs, row.Ref)
	}
	want := []DecisionRef{{"render-core", "w1:3:design#2"}, {"forecasts", "w2:2:pi-durable-2#1"}, {"forecasts", "w2:2:rune-release#2"}}
	if !slices.Equal(refs, want) || rows[0].Subject != "w1:3:design" || rows[0].Title != "Review the design" {
		t.Fatalf("wrong inbox order/details: %+v", rows)
	}
}

func TestFM13_InboxKeepsValidSiblings(t *testing.T) {
	rows := mustDecode[[]Decision](t)(decodeInbox([]byte(`{
		"p": {
			"later": {"id":"later#1","title":"Review","requestedAt":4,"conversation":5},
			"no-conversation": {"id":"bad#1","title":"No conversation","requestedAt":1},
			"early": {"id":"early#1","title":"","requestedAt":0,"conversation":3},
			"bad-title": {"id":"bad#2","title":null,"requestedAt":1,"conversation":3},
			"bad-time": {"id":"bad#3","title":"Bad time","requestedAt":1.5,"conversation":3},
			"no-time": {"id":"bad#4","title":"No time","conversation":3},
			"no-id": {"title":"No id","requestedAt":1,"conversation":3},
			"zero-conversation": {"id":"bad#5","title":"Zero conversation","requestedAt":1,"conversation":0}
		},
		"q": {"other": {"id":"other#1","title":"Other","requestedAt":2,"conversation":3}}
	}`)))
	want := []Decision{
		{Ref: DecisionRef{"p", "early#1"}, Conv: ConvRef{"p", 3}, Subject: "early", Status: "open", RequestedAt: Stamp{0, true}},
		{Ref: DecisionRef{"q", "other#1"}, Conv: ConvRef{"q", 3}, Subject: "other", Status: "open", Title: "Other", RequestedAt: Stamp{2, true}},
		{Ref: DecisionRef{"p", "later#1"}, Conv: ConvRef{"p", 5}, Subject: "later", Status: "open", Title: "Review", RequestedAt: Stamp{4, true}},
	}
	if !slices.Equal(rows, want) {
		t.Fatalf("inbox = %+v, want %+v", rows, want)
	}
}

func TestFA4_FixtureRefusalCarriesRecordedDecision(t *testing.T) {
	r := mustDecode[refusalRead](t)(decodeRefusal("render-core", fixtureAt(t, "refusals", "conflict (answer w1:3:design#2 after the phone answered approve)", "reply", "refused")))
	d := r.Decision.Row
	if r.Refusal.Code != "conflict" || d.Ref != (DecisionRef{"render-core", "w1:3:design#2"}) || d.Status != "answered" || d.By != "phone" || d.Choice != "approve" || d.AnsweredAt != (Stamp{1794674520000, true}) {
		t.Fatalf("conflict lost answer: %+v", r)
	}
}

func TestFA3_FixtureRefusalIdentifiesSupersedingDecision(t *testing.T) {
	r := mustDecode[refusalRead](t)(decodeRefusal("render-core", fixtureAt(t, "refusals", "not_open (answer w1:3:design#2 after v3 superseded it)", "reply", "refused")))
	if r.Refusal.Code != "not_open" || r.Open.Row.Ref.ID != "w1:3:design#3" || r.Open.Row.Basis != 50 || r.Open.Row.Status != "open" {
		t.Fatalf("refusal lost superseding decision: %+v", r)
	}
}

func TestFA5_FixtureAnswerFactsForReconciliation(t *testing.T) {
	d := mustDecode[decisionRead](t)(decodeDecision("forecasts", fixtureAt(t, "calls", "answer forecasts/w2:2:pi-durable-2#1 (resent after no reply)", "result")))
	if d.Row.Ref.ID != "w2:2:pi-durable-2#1" || d.Row.Status != "answered" || d.Row.By != "laptop" || d.Row.Choice != "no" || d.Row.Basis != 14 || d.Row.Continuation != 16 || len(d.Notes) != 0 || d.Row.HasText {
		t.Fatalf("lost answer facts: %+v", d)
	}
}

func TestFA7_FixtureDecisionNotesAndChoices(t *testing.T) {
	d := mustDecode[decisionRead](t)(decodeDecision("render-core", fixtureAt(t, "calls", "decision", "render-core/w1:3:design#1", "result")))
	if !d.Row.HasText || d.Row.Basis != 9 || len(d.Choices) != 3 || d.Choices[1].ID != "revise" || len(d.Notes) != 2 {
		t.Fatalf("wrong decision facts: %+v", d)
	}
	a, b := d.Notes[0], d.Notes[1]
	if a.Scope != PassageNote || a.Decision != d.Row.Ref || a.Text != "Use NDJSON, not one array: a reader should be able to stream it." ||
		d.Row.Text[a.Start:a.End] != "writes every event of one project to a file as one JSON array, oldest first." || b.Scope != WholeNote {
		t.Fatalf("wrong note mapping: %+v", d.Notes)
	}
}

func TestFA7_NotesNeverExposeUTF16OrWidenAnInvalidRange(t *testing.T) {
	d := mustDecode[decisionRead](t)(decodeDecision("p", []byte(`{"decision":{"id":"d#1","conversation":1,"annotations":[{"text":"good","range":{"start":3,"end":7}},{"text":"half surrogate","range":{"start":2,"end":3}},{"text":"out of range","range":{"start":3,"end":20}},{"text":"partial","range":{"end":3}}]},"text":"a😀noteé"}`)))
	if len(d.Notes) != 4 || d.Notes[0].Scope != PassageNote || d.Notes[0].Start != 5 || d.Notes[0].End != 9 {
		t.Fatalf("valid range did not become UTF-8 byte range: %+v", d.Notes)
	}
	for _, n := range d.Notes[1:] {
		if n.Scope != UnmappedNote {
			t.Fatalf("invalid range treated as valid or whole: %+v", n)
		}
	}
}

func TestFA9_FixtureFaultAndContinuation(t *testing.T) {
	p := mustDecode[page[Fault]](t)(decodeFaults("render-core", fixtureAt(t, "calls", "faults render-core", "result")))
	d := mustDecode[decisionRead](t)(decodeDecision("render-core", fixtureAt(t, "calls", "decision", "render-core/w1:6:design#1", "result")))
	if len(p.Items) != 1 || p.Items[0].Task != d.Row.Continuation || p.Items[0].Decision != d.Row.Ref || p.Items[0].Conv != d.Row.Conv ||
		p.Items[0].EndedAt != (Stamp{1794665400400, true}) || p.Items[0].Kind != "w1.design_answer" ||
		d.Row.Then.Status != "terminal" || d.Row.Then.Outcome != "faulted" || d.Row.Then.Error != p.Items[0].Error || !strings.Contains(p.Items[0].Error, "index.lock") {
		t.Fatalf("fault/continuation facts: %+v %+v", p, d.Row)
	}
}

func TestFA10_UnknownThenStatusAndOutcomeSurvive(t *testing.T) {
	d := mustDecode[decisionRead](t)(decodeDecision("p", []byte(`{"decision":{"id":"d#1","conversation":1},"then":{"status":"future_state","outcome":{"status":"future_outcome"}}}`)))
	if d.Row.Then.Status != "future_state" || d.Row.Then.Outcome != "future_outcome" {
		t.Fatalf("unknown status hidden: %+v", d.Row.Then)
	}
}

func TestTimelineFixtureKeepsLogAndRelatedConversation(t *testing.T) {
	v := mustDecode[openRead](t)(decodeOpen("render-core", fixtureAt(t, "streams", "timeline render-core", "first", "ops", 0, 1)))
	e := v.Conv.Entries[0]
	if v.Conv.Ref != (ConvRef{"render-core", 1}) || e.Conv != v.Conv.Ref || e.Related != (ConvRef{"render-core", 3}) || e.ID != 10 ||
		e.Kind != Record || e.RecordKind != "w1.event" || e.At != (Stamp{1794649920000, true}) || e.ByTask != 4 ||
		v.Conv.Blocks[0].Text != "The design is ready for review." || !strings.Contains(e.Data, `"stage": "design_review"`) {
		t.Fatalf("timeline entry: %+v", e)
	}
}

func TestFixtureProjectAndCatalogues(t *testing.T) {
	ps := mustDecode[[]Project](t)(decodeProjects(fixtureAt(t, "calls", "projects", "result")))
	if len(ps) != 3 || ps[2].ID != "render-core" || ps[2].Workdir != "/home/vrod/src/render" ||
		!slices.Equal(ps[2].Extensions, []ProjectExtension{{ID: "websearch"}, {ID: "w1"}}) {
		t.Fatalf("project catalogue: %+v", ps)
	}
	xs := mustDecode[[]Extension](t)(decodeExtensions(fixtureAt(t, "calls", "extensions", "result")))
	ms := mustDecode[[]ModelInfo](t)(decodeModels(fixtureAt(t, "calls", "models", "result")))
	if len(xs) != 3 || xs[0].ID != "w1" || !xs[0].Workflow || xs[2].Workflow ||
		len(ms) != 5 || ms[0] != (ModelInfo{ID: "anthropic/claude-opus-4-5", Name: "Claude Opus 4.5"}) {
		t.Fatalf("catalogues: %+v %+v", xs, ms)
	}
}

func TestFK11_FixtureOptionErrorsDefaultsAndRedactedSecret(t *testing.T) {
	get := func(project ProjectID, fixture string) optionRead {
		return mustDecode[optionRead](t)(decodeOptions(project, fixtureAt(t, "calls", fixture, "result")))
	}
	o := get("render-core", "options render-core (reviewer model gone)")
	if o.Project != "render-core" || len(o.Errors) != 1 || o.Errors[0].Extension != "w1" ||
		o.Errors[0].Path != "/reviewer" || o.Errors[0].Keyword != "format" {
		t.Fatalf("lost options error: %+v", o.Errors)
	}
	var names []string
	var secret, defaulted, reviewer bool
	for _, f := range o.Options {
		names = append(names, f.Key.Name)
		switch f.Key.Name {
		case "apiKey":
			secret = f.Format == "secret" && f.Value == (Scalar{Kind: BoolScalar, Bool: true})
		case "base":
			defaulted = f.Required && f.Default.Text == "main" && f.Value.Kind == MissingScalar
		case "reviewer":
			reviewer = f.Value.Text == "openai/gpt-4.1" && f.Format == "model"
		}
	}
	if !slices.Equal(names, []string{"provider", "apiKey", "designer", "implementer", "reviewer", "base"}) ||
		!secret || !defaulted || !reviewer || len(o.Choices) != 2 || o.Choices[0].Value.Text != "exa" {
		t.Fatalf("lost option values or schema: %+v", o)
	}
	scratch := get("scratch", "options scratch")
	if len(scratch.Errors) != 3 || scratch.Errors[0].Path != "/designer" || scratch.Errors[2].Path != "/reviewer" || scratch.Errors[0].Keyword != "required" {
		t.Fatalf("lost missing options: %+v", scratch.Errors)
	}
}

func TestFT3_FixtureMetricsRefusalIsNotEmptyData(t *testing.T) {
	r := mustDecode[refusalRead](t)(decodeRefusal("scratch", fixtureAt(t, "calls", "metrics scratch", "refused")))
	if r.Refusal.Code != "telemetry_unavailable" || r.Refusal.Message != "Telemetry is unavailable in scratch." {
		t.Fatalf("refusal: %+v", r.Refusal)
	}
}

func TestFT4_FixtureNullMetricRetainsCountAndAttributeSet(t *testing.T) {
	q := Query{Project: "render-core", Metric: "pi.durable.phase.duration"}
	s := mustDecode[Series](t)(decodeMetrics(q, fixtureAt(t, "calls", "metrics render-core pi.durable.phase.duration", "result")))
	if s.Query != q || len(s.Samples) != 103 || s.Kind != "histogram" || s.Unit != "ms" || s.Samples[0].Sum != (SampleValue{V: "1702074"}) {
		t.Fatalf("wrong metric facts: query=%+v rows=%d kind=%q unit=%q", s.Query, len(s.Samples), s.Kind, s.Unit)
	}
	var found bool
	for _, m := range s.Samples {
		if m.At == (Stamp{1794648000000, true}) && m.Sum.Missing {
			found = true
			if m.Count != 5 || !m.Min.Missing || !m.Max.Missing || m.Attrs != s.Samples[0].Attrs {
				t.Fatalf("unknown sample lost count/attributes: %+v", m)
			}
			var outcome bool
			for _, a := range s.Attributes {
				outcome = outcome || a.Set == m.Attrs && a.Name == "outcome" && a.Value.Text == "done"
			}
			if !outcome {
				t.Fatal("attribute set lost outcome")
			}
		}
	}
	if !found {
		t.Fatal("fixture's null metric not present")
	}
}

func TestMetricsPreserveExactNumbersAndScalarIdentity(t *testing.T) {
	q := Query{Project: "p", Metric: "m", Range: Hours24, OffsetMinutes: -300}
	row := `{"intervalMs":0,"name":"m","kind":"upDownCounter","count":9007199254740993,"sum":-9007199254740993.01,"min":null,"max":0,"attributes":%s}`
	a := fmt.Sprintf(row, `{"code":9007199254740993,"kept":true}`)
	b := fmt.Sprintf(row, `{"kept":true,"code":9007199254740993}`)
	c := fmt.Sprintf(row, `{"kept":true,"code":"9007199254740993"}`)
	s := mustDecode[Series](t)(decodeMetrics(q, fmt.Appendf(nil, `{"items":[%s,%s,%s]}`, a, b, c)))
	if s.Query != q || len(s.Samples) != 3 || len(s.Attributes) != 4 {
		t.Fatalf("mixed metric rows: %+v", s)
	}
	x, y, z := s.Samples[0], s.Samples[1], s.Samples[2]
	if x.At != (Stamp{0, true}) || x.Count != 9007199254740993 || x.Sum.V != "-9007199254740993.01" || !x.Min.Missing || x.Max != (SampleValue{V: "0"}) || x.Attrs != y.Attrs || x.Attrs == z.Attrs {
		t.Fatalf("lost metric precision or attribute identity: %+v", s.Samples)
	}
}

func TestFixtureTelemetryCatalogue(t *testing.T) {
	d := mustDecode[telemetryRead](t)(decodeTelemetry(fixtureAt(t, "calls", "telemetry", "result")))
	var wait, task bool
	for _, m := range d.Metrics {
		wait = wait || m.Source == "tau" && m.Name == "tau.decision.wait" && m.Kind == "histogram" && m.Unit == "ms" && m.Description != ""
	}
	for _, a := range d.Attributes {
		task = task || a.Source == "tau" && a.Metric == "tau.decision.wait" && a.Name == "task" && a.Type == "string" && a.Required
	}
	var cacheRead bool
	for _, v := range d.Values {
		cacheRead = cacheRead || v.Source == "pi-ai" && v.Metric == "pi.ai.tokens" && v.Name == "kind" && v.Value.Text == "cache_read"
	}
	if !wait || !task || !cacheRead || d.Metrics[0].Source != "pi-durable" {
		t.Fatalf("wrong telemetry catalogue: %+v", d)
	}
}

func TestDecodeRejectsMissingIdentityOrMalformedEnvelope(t *testing.T) {
	for _, raw := range []string{
		`{"conversation":{"id":1},"entries":[]} {}`, `null`, `{"entries":[]}`,
		`{"conversation":{"id":"1"},"entries":[]}`, `{"conversation":{"id":1}}`, `{"conversation":{"id":1},"entries":{}}`,
	} {
		if _, err := decodeOpen("p", []byte(raw)); err == nil {
			t.Errorf("accepted invalid open document: %s", raw)
		}
	}
	for _, raw := range []string{`null`, `{}`, `{"items":{}}`} {
		if _, err := decodeHistory("p", []byte(raw)); err == nil {
			t.Errorf("accepted invalid history page: %s", raw)
		}
	}
	for _, raw := range []string{`null`, `[]`} {
		if _, err := decodeInbox([]byte(raw)); err == nil {
			t.Errorf("accepted invalid inbox document: %s", raw)
		}
	}
	if _, err := decodeMetrics(Query{Project: "p", Metric: "m"}, []byte(`{"refused":{"code":"telemetry_unavailable"}}`)); err == nil {
		t.Error("refused envelope became a successful empty result")
	}
}

func TestPaginatedConversationsAndFaultsRejectWholePage(t *testing.T) {
	c, err := decodeConversations("p", []byte(`{"items":[{"conversation":1,"state":"idle"},{"state":"idle"}],"next":"cursor"}`))
	if err == nil || len(c.Items) != 0 {
		t.Errorf("malformed conversations page: got %+v, err=%v", c, err)
	}
	f, err := decodeFaults("p", []byte(`{"items":[{"task":1,"conversation":1,"kind":"test"},{"conversation":1,"kind":"test"}],"next":"cursor"}`))
	if err == nil || len(f.Items) != 0 {
		t.Errorf("malformed faults page: got %+v, err=%v", f, err)
	}
}
