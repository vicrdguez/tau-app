package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/internal/local"
)

const (
	answerTitle       = "Which archiving policy?"
	answerChoice      = "Choose revise"
	answerSource      = "A😀 first.\r\n\r\nSecond 🪶 block."
	firstDraft        = "First passage note. Keep open decisions visible during rollout, including old requests that this project can still answer. Say where the archived conversations will be available, and keep a link to their history."
	answerInbox       = `{"ops":[["r",{"render-core":{"archive":{"id":"archiving","conversation":7,"basis":8,"title":"Which archiving policy?","requestedAt":5}}}]]}`
	answerInboxAbsent = `{"ops":[["r",{}]]}`
	answerInboxCut    = `{"end":{"reason":"failed"}}`
	answerLost        = `{"unknown":{"code":"storage_failed","message":"no reply"}}`
	answerRefused     = `{"refused":{"code":"not_open","message":"The request was withdrawn"}}`
	answerPending     = "Answer status, render-core · archiving"
)

type phoneAnswerCall struct {
	body  []byte
	reply chan string
}

type phoneAnswerServer struct {
	inbox, detail atomic.Value
	listReplies   atomic.Value // map[string]chan string; closing a channel releases the default reply
	sends         atomic.Int32
	frames        chan string
	calls         chan phoneAnswerCall
	open          func() (local.Profile, error)
	local         local.Server
	root          string
}

func servePhoneAnswers(t *testing.T) *phoneAnswerServer {
	t.Helper()
	s := &phoneAnswerServer{
		frames: make(chan string, 1),
		calls:  make(chan phoneAnswerCall, 8),
	}
	s.inbox.Store(answerInbox)
	s.detail.Store(answerDetail("open", "", `[]`))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Tau-Protocol", "1")
		if r.Header.Get("Authorization") != "Bearer test-answer-token" {
			t.Error("wrong phone token")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		lists, _ := s.listReplies.Load().(map[string]chan string)
		if replies := lists[r.URL.Path]; replies != nil {
			// Consume the body so the server can observe cancellation.
			if _, err := io.Copy(io.Discard, r.Body); err != nil {
				return
			}
			select {
			case reply, ok := <-replies:
				if ok {
					fmt.Fprint(w, reply)
					return
				}
			case <-r.Context().Done():
				return
			}
		}
		switch r.URL.Path {
		case "/v1/":
			fmt.Fprint(w, `{"refused":{"code":"unknown_call","message":"","calls":["inbox","projects","decision","answer"]}}`)
		case "/v1/projects":
			fmt.Fprint(w, `{"result":{"items":[{"project":"render-core"}]}}`)
		case "/v1/inbox":
			w.Header().Set("Content-Type", "text/event-stream")
			flush := w.(http.Flusher)
			fmt.Fprintf(w, "data: %s\n\n", s.inbox.Load())
			flush.Flush()
			for {
				select {
				case frame := <-s.frames:
					fmt.Fprintf(w, "data: %s\n\n", frame)
					flush.Flush()
					if strings.Contains(frame, `"end"`) {
						return
					}
				case <-r.Context().Done():
					return
				}
			}
		case "/v1/decision":
			fmt.Fprint(w, s.detail.Load())
		case "/v1/answer":
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
			}
			s.sends.Add(1)
			call := phoneAnswerCall{body, make(chan string, 1)}
			s.calls <- call
			select {
			case reply := <-call.reply:
				fmt.Fprint(w, reply)
			case <-r.Context().Done():
			}
		case "/v1/conversations":
			fmt.Fprint(w, `{"result":{"items":[]}}`)
		case "/v1/telemetry", "/v1/extensions", "/v1/models", "/v1/timeline", "/v1/faults":
			fmt.Fprint(w, `{"result":{"items":[]}}`)
		default:
			t.Errorf("unexpected phone call %s", r.URL.Path)
			fmt.Fprint(w, `{"result":{}}`)
		}
	}))
	t.Cleanup(server.Close)
	s.open, _, s.root = privatePhone(t)
	profile, err := s.open()
	if err != nil {
		t.Fatal(err)
	}
	s.local, err = profile.Remember(server.URL, "answer-phone", "test-answer-token")
	if err != nil {
		t.Fatal(err)
	}
	setPhoneSetting(t, profile, []string{"theme"}, "tau-paper")
	return s
}

func answerDetail(status, by, annotations string) string {
	pick := ""
	if status == "answered" {
		pick = "revise"
	}
	return fmt.Sprintf(`{"result":{"decision":{"id":"archiving","conversation":7,"subject":"archive","title":%q,"status":%q,"basis":8,"choices":["approve","revise","decline"],"choice":%q,"by":%q,"annotations":%s},"text":%q}}`, answerTitle, status, pick, by, annotations, answerSource)
}

func (s *phoneAnswerServer) mount(t *testing.T, activity *phoneActivity, width float32) *ui.Tester {
	t.Helper()
	p := mountLivePhone(t, s.open, activity, width, 2*width)
	t.Cleanup(p.Close)
	awaitPhone(t, p, func() bool { return p.HasExactText("Connected") })
	return p
}

func (s *phoneAnswerServer) call(t *testing.T, p *ui.Tester) phoneAnswerCall {
	t.Helper()
	awaitPhone(t, p, func() bool { return len(s.calls) > 0 })
	return <-s.calls
}

func answerReader(t *testing.T, p *ui.Tester) {
	t.Helper()
	tap(t, p, answerTitle+", render-core #7")
	awaitPhone(t, p, func() bool { return p.HasText("Second 🪶 block.") })
}

func answerText(t *testing.T, p *ui.Tester, target, text string) {
	t.Helper()
	tap(t, p, "Add note")
	tap(t, p, target)
	typePhoneNote(t, p, text)
	tap(t, p, "Save note")
}

func answerCenter(r ui.Rect) ui.Point { return ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2} }

func answerChoose(t *testing.T, p *ui.Tester, width float32, choice string) {
	t.Helper()
	if r, ok := p.Find(choice); !ok || r.Y+r.H > 2*width-24 {
		conversationSwipe(p, width, 2*width-62, 160)
	}
	tap(t, p, choice)
	visible(t, p, "Review answer", answerTitle)
}

func (s *phoneAnswerServer) noAnswerYet(t *testing.T, want int32) {
	t.Helper()
	if got := s.sends.Load(); got != want {
		t.Fatalf("wire answers = %d, want %d", got, want)
	}
}

func (s *phoneAnswerServer) savedTexts(t *testing.T) []string {
	t.Helper()
	raw, err := s.local.Read(local.Notes)
	if err != nil {
		t.Fatal(err)
	}
	if raw == nil {
		return nil
	}
	var notes struct{ PhoneDrafts []struct{ Text string } }
	if err := json.Unmarshal(raw, &notes); err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, d := range notes.PhoneDrafts {
		texts = append(texts, d.Text)
	}
	slices.Sort(texts)
	return texts
}

func TestPhoneAnswerReviewAndWire(t *testing.T) {
	for _, width := range []float32{320, 390} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			s := servePhoneAnswers(t)
			p := s.mount(t, newPhoneActivity(), width)
			answerReader(t, p)
			answerText(t, p, "Whole document", "Whole request note")
			answerText(t, p, "Add note to block 2", "Second passage note")
			answerText(t, p, "Add note to block 1", firstDraft)
			answerChoose(t, p, width, answerChoice)
			visible(t, p, "revise", "A😀 first.", "First passage note")
			button := target(t, p, "Send answer")
			insidePhone(t, button, width, 2*width, 24)
			pt := answerCenter(button)
			// The down is too early even though the up is after the arm.
			p.FingerDown(pt)
			p.Advance(430 * time.Millisecond)
			p.FingerUp(pt)
			p.Frame()
			visible(t, p, "Review answer")
			s.noAnswerYet(t, 0)
			if err := p.Focus("Send answer"); err != nil {
				t.Fatal(err)
			}
			p.Key(0, ui.KeyEnter)
			p.KeyPress(0, ui.KeySpace)
			p.KeyRepeat(0, ui.KeySpace)
			p.KeyRelease(0, ui.KeySpace)
			p.Key(0, ui.KeyY)
			visible(t, p, "Review answer")
			snapshot(t, p, fmt.Sprintf("%g-answer-review", width))
			before, _ := p.AccessNamed("Whole request note")
			conversationSwipe(p, width, button.Y-20, button.Y-250)
			for _, text := range []string{"Second 🪶 block.", "Second passage note", "Whole document note", "Whole request note"} {
				if node, ok := p.AccessNamed(text); !ok || node.Offscreen || node.Bounds.Y+node.Bounds.H > button.Y {
					t.Errorf("not reachable in review scroller: %q: %+v", text, node)
				}
			}
			after, _ := p.AccessNamed("Whole request note")
			if !before.Offscreen && !before.Bounds.Empty() && after.Bounds.Y >= before.Bounds.Y {
				t.Fatalf("review did not scroll: whole note bounds %v -> %v", before.Bounds, after.Bounds)
			}
			if after := target(t, p, "Send answer"); after != button {
				t.Fatalf("Send scrolled: %v -> %v", button, after)
			}
			snapshot(t, p, fmt.Sprintf("%g-answer-review-notes", width))
			// Cancel a fresh start; a later fresh tap will still work.
			p.FingerDown(pt)
			p.FingerCancel()
			p.Frame()
			visible(t, p, "Review answer")
			s.noAnswerYet(t, 0)
			// Consecutive gestures at the same spot must not repeat the call.
			for range 2 {
				p.FingerDown(pt)
				p.FingerUp(pt)
			}
			p.Frame()
			call := s.call(t, p)
			visible(t, p, "Sending answer")
			const annotations = `[{"text":"` + firstDraft + `","range":{"start":0,"end":10}},{"text":"Second passage note","range":{"start":14,"end":30}},{"text":"Whole request note"}]`
			want := `{"project":"render-core","decision":"archiving","basis":8,"choice":"revise","annotations":` + annotations + `}`
			var got, expected any
			if json.Unmarshal(call.body, &got) != nil || json.Unmarshal([]byte(want), &expected) != nil {
				t.Fatal("invalid wire JSON")
			}
			g, _ := json.Marshal(got)
			e, _ := json.Marshal(expected)
			if !bytes.Equal(g, e) {
				t.Fatalf("wire answer = %s, want %s", g, e)
			}
			if got := s.savedTexts(t); len(got) != 3 {
				t.Fatalf("cleared notes while sending: %v", got)
			}
			call.reply <- answerDetail("answered", "answer-phone", annotations)
			awaitPhone(t, p, func() bool { return p.HasText("Answer sent") })
			if got := s.savedTexts(t); len(got) != 0 {
				t.Fatalf("confirmed notes not cleared: %v", got)
			}
			s.noAnswerYet(t, 1)
		})
	}
}

func TestPhoneAnswerChoiceOrder(t *testing.T) {
	s := servePhoneAnswers(t)
	p := s.mount(t, newPhoneActivity(), 390)
	answerReader(t, p)
	approve := target(t, p, "Choose approve")
	revise := target(t, p, "Choose revise")
	decline := target(t, p, "Choose decline")
	if approve.Y >= revise.Y || revise.Y >= decline.Y {
		t.Fatalf("offered choices not drawn in server order: approve=%v, revise=%v, decline=%v", approve, revise, decline)
	}
	s.noAnswerYet(t, 0)
}

func TestPhoneAnswerReviewInvalidation(t *testing.T) {
	for _, trigger := range []string{"Cancel", "Back", "suspend", "focus", "cut inbox", "revoked", "revised", "desktop answered"} {
		t.Run(trigger, func(t *testing.T) {
			s := servePhoneAnswers(t)
			activity := newPhoneActivity()
			p := s.mount(t, activity, 390)
			answerReader(t, p)
			answerChoose(t, p, 390, answerChoice)
			p.Advance(450 * time.Millisecond)
			pt := answerCenter(target(t, p, "Send answer"))
			if trigger != "Cancel" {
				p.FingerDown(pt)
			}
			switch trigger {
			case "Cancel":
				tap(t, p, "Cancel")
			case "Back":
				p.Key(0, ui.KeyBack)
			case "suspend":
				activity.setSuspended(true)
				p.Frame()
				activity.setSuspended(false)
			case "focus":
				activity.setFocused(false)
				p.Frame()
				activity.setFocused(true)
			case "cut inbox":
				s.frames <- answerInboxCut
			case "revoked":
				s.frames <- `{"end":{"reason":"revoked"}}`
			case "revised":
				s.frames <- strings.Replace(answerInbox, `"basis":8`, `"basis":9`, 1)
			case "desktop answered":
				s.detail.Store(answerDetail("answered", "desktop", `[]`))
				s.frames <- answerInboxAbsent
			}
			awaitPhone(t, p, func() bool { return !p.HasText("Review answer") })
			if trigger != "Cancel" {
				p.FingerUp(pt)
			}
			p.Frame()
			if p.HasText("Needs you") {
				t.Fatal("dismissing review navigated away from reader")
			}
			s.noAnswerYet(t, 0)
		})
	}
}

func TestPhoneAnswerReviewRequiresVisiblePaint(t *testing.T) {
	s := servePhoneAnswers(t)
	p := s.mount(t, newPhoneActivity(), 390)
	answerReader(t, p)
	choice := answerCenter(target(t, p, answerChoice))
	p.FingerDown(choice)
	p.FingerUp(choice)
	// Occlude the review before its visible exposure has elapsed.
	p.SetInsets(26, 8, 680, 10)
	p.Advance(2 * time.Second)
	p.SetInsets(26, 8, 24, 10)
	tap(t, p, "Send answer")
	visible(t, p, "Review answer")
	s.noAnswerYet(t, 0)
	p.Advance(410 * time.Millisecond)
	tap(t, p, "Send answer")
	s.call(t, p).reply <- answerRefused
}

func TestPhoneAnswerZeroIDDoesNotLookSent(t *testing.T) {
	s := servePhoneAnswers(t)
	if err := s.local.Write(local.Outbox, []byte(`{"version":42,"items":false}`)); err != nil {
		t.Fatal(err)
	}
	p := s.mount(t, newPhoneActivity(), 390)
	answerReader(t, p)
	answerText(t, p, "Whole document", "Leave this draft intact")
	answerChoose(t, p, 390, answerChoice)
	p.Advance(420 * time.Millisecond)
	tap(t, p, "Send answer")
	visible(t, p, "Answer not sent")
	s.noAnswerYet(t, 0)
	if got := s.savedTexts(t); !slices.Equal(got, []string{"Leave this draft intact"}) {
		t.Fatalf("failed answer changed drafts: %v", got)
	}
}

func TestPhoneAnswerRecoveryFromHome(t *testing.T) {
	for _, outcome := range []string{"resend and refusal", "recorded after relaunch", "other device", "new source", "newer edit"} {
		t.Run(outcome, func(t *testing.T) {
			s := servePhoneAnswers(t)
			p := s.mount(t, newPhoneActivity(), 390)
			answerReader(t, p)
			answerText(t, p, "Whole document", "Original note")
			answerChoose(t, p, 390, answerChoice)
			p.Advance(420 * time.Millisecond)
			tap(t, p, "Send answer")
			original := s.call(t, p)
			// Leave the reader and return through Home without an inbox entry.
			p.Key(0, ui.KeyBack)
			visible(t, p, "Needs you", "Sending answer")
			s.inbox.Store(answerInboxAbsent)
			original.reply <- answerLost
			awaitPhone(t, p, func() bool { return p.HasText("No reply") })
			if got := s.savedTexts(t); !slices.Equal(got, []string{"Original note"}) {
				t.Fatalf("loss cleared drafts: %v", got)
			}
			p.Close()
			if outcome == "newer edit" {
				// Simulate a later note saved under this same source while the
				// earlier submission is still unresolved.
				raw, err := s.local.Read(local.Notes)
				if err != nil {
					t.Fatal(err)
				}
				if err := s.local.Write(local.Notes, bytes.Replace(raw, []byte("Original note"), []byte("Edited note"), 1)); err != nil {
					t.Fatal(err)
				}
			}
			conversations := make(chan string)
			if outcome != "resend and refusal" {
				by := "answer-phone"
				if outcome == "other device" {
					by = "desktop"
				}
				detail := answerDetail("answered", by, `[{"text":"Original note"}]`)
				if outcome == "new source" {
					detail = strings.Replace(detail, "Second 🪶 block.", "Replaced source.", 1)
				}
				s.detail.Store(detail)
			} else {
				s.listReplies.Store(map[string]chan string{"/v1/conversations": conversations})
			}
			p = s.mount(t, newPhoneActivity(), 390)
			p.Advance(10 * time.Second)
			s.noAnswerYet(t, 1)
			if outcome != "resend and refusal" {
				status := "Answer sent"
				if outcome == "other device" {
					status = "Answer refused"
				}
				awaitPhone(t, p, func() bool { return p.HasText(status) })
				var want []string
				switch outcome {
				case "other device", "new source":
					want = []string{"Original note"}
				case "newer edit":
					want = []string{"Edited note"}
				}
				if got := s.savedTexts(t); !slices.Equal(got, want) {
					t.Fatalf("drafts after reconciliation: %v, want %v", got, want)
				}
				if _, ok := p.Find("Review stored answer"); ok {
					t.Fatal("settled answer offered a resend")
				}
				return
			}
			awaitPhone(t, p, func() bool {
				return p.HasText("No reply") && p.HasExactText("No requests need you right now.") && p.HasExactText("Waiting for conversations…")
			})
			snapshot(t, p, "390-answer-pending-home")
			button := target(t, p, answerPending)
			if button.W < 44 || button.H < 44 {
				t.Fatalf("touch target %q too small: %v", answerPending, button)
			}
			pt := answerCenter(button)
			// The successful list refresh lands between the two halves of one tap.
			p.FingerDown(pt)
			close(conversations)
			awaitPhone(t, p, func() bool { return p.HasExactText("No conversations in this project yet.") })
			if after := target(t, p, answerPending); after != button {
				t.Fatalf("pending answer target moved during refresh: %v -> %v", button, after)
			}
			p.FingerUp(pt)
			awaitPhone(t, p, func() bool { _, ok := p.Find("Review stored answer"); return ok })
			s.noAnswerYet(t, 1)
			tap(t, p, "Review stored answer")
			visible(t, p, "Review stored answer", "revise", "Original note")
			tap(t, p, "Send answer again")
			visible(t, p, "Original note")
			s.noAnswerYet(t, 1)
			p.Advance(410 * time.Millisecond)
			snapshot(t, p, "390-answer-recovery")
			tap(t, p, "Send answer again")
			resend := s.call(t, p)
			if !bytes.Equal(original.body, resend.body) {
				t.Fatalf("different resend body: %s / %s", original.body, resend.body)
			}
			resend.reply <- answerRefused
			awaitPhone(t, p, func() bool { return p.HasText("Answer refused") })
			if _, ok := p.Find("Review stored answer"); ok {
				t.Fatal("refused answer offered stored resend")
			}
			if got := s.savedTexts(t); !slices.Equal(got, []string{"Original note"}) {
				t.Fatalf("refusal cleared draft: %v", got)
			}
			s.noAnswerYet(t, 2)
		})
	}
}

func TestPhoneAnswerReceiptSaveFailureKeepsDraft(t *testing.T) {
	s := servePhoneAnswers(t)
	p := s.mount(t, newPhoneActivity(), 390)
	answerReader(t, p)
	answerText(t, p, "Whole document", "Keep this note")
	answerChoose(t, p, 390, answerChoice)
	p.Advance(420 * time.Millisecond)
	tap(t, p, "Send answer")
	call := s.call(t, p)
	p.Key(0, ui.KeyBack)
	paths, err := filepath.Glob(filepath.Join(s.root, "phone-profile", "servers", "*", string(local.Notes)))
	if err != nil || len(paths) != 1 {
		t.Fatalf("find phone notes: %v (%v)", paths, err)
	}
	path := paths[0]
	before, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(before, []byte(`"SentBy"`)) {
		t.Fatalf("missing durable submitted draft: %s (%v)", before, err)
	}
	if err := os.Rename(path, path+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	result := answerDetail("answered", "answer-phone", `[{"text":"Keep this note"}]`)
	s.detail.Store(result)
	call.reply <- result
	awaitPhone(t, p, func() bool { return p.HasText("Couldn't update which drafts were sent") })
	visible(t, p, "Answer sent")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".saved", path); err != nil {
		t.Fatal(err)
	}
	if after, err := s.local.Read(local.Notes); err != nil || !bytes.Equal(after, before) {
		t.Fatalf("failed cleanup lost durable draft: %s (%v)", after, err)
	}
	// A direct reply is not recovered evidence on a fresh launch.
	p.Close()
	p = s.mount(t, newPhoneActivity(), 390)
	if got := s.savedTexts(t); !slices.Equal(got, []string{"Keep this note"}) {
		t.Fatalf("reopened drafts = %v", got)
	}
	s.noAnswerYet(t, 1)
}

func TestPhoneAnswerStillOpenNeedsNewReview(t *testing.T) {
	s := servePhoneAnswers(t)
	p := s.mount(t, newPhoneActivity(), 390)
	answerReader(t, p)
	answerChoose(t, p, 390, answerChoice)
	p.Advance(420 * time.Millisecond)
	tap(t, p, "Send answer")
	s.call(t, p).reply <- answerLost // renewed inbox still lists it as open
	awaitPhone(t, p, func() bool { return p.HasText("Answer not recorded") })
	if _, ok := p.Find("Review stored answer"); ok {
		t.Fatal("a known unrecorded answer could resend its old confirmation")
	}
	answerChoose(t, p, 390, "Choose approve")
	visible(t, p, "approve")
	s.noAnswerYet(t, 1)
}

func TestPhoneAnswerDemoReplacementDiscardsReview(t *testing.T) {
	o := demoOptions(t)
	p := mountPhone(t, o, 390, 780)
	defer p.Close()
	before, err := o.Server.Read(local.Outbox)
	if err != nil {
		t.Fatal(err)
	}
	tap(t, p, decisionHomeLabel)
	p.Advance(60 * time.Millisecond)
	visible(t, p, "render-core · w1:3:design#2")
	// The long recorded document puts its choices below the first screen.
	for range 5 {
		if r, ok := p.Find("Choose approve"); ok && r.Y+r.H <= 756 {
			break
		}
		conversationSwipe(p, 390, 685, 125)
	}
	tap(t, p, "Choose approve")
	visible(t, p, "Review answer")
	p.Advance(3600 * time.Millisecond)
	visible(t, p, "This request was replaced")
	if _, ok := p.Find("Send answer"); ok {
		t.Fatal("replacement kept review live")
	}
	after, err := o.Server.Read(local.Outbox)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("dismissed Demo review wrote to outbox: %v", err)
	}
}
