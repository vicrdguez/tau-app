package app

import (
	"math"
	"slices"
	"testing"

	"tau/go/internal/client"
)

func stamp(ms int64) client.Stamp { return client.Stamp{Millis: ms, Present: true} }

func entry(id client.EntryID, kind client.EntryKind) client.Entry {
	return client.Entry{ID: id, Kind: kind, At: stamp(int64(id) * 1000), Finished: kind == client.Agent}
}

func textBlock(id client.EntryID, index int, text string) client.Block {
	return client.Block{Entry: id, Index: index, Kind: client.TextBlock, Text: text}
}

func callBlock(id client.EntryID, index int, call client.CallID, name string) client.Block {
	return client.Block{Entry: id, Index: index, Kind: client.ToolCallBlock, Call: call, Name: name}
}

func result(id client.EntryID, call client.CallID, failed bool) client.Entry {
	return client.Entry{ID: id, Kind: client.Result, Call: call, IsError: failed}
}

func stop(kind ReaderStopKind, id client.EntryID) ReaderStop {
	return ReaderStop{Kind: kind, Entry: id}
}

func toolStop(kind ReaderStopKind, call client.CallID) ReaderStop {
	return ReaderStop{Kind: kind, Call: call}
}

func TestTranscriptFailureNeedsRunFailureDetails(t *testing.T) {
	s := shown{State: client.Failed}
	if rows := transcript(s, nil); slices.ContainsFunc(rows, func(r item) bool { return r.Key.Kind == readerFailure }) {
		t.Fatalf("poll-only failed state invented a transcript failure: %+v", rows)
	}
	s.Task, s.Reason, s.Detail = 91, "model_error", "provider said no"
	rows := transcript(s, nil)
	if len(rows) != 1 || rows[0].Key.Kind != readerFailure || rows[0].Label != "model_error" || rows[0].Source != "provider said no" || rows[0].Task != 91 {
		t.Fatalf("held runFailure details not painted: %+v", rows)
	}
}

func TestTranscriptTurnTimes(t *testing.T) {
	i1, i2, i3 := entry(1, client.Input), entry(2, client.Input), entry(3, client.Input)
	a1, a2, a3, a4, a5, a7, a10 := entry(1, client.Agent), entry(2, client.Agent), entry(3, client.Agent),
		entry(4, client.Agent), entry(5, client.Agent), entry(7, client.Agent), entry(10, client.Agent)
	chrome, record := entry(3, client.Chrome), entry(3, client.Record)
	missingInput, missingAgent := i2, a3
	missingInput.At, missingAgent.At = client.Stamp{}, client.Stamp{}
	firstCall, last := a4, entry(6, client.Agent)
	firstCall.Finished, last.Spent = false, 124
	unfinished, noParts := a3, a2
	unfinished.Finished, noParts.Finished = false, false
	zero, future := i1, i1
	zero.At, future.At = stamp(0), stamp(5000)
	over, bigUnsigned, validUnsigned := a2, a2, a2
	over.At, over.Spent = stamp(9223372036854775000), 1000
	bigUnsigned.At, bigUnsigned.Spent = stamp(0), math.MaxUint64
	validUnsigned.At, validUnsigned.Spent = stamp(math.MinInt64), 1<<63
	minStart, maxEnd := i1, a2
	minStart.At, maxEnd.At = stamp(math.MinInt64), stamp(math.MaxInt64)
	type summary struct {
		head client.EntryID
		row  ReaderStop
		ms   int64
	}
	s := func(head client.EntryID, row ReaderStop, ms int64) summary { return summary{head, row, ms} }
	gap := client.Gap{After: 2, Before: 9, Pending: true}
	b1, b2, b6 := textBlock(1, 0, "one"), textBlock(2, 0, "two"), textBlock(6, 0, "last")
	callC := callBlock(4, 0, "c", "bash")
	cases := []struct {
		name string
		held shown
		want []summary
	}{
		{"10 nearest input through chrome and tool result", shown{
			Entries: []client.Entry{i1, i2, chrome, firstCall, result(5, "c", false), last},
			Blocks:  []client.Block{b1, b2, callC, b6},
		}, []summary{s(4, stop(ReaderText, 6), 4124)}},
		{"11 last unfinished agent overrides an earlier finish", shown{Entries: []client.Entry{i1, a2, unfinished}}, nil},
		{"12 length without duration or input", shown{Entries: []client.Entry{a1, a3}}, []summary{s(1, stop(ReaderHead, 1), 2000)}},
		{"13 before older page", shown{Entries: []client.Entry{a5, a7}}, []summary{s(5, stop(ReaderHead, 5), 2000)}},
		{"13 older page brings a preceding input", shown{Entries: []client.Entry{i2, a5, a7}}, []summary{s(5, stop(ReaderHead, 5), 5000)}},
		{"14 missing nearest input does not borrow older", shown{Entries: []client.Entry{i1, missingInput, a4}}, nil},
		{"15 missing last agent time", shown{Entries: []client.Entry{i1, a2, missingAgent}}, nil},
		{"15 lone agent has no time", shown{Entries: []client.Entry{missingAgent}}, nil},
		{"16 steer during run", shown{Entries: []client.Entry{i1, a2, i3, a4}, State: client.Running}, []summary{s(2, stop(ReaderHead, 2), 1000)}},
		{"16 idle after steer", shown{Entries: []client.Entry{i1, a2, i3, a4}, State: client.Idle}, []summary{s(2, stop(ReaderHead, 2), 1000), s(4, stop(ReaderHead, 4), 1000)}},
		{"17 waiting for reply", shown{Entries: []client.Entry{i1, a2, i3}, State: client.Running}, []summary{s(2, stop(ReaderHead, 2), 1000)}},
		{"18 live walkback passes chrome", shown{Entries: []client.Entry{i1, a2, chrome}, State: client.Running}, nil},
		{"19 chrome splits turns not timing", shown{Entries: []client.Entry{i1, noParts, chrome, a4}}, []summary{s(4, stop(ReaderHead, 4), 3000)}},
		{"19 record splits turns not timing", shown{Entries: []client.Entry{i1, noParts, record, a4}}, []summary{s(4, stop(ReaderHead, 4), 3000)}},
		{"20 through gap", shown{Entries: []client.Entry{i1, a2, a10}, Gap: gap}, []summary{s(2, stop(ReaderHead, 2), 1000), s(10, stop(ReaderHead, 10), 9000)}},
		{"20 filled gap", shown{Entries: []client.Entry{i1, a2, entry(8, client.Input), a10}}, []summary{s(2, stop(ReaderHead, 2), 1000), s(10, stop(ReaderHead, 10), 2000)}},
		{"21 end before start", shown{Entries: []client.Entry{future, a2}}, []summary{s(2, stop(ReaderHead, 2), 0)}},
		{"21 time zero is present", shown{Entries: []client.Entry{zero, a2}}, []summary{s(2, stop(ReaderHead, 2), 2000)}},
		{"22 last agent has no blocks", shown{Entries: []client.Entry{i1, noParts, a3}, Blocks: []client.Block{b2}}, []summary{s(2, stop(ReaderText, 2), 2000)}},
		{"23 folded tools then text", shown{Entries: []client.Entry{i1, firstCall, result(5, "c", false), last, result(7, "d", false)},
			Blocks: []client.Block{callC, callBlock(4, 1, "d", "read"), b6}}, []summary{s(4, stop(ReaderText, 6), 5124)}},
		{"23 empty turn", shown{Entries: []client.Entry{i1, a2}}, []summary{s(2, stop(ReaderHead, 2), 1000)}},
		{"24 writing never owns a finished summary", shown{Entries: []client.Entry{i1, a2, i3}, State: client.Running, Writing: true}, []summary{s(2, stop(ReaderHead, 2), 1000)}},
		{"25 end overflow", shown{Entries: []client.Entry{i1, over}}, nil},
		{"25 unsigned end overflow", shown{Entries: []client.Entry{i1, bigUnsigned}}, nil},
		{"25 large unsigned can fit a negative timestamp", shown{Entries: []client.Entry{validUnsigned}}, []summary{s(2, stop(ReaderHead, 2), math.MaxInt64)}},
		{"26 span saturates", shown{Entries: []client.Entry{minStart, maxEnd}}, []summary{s(2, stop(ReaderHead, 2), math.MaxInt64)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rows := transcript(tc.held, nil)
			var got []summary
			for _, r := range rows {
				if r.Took.OK {
					got = append(got, s(r.Head, r.Key, r.Took.Ms))
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("summaries = %+v, want %+v", got, tc.want)
			}
			if tc.held.Writing && rows[len(rows)-1].Key.Kind != readerWriting {
				t.Fatal("missing writing row")
			}
			if tc.name[:2] == "10" {
				wantStops := []ReaderStop{stop(ReaderHead, 1), stop(ReaderText, 1), stop(ReaderHead, 2), stop(ReaderText, 2), stop(ReaderChrome, 3), stop(ReaderHead, 4), toolStop(ReaderTool, "c"), stop(ReaderText, 6)}
				if got := stops(rows); !slices.Equal(got, wantStops) {
					t.Fatalf("stops = %+v, want %+v", got, wantStops)
				}
			}
		})
	}
}

func TestTranscriptPinsAcrossFoldsAndGap(t *testing.T) {
	a := entry(2, client.Agent)
	a.Finished = false
	thinking := ReaderStop{Kind: ReaderThinking, Entry: 2, Block: 3}
	group := toolStop(ReaderToolGroup, "a")
	third := toolStop(ReaderTool, "c")
	lastText := ReaderStop{Kind: ReaderText, Entry: 2, Block: 4, Part: 2}
	held := shown{
		Entries: []client.Entry{entry(1, client.Input), a, result(3, "a", false), result(4, "b", false), result(5, "c", true), entry(10, client.Record)},
		Blocks: []client.Block{
			callBlock(2, 0, "a", "read"), callBlock(2, 1, "b", "bash"), callBlock(2, 2, "c", "write"),
			{Entry: 2, Index: 3, Kind: client.ThinkingBlock, Text: "Thinking"},
			textBlock(2, 4, "A paragraph.\n\n- first\n- second\n"),
		},
		Gap: client.Gap{After: 5, Before: 9, Pending: true},
	}
	closed := []ReaderStop{stop(ReaderHead, 1), stop(ReaderHead, 2), group, third, thinking,
		{Kind: ReaderText, Entry: 2, Block: 4}, {Kind: ReaderText, Entry: 2, Block: 4, Part: 1}, lastText, stop(ReaderHead, 10)}
	open := slices.Insert(slices.Clone(closed), 3, toolStop(ReaderTool, "a"), toolStop(ReaderTool, "b"))
	for _, tc := range []struct {
		f    folds
		want []ReaderStop
	}{{nil, closed}, {folds{group: true, thinking: true}, open}} {
		rows := transcript(held, tc.f)
		if got := stops(rows); !slices.Equal(got, tc.want) {
			t.Fatalf("stops = %+v, want %+v", got, tc.want)
		}
		if gap := rows[len(rows)-2]; gap.Key.Kind != readerGap || gap.Gap != held.Gap {
			t.Fatalf("gap not pinned before record: %+v", gap)
		}
	}
}
