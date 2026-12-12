package client_test

import (
	"encoding/base64"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"tau/go/internal/client"
)

const (
	runningOpen     = `{"ops":[["r",{"conversation":{"id":7},"entries":[],"docs":{"pi.live":{"run":{"taskId":29}}}}]]}`
	stoppedOpen     = `{"ops":[["r",{"conversation":{"id":7},"entries":[],"docs":{"pi.live":{"runFailure":{"taskId":29,"reason":"aborted"}}}}]]}`
	failedStream    = `{"end":{"reason":"failed"}}`
	lostAnswer      = `{"unknown":{"code":"storage_failed","message":"no reply"}}`
	optionsSnapshot = `{"result":{"items":[{"extension":"ext","schema":{"properties":{"k":{"type":"string"},"secret":{"type":"string","format":"secret"},"reset":{"type":"string","default":"fallback"},"n":{"type":"number"}}},"value":{"k":"old","secret":true,"reset":"set","n":1}},{"extension":"other","schema":{"properties":{"k":{"type":"string"}}},"value":{"k":"other extension"}}]}}`
)

func (l *writeLoop) showRunning() writeHTTP {
	l.Helper()
	l.c.Show(client.Stage, writeConv)
	x := l.take("open")
	x.reply <- runningOpen
	l.posted()()
	return x
}

func (l *writeLoop) review(reply string, notes []client.Note, refs [][]client.SnapshotRef) client.Review {
	l.Helper()
	l.c.Watch(writeDecision)
	l.take("decision").reply <- reply
	l.posted()()
	r, ok := l.m.ReviewWithAttachments(writeDecision, "yes", notes, refs)
	if !ok || !l.m.CanAnswer(r) {
		l.Fatal("missing current review")
	}
	return r
}

func TestWriteRuntimeAnswerRequiresFreshInboxWithOtherLiveStream(t *testing.T) {
	l := liveWrites(t, false, "answer", "decision")
	inbox := l.inbox(openInbox)
	l.showRunning()
	r := l.review(openDecision, nil, nil)
	inbox.reply <- failedStream
	l.posted()()
	if l.m.InboxLive() || !l.m.WriteReady() || len(l.m.Inbox) != 1 {
		t.Fatal("expected held inbox alongside a live open conversation")
	}
	assertBlocked := func() {
		t.Helper()
		ready, id := l.m.CanAnswer(r), l.c.Answer(r)
		if ready || id != "" || len(l.m.Outbox) != 0 {
			t.Error("a held inbox authorized an answer")
		}
		l.noWire()
	}
	assertBlocked()
	l.advance(time.Second)
	fresh := l.take("inbox")
	assertBlocked()
	fresh.reply <- openInbox
	l.posted()()
	if !l.m.InboxLive() || !l.m.CanAnswer(r) || l.c.Answer(r) == "" {
		t.Fatal("fresh inbox did not restore exact readback authority")
	}
	l.take("answer")
}

func TestWriteRuntimeNewConversationCommandsRequireLiveTarget(t *testing.T) {
	l := liveWrites(t, false, "input", "continue", "stop", "setModel")
	l.inbox(emptyInbox)
	stage := l.showRunning()
	stage.reply <- failedStream
	l.posted()()
	if !l.m.WriteReady() || !l.m.InboxLive() || len(l.m.Open) != 1 || l.m.Open[0].StreamLive || l.m.Open[0].Live.Task != 29 {
		t.Fatal("expected stale run alongside a live inbox")
	}
	stop := client.Stop{Conv: writeConv, Task: 29}
	cont := client.Continue{Conv: writeConv}
	set := client.SetModel{Conv: writeConv, Model: "chosen"}
	for _, w := range []client.Write{stop, cont, set} {
		if id, err := l.c.Send(w); id != "" || err == nil {
			t.Errorf("stale %T dispatched: %q %v", w, id, err)
		}
	}
	l.noWire()
	l.advance(time.Second)
	fresh := l.take("open")
	fresh.reply <- runningOpen
	l.posted()()
	if id, err := l.c.Send(client.Stop{Conv: writeConv, Task: 28}); id != "" || err == nil {
		t.Error("stop substituted the current task for the drawn task")
	}
	id := sendWrite(t, l.c, stop)
	l.take("stop").reply <- `{"result":{}}`
	l.posted()()
	writeRow(t, &l.m, id, client.WriteDone)
	fresh.reply <- stoppedOpen
	l.posted()()
	id = sendWrite(t, l.c, cont)
	x := l.take("continue")
	x.reply <- inputDone
	l.posted()()
	writeRow(t, &l.m, id, client.WriteDone)
	id = sendWrite(t, l.c, set)
	l.take("setModel").reply <- `{"result":{}}`
	l.posted()()
	writeRow(t, &l.m, id, client.WriteDone)
}

func (l *writeLoop) openOptions(project client.ProjectID) writeHTTP {
	l.Helper()
	l.c.ReadOptions(project)
	x := l.take("options")
	if x.body != fmt.Sprintf(`{"project":%q}`, project) {
		l.Fatalf("wrong options target: %s", x.body)
	}
	return x
}

func (l *writeLoop) option(project client.ProjectID, extension client.ExtensionID, name string) client.Option {
	l.Helper()
	for _, p := range l.m.Projects {
		if p.ID == project {
			for _, o := range p.Options {
				if o.Key == (client.OptionKey{Extension: extension, Name: name}) {
					return o
				}
			}
		}
	}
	l.Fatalf("missing option %s/%s/%s", project, extension, name)
	return client.Option{}
}

func TestWriteRuntimeOptionsResultWinsOverStaleAndCutRenewal(t *testing.T) {
	l := liveWrites(t, false, "setOptions", "options")
	l.inbox(emptyInbox)
	for len(l.m.Projects) < 2 {
		l.posted()()
	}
	for _, project := range []client.ProjectID{"p", "q"} {
		l.openOptions(project).reply <- optionsSnapshot
		l.posted()()
	}
	old := l.openOptions("p")
	id := sendWrite(t, l.c, client.SetOptions{Project: "p", Extension: "ext", Patch: map[string]client.Scalar{
		"k": {Kind: client.StringScalar, Text: "requested"}, "secret": {Kind: client.StringScalar, Text: "sent-secret-not-for-display"},
	}})
	call := l.take("setOptions")
	old.reply <- optionsSnapshot
	stale := l.posted()
	call.reply <- `{"result":{"value":{"k":"actual","secret":"never-display-this","n":9007199254740993}}}`
	l.posted()()
	writeRow(t, &l.m, id, client.WriteDone)
	stale()
	fresh := l.take("options")
	fresh.reply <- "" // HTTP completed without an envelope
	l.posted()()
	if got := l.option("p", "ext", "k").Value.Text; got != "actual" {
		t.Errorf("stale or cut read lost authoritative result: %q", got)
	}
	if got := l.option("p", "ext", "secret").Value; got != (client.Scalar{}) {
		t.Error("malformed secret value leaked or kept an obsolete presence bit")
	}
	if got := l.option("p", "ext", "reset"); got.Value.Kind != client.MissingScalar || got.Default.Text != "fallback" {
		t.Errorf("omitted value was not reset independently of schema default: %+v", got)
	}
	if got := l.option("p", "ext", "n").Value.Number; got != "9007199254740993" {
		t.Errorf("option number lost precision: %q", got)
	}
	if l.option("p", "other", "k").Value.Text != "other extension" || l.option("q", "ext", "k").Value.Text != "old" {
		t.Fatal("result was applied outside its project and extension")
	}
	if strings.Contains(fmt.Sprintf("%+v", l.m.Projects), "never-display-this") {
		t.Fatal("reply secret appeared in the model's project data")
	}
}

func TestWriteRuntimeOptionsLateReplacementCannotOverride(t *testing.T) {
	l := liveWrites(t, false, "setOptions", "options")
	l.inbox(emptyInbox)
	for len(l.m.Projects) < 2 {
		l.posted()()
	}
	l.openOptions("p").reply <- optionsSnapshot
	l.posted()()
	send := func(ext client.ExtensionID, text string) (client.WriteID, writeHTTP) {
		t.Helper()
		id := sendWrite(t, l.c, client.SetOptions{Project: "p", Extension: ext, Patch: map[string]client.Scalar{"k": {Kind: client.StringScalar, Text: text}}})
		return id, l.take("setOptions")
	}
	old, a := send("ext", "earlier")
	newer, b := send("ext", "later")
	other, c := send("other", "independent")
	b.reply <- `{"result":{"value":{"k":"new authoritative","secret":true}}}`
	l.posted()()
	writeRow(t, &l.m, newer, client.WriteDone)
	l.take("options").reply <- ""
	l.posted()()
	c.reply <- `{"refused":{"code":"bad_options","message":"bad patch","value":{"k":"not accepted"}}}`
	l.posted()()
	writeRow(t, &l.m, other, client.WriteRefused)
	a.reply <- `{"result":{"value":{"k":"late old reply","secret":false}}}`
	l.posted()()
	writeRow(t, &l.m, old, client.WriteDone)
	if got := l.option("p", "ext", "k").Value.Text; got != "new authoritative" || !l.option("p", "ext", "secret").Value.Bool {
		t.Errorf("obsolete completion replaced the newer result: %q", got)
	}
	if got := l.option("p", "other", "k").Value.Text; got != "other extension" {
		t.Errorf("refused write applied values: %q", got)
	}
	l.noWire()

	id, malformed := send("ext", "malformed")
	malformed.reply <- `{"result":{"value":null}}`
	l.posted()()
	writeRow(t, &l.m, id, client.WriteDone) // server acknowledged the write, but supplied no usable values
	l.take("options").reply <- ""
	l.posted()()
	if got := l.option("p", "ext", "k").Value.Text; got != "new authoritative" {
		t.Fatalf("malformed success erased a known value: %q", got)
	}
}

func TestWriteRuntimeBindConflictReportsOnlyCorrelatedStoredFields(t *testing.T) {
	l := liveWrites(t, false, "bind")
	l.inbox(emptyInbox)
	id := sendWrite(t, l.c, client.Bind{Project: "p", Workdir: "/requested", Extensions: []client.ExtensionID{"wanted"}})
	other := sendWrite(t, l.c, client.Bind{Project: "q", Workdir: "/q"})
	first, second := l.take("bind"), l.take("bind")
	if strings.Contains(first.body, `"project":"q"`) {
		first, second = second, first
	}
	second.reply <- `{"refused":{"code":"conflict","message":"wrong project context","project":{"project":"p","workdir":"/unrelated","extensions":[]}}}`
	l.posted()()
	first.reply <- `{"refused":{"code":"conflict","message":"p is bound with other fields","project":{"project":"p","workdir":"/stored","extensions":["one","two"],"missing":["two"]}}}`
	l.posted()()
	writeRow(t, &l.m, id, client.WriteRefused)
	writeRow(t, &l.m, other, client.WriteRefused)
	binding, ok := l.m.BindConflict(id)
	want := []client.ProjectExtension{{ID: "one"}, {ID: "two", Missing: true}}
	if !ok || binding.Project != "p" || binding.Workdir != "/stored" || !slices.Equal(binding.Extensions, want) {
		t.Fatalf("wrong stored binding: %+v", binding)
	}
	if _, ok := l.m.BindConflict(other); ok {
		t.Fatal("an unrelated project gave that row a stored binding")
	}
	if err := l.c.Forget(id); err != nil {
		t.Fatal(err)
	}
	if _, ok := l.m.BindConflict(id); ok {
		t.Fatal("a forgotten write retained its conflict details")
	}
}

func TestWriteRuntimeRecoveredReceiptMatchesOnlyExactDraft(t *testing.T) {
	l := liveWrites(t, true, "answer", "decision", "putAttachment", "getAttachment")
	l.inbox(openInbox)
	notes := []client.Note{{Text: "about B", Scope: client.PassageNote, Start: 5, End: 6}, {Text: "whole"}}
	data := pngBytes(t, false)
	img := client.SnapshotRef{ID: snapshotID(data, "png"), Name: "capture.png"}
	refs := [][]client.SnapshotRef{{img}, nil}
	r := l.review(strings.Replace(openDecision, "Read this", "A😀B!", 1), notes, refs)
	id := l.c.Answer(r)
	l.take("getAttachment").reply <- fmt.Sprintf(`{"result":{"mimeType":"image/png","data":%q}}`, base64.StdEncoding.EncodeToString([]byte(data)))
	l.take("answer")
	l.c.Close() // persisted sending row restored as unknown; no automatic send
	l.m = client.Model{}
	l.dial()
	l.take("inbox").reply <- emptyInbox
	const annotations = `[{"text":"about B","range":{"start":3,"end":4},"attachments":[{"id":%q,"name":"capture.png"}]},{"text":"whole"}]`
	answered := fmt.Sprintf(`{"result":{"decision":{"id":"review","conversation":7,"status":"answered","basis":8,"choice":"yes","by":"device","choices":["yes","no"],"annotations":%s},"text":"A😀B!"}}`, fmt.Sprintf(annotations, img.ID))
	l.take("decision").reply <- answered
	l.posted()()
	row := writeRow(t, &l.m, id, client.WriteDone)
	if !row.AnswerRecovered || !row.AnswerCleared || row.AnswerPick != "yes" {
		t.Fatalf("missing restart reconciliation receipt: %+v", row)
	}
	m := &l.m
	if !m.AnswerReceiptMatches(id, writeDecision, notes, refs) {
		t.Fatal("recovered receipt did not match the original exact draft")
	}
	edited := slices.Clone(notes)
	edited[0].Text = "edited later"
	moved := slices.Clone(notes)
	moved[0].Start, moved[0].End = 6, 7
	img.ID = client.SnapshotID(strings.Repeat("f", 64) + ".png")
	if m.AnswerReceiptMatches(id, writeDecision, edited, refs) || m.AnswerReceiptMatches(id, writeDecision, moved, refs) ||
		m.AnswerReceiptMatches(id, writeDecision, notes, [][]client.SnapshotRef{{img}, nil}) ||
		m.AnswerReceiptMatches(id, client.DecisionRef{Project: "q", ID: writeDecision.ID}, notes, refs) ||
		m.AnswerReceiptMatches("other", writeDecision, notes, refs) {
		t.Fatal("recovered receipt matched a different draft or write")
	}
	l.c.ReadDecision(writeDecision)
	l.take("decision").reply <- strings.Replace(answered, `"basis":8`, `"basis":9`, 1)
	l.posted()()
	if m.AnswerReceiptMatches(id, writeDecision, notes, refs) {
		t.Fatal("recovered receipt ignored the current basis")
	}
	l.noWire()
}

func TestFA6RestoredAnswerKeepsWatchedBasis(t *testing.T) {
	for _, outcome := range []string{"inconclusive first inbox", "withdrawn after reconnect"} {
		t.Run(outcome, func(t *testing.T) {
			l := liveWrites(t, true, "answer", "decision")
			l.inbox(openInbox)
			r := l.review(openDecision, []client.Note{{Text: "exact original"}}, nil)
			id := l.c.Answer(r)
			if id == "" {
				t.Fatalf("initial Answer: %+v", l.m.WriteFailure)
			}
			original := l.take("answer")
			l.c.Close()
			l.m = client.Model{}
			l.dial()
			writeRow(t, &l.m, id, client.WriteUnknown)

			// Hold the first inbox frame until the ordinary Watch read is in flight.
			inbox := l.take("inbox")
			l.c.Watch(writeDecision)
			watched := l.take("decision")
			if outcome == "withdrawn after reconnect" {
				watched.reply <- strings.Replace(openDecision, "Read this", "stale session", 1)
				stale := l.posted()
				l.c.Reconnect()
				stale()
				if len(l.m.Decisions) != 0 {
					t.Fatal("pre-reconnect response published a basis")
				}
				first, second := l.take("inbox", "decision"), l.take("inbox", "decision")
				if first.name == "decision" {
					first, second = second, first
				}
				if first.name != "inbox" || second.name != "decision" {
					t.Fatal("reconnect did not restore the inbox and the watch")
				}
				inbox, watched = first, second
			}

			const partial = `{"result":{"decision":{"id":"review","conversation":7,"status":"answered","basis":8,"choice":"yes","by":"device","choices":["yes","no"]},"text":"Read this"}}`
			ordinary := partial
			if outcome == "withdrawn after reconnect" {
				ordinary = openDecision
			}
			watched.reply <- ordinary
			late := l.posted() // deliver the ordinary read after the absence check
			inbox.reply <- emptyInbox
			l.posted()()
			check := l.take("decision")
			if outcome == "withdrawn after reconnect" {
				const withdrawn = `{"result":{"decision":{"id":"review","conversation":7,"status":"withdrawn","basis":8}}}`
				check.reply <- withdrawn
				l.posted()()
				late()
				writeRow(t, &l.m, id, client.WriteRefused)
				if len(l.m.Decisions) != 1 || l.m.Decisions[0].Status != "withdrawn" {
					t.Fatalf("stale detail displaced withdrawal: %+v", l.m.Decisions)
				}
				l.take("decision").reply <- `{"result":{"decision":{"id":"review","conversation":7,"status":"withdrawn","basis":8},"text":"Read this"}}`
				l.posted()()
				if _, ok := l.m.Stored(id); ok || !l.m.Decisions[0].HasText {
					t.Fatal("renewed detail did not show the basis with resend still vetoed")
				}
				l.noWire()
				return
			}

			check.reply <- partial
			l.posted()()
			late()
			if len(l.m.Decisions) != 1 || !l.m.Decisions[0].HasText || l.m.Decisions[0].Text != "Read this" {
				t.Fatalf("inconclusive answer check stranded the watched basis: %+v", l.m.Decisions)
			}
			if p := writeRow(t, &l.m, id, client.WriteUnknown); p.AnswerCleared || p.AnswerRecovered || len(l.m.Notes) != 0 {
				t.Fatalf("partial detail was treated as an authoritative answer: %+v / %+v", p, l.m.Notes)
			}
			stored, ok := l.m.Stored(id)
			if !ok || !l.m.CanAnswer(stored) {
				t.Fatal("watched basis did not allow a stored readback")
			}
			l.noWire()
			if l.c.Answer(stored) != id || l.take("answer").body != original.body {
				t.Fatal("explicit stored resend did not preserve the original answer")
			}
		})
	}
}

const answerReply = `{"result":{"decision":{"id":"review","conversation":7,"status":"answered","basis":8,"choice":"yes","by":"device","choices":["yes","no"],"annotations":[{"text":"confirmed note"}]}}}`

func (l *writeLoop) assertRecordedNote() {
	l.Helper()
	if len(l.m.Decisions) != 1 || l.m.Decisions[0].Status != "answered" || len(l.m.Notes) != 1 || l.m.Notes[0].Text != "confirmed note" {
		l.Fatalf("detail read displaced the confirmed answer: %+v / %+v", l.m.Decisions, l.m.Notes)
	}
}

func TestWriteRuntimeAnswerRefreshAfterOneSecondDropsPreWriteDetail(t *testing.T) {
	l := liveWrites(t, false, "answer", "decision")
	l.inbox(openInbox)
	r := l.review(openDecision, []client.Note{{Text: "confirmed note"}}, nil)
	l.c.ReadDecision(writeDecision)
	old := l.take("decision")
	id := l.c.Answer(r)
	x := l.take("answer")
	old.reply <- openDecision
	late := l.posted()
	x.reply <- answerReply
	l.posted()()
	writeRow(t, &l.m, id, client.WriteDone)
	l.assertRecordedNote()
	late()
	l.assertRecordedNote()
	l.advance(time.Second - time.Millisecond)
	l.noWire()
	l.c.Watch(client.DecisionRef{}) // the receipt read is due even if no longer watched
	l.advance(time.Millisecond)
	fresh := l.take("decision")
	if !strings.Contains(fresh.body, `"decision":"review"`) {
		t.Fatalf("refreshed the wrong decision: %s", fresh.body)
	}
	fresh.reply <- `{"result":{"decision":{"id":"review","conversation":7,"status":"answered","basis":8,"choice":"yes","by":"device","choices":["yes","no"],"annotations":[{"text":"confirmed note"}]},"text":"Read this","then":{"status":"terminal","outcome":{"status":"done"}}}}`
	l.posted()()
	l.assertRecordedNote()
	if l.m.Decisions[0].Then.Status != "terminal" {
		t.Fatal("post-answer read did not supply the continuation state")
	}
	l.noWire()
}

func TestWriteRuntimeAnswerRefreshCannotReopenConfirmedDecision(t *testing.T) {
	l := liveWrites(t, false, "answer", "decision")
	l.inbox(openInbox)
	r := l.review(openDecision, []client.Note{{Text: "confirmed note"}}, nil)
	id := l.c.Answer(r)
	l.take("answer").reply <- answerReply
	l.posted()()
	writeRow(t, &l.m, id, client.WriteDone)
	l.advance(time.Second)
	l.take("decision").reply <- openDecision
	l.posted()()
	l.assertRecordedNote()
	if _, ok := l.m.Review(writeDecision, "no", nil); ok {
		t.Fatal("stale open detail restored answer authority")
	}
	l.advance(30 * time.Second)
	l.take("decision") // stale open detail must not stop polling an unfinished continuation
}

func TestWriteRuntimeInconclusiveAbsenceAllowsStoredResendOrFreshOpen(t *testing.T) {
	for _, outcome := range []string{"resend", "reappears", "superseded", "withdrawn", "conflict", "late conflict"} {
		t.Run(outcome, func(t *testing.T) {
			l := liveWrites(t, false, "answer", "decision")
			l.inbox(openInbox)
			r := l.review(openDecision, []client.Note{{Text: "exact original"}}, nil)
			l.c.Watch(client.DecisionRef{}) // keep the held basis; this test exercises only the reconciliation reads
			id := l.c.Answer(r)
			first := l.take("answer")
			first.reply <- lostAnswer
			l.posted()()
			writeRow(t, &l.m, id, client.WriteUnknown)
			if r, ok := l.m.Stored(id); ok && l.m.CanAnswer(r) {
				t.Fatal("stored review was authorized before the inbox renewed")
			}
			inbox := l.inbox(emptyInbox)
			detail := l.take("decision")
			switch outcome {
			case "superseded", "withdrawn":
				detail.reply <- strings.Replace(openDecision, `"status":"open"`, fmt.Sprintf(`"status":%q`, outcome), 1)
			case "conflict":
				detail.reply <- `{"result":{"decision":{"id":"review","conversation":7,"status":"answered","basis":8,"choice":"yes","by":"device","choices":["yes","no"],"annotations":[{"text":"other"}]},"text":"Read this"}}`
			default:
				detail.reply <- lostAnswer
			}
			l.posted()()
			l.noWire()
			switch outcome {
			case "resend":
				stored, ok := l.m.Stored(id)
				if !ok || !l.m.CanAnswer(stored) || l.c.Answer(stored) != id {
					t.Fatal("synthetic closure forbade an explicit readback of the unresolved request")
				}
				if got := l.take("answer").body; got != first.body {
					t.Fatal("explicit resend did not preserve the exact stored body")
				}
			case "late conflict":
				stored, ok := l.m.Stored(id)
				if !ok || !l.m.CanAnswer(stored) {
					t.Fatal("expected to pin an unresolved stored readback before new authority")
				}
				l.c.ReadDecision(writeDecision)
				l.take("decision").reply <- `{"result":{"decision":{"id":"review","conversation":7,"status":"answered","basis":8,"choice":"yes","by":"other-device","choices":["yes","no"],"annotations":[{"text":"exact original"}]},"text":"Read this"}}`
				l.posted()()
				if _, ok := l.m.Stored(id); ok || l.m.CanAnswer(stored) || l.c.Answer(stored) != "" {
					t.Fatal("an authoritative other-device answer did not veto stored resend")
				}
				l.noWire()
			case "reappears":
				inbox.reply <- failedStream
				l.posted()()
				l.advance(time.Second)
				l.inbox(openInbox)
				writeRow(t, &l.m, id, client.WriteNotRecorded)
				l.c.ReadDecision(writeDecision)
				l.take("decision").reply <- openDecision
				l.posted()()
				r, ok := l.m.Review(writeDecision, "no", nil)
				if !ok || !l.m.CanAnswer(r) || l.c.Answer(r) == "" {
					t.Fatal("matching fresh open decision could not authorize a new confirmed answer")
				}
				l.take("answer")
			default:
				writeRow(t, &l.m, id, client.WriteRefused)
				if _, ok := l.m.Stored(id); ok {
					t.Fatal("terminal decision evidence allowed stored resend")
				}
			}
		})
	}
}
