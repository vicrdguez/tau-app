package app

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"tau/internal/client"
	"tau/internal/local"
)

func TestDecisionDraftReceiptsAfterLostReply(t *testing.T) {
	const passage = "Keep the field names."
	const whole = "Please show the result."
	for _, name := range []string{"tracked newer edit", "restored exact", "restored changed image", "notes save fails"} {
		t.Run(name, func(t *testing.T) {
			var chained []client.WriteID
			read := func(h *authorityHarness) []byte {
				t.Helper()
				b, err := h.server.Read(local.Notes)
				if err != nil {
					t.Fatal(err)
				}
				return b
			}
			write := func(h *authorityHarness, b []byte) {
				t.Helper()
				if err := h.server.Write(local.Notes, b); err != nil {
					t.Fatal(err)
				}
			}
			reader := func(seed bool) func(*authorityHarness) Screen {
				return func(h *authorityHarness) Screen {
					if seed {
						h.detail.Store(strings.Replace(h.detail.Load().(string), `"decision":{`, `"decision":{"annotationImages":true,`, 1))
						snapshot, err := client.NewAttachmentSnapshot(authorityRef.Project, h.pngRef.Name, string(h.pngBytes))
						if err != nil {
							t.Fatal(err)
						}
						if err := h.c.SaveCaptures(authorityRef.Project, decisionAttachmentSlot(authorityRef), []client.AttachmentSnapshot{snapshot}); err != nil {
							t.Fatal(err)
						}
						doc, err := json.Marshal(decisionNotesFile{Drafts: map[string][]noteDraft{decisionDemoPath: {
							{Text: whole, Images: []client.SnapshotRef{h.pngRef}},
							{Text: passage, Range: &MarkdownRange{Start: 2, End: 8}, Images: []client.SnapshotRef{h.pngRef}},
						}}}) // persisted in reverse readback order
						if err != nil {
							t.Fatal(err)
						}
						write(h, doc)
					}
					h.r.RecoveredDraft = func(ref client.DecisionRef, id client.WriteID) {
						if ref != authorityRef {
							t.Fatalf("chained hook for %v, want %v", ref, authorityRef)
						}
						chained = append(chained, id)
					}
					o := DecisionOptions{Client: h.c, Model: h.model, Notes: h.server.NotesFile(), Device: h.server.Device(), Recovery: h.r}
					InstallAttachments(h.c, h.model).InstallDecision(&o)
					return DecisionScreen(o)
				}
			}
			h := newAuthorityHarness(t, authorityRoute, 1280, nil, reader(true))
			before := read(h)
			x := h.revise()
			var request struct {
				Annotations []struct {
					Text        string
					Attachments []client.SnapshotRef
				}
			}
			if err := json.Unmarshal([]byte(x.body), &request); err != nil || len(request.Annotations) != 2 ||
				request.Annotations[0].Text != passage || request.Annotations[1].Text != whole ||
				!slices.Equal(request.Annotations[0].Attachments, []client.SnapshotRef{h.pngRef}) ||
				!slices.Equal(request.Annotations[1].Attachments, []client.SnapshotRef{h.pngRef}) {
				t.Fatalf("answer did not send both ordered notes and shared image: %s (%v)", x.body, err)
			}
			if name == "tracked newer edit" {
				h.a.Show(Route{Kind: RouteHome})
				h.tt.Frame()
				h.a.Show(authorityRoute)
				h.tt.Frame()
				decisionNote(t, h.tt, " mw", "Note", " Newer edit.")
				h.a.Show(Route{Kind: RouteHome})
				h.tt.Frame()
				before = read(h)
				if !bytes.Contains(before, []byte(whole+" Newer edit.")) {
					t.Fatalf("edit did not change device draft: %s", before)
				}
			}
			h.loseAnswer(x)
			if b := read(h); !bytes.Equal(b, before) {
				t.Fatalf("lost reply consumed drafts: %s", b)
			}
			var reply, body map[string]any
			if err := json.Unmarshal([]byte(h.wire("calls", "answer render-core/w1:3:design#2")), &reply); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(x.body), &body); err != nil {
				t.Fatal(err)
			}
			result := reply["result"].(map[string]any)
			result["decision"].(map[string]any)["annotations"] = body["annotations"]
			var detail struct{ Result struct{ Text string } }
			if err := json.Unmarshal([]byte(h.detail.Load().(string)), &detail); err != nil || detail.Result.Text == "" {
				t.Fatalf("missing source for recovered passage: %v", err)
			}
			result["text"] = detail.Result.Text
			b, err := json.Marshal(reply)
			if err != nil {
				t.Fatal(err)
			}
			var unblock func()
			if name == "notes save fails" {
				paths, err := filepath.Glob(filepath.Join(h.profile, "servers", "*", string(local.Notes)))
				if err != nil || len(paths) != 1 {
					t.Fatalf("find notes file: %v (%v)", paths, err)
				}
				unblock = blockDraftFile(t, paths[0])
			}
			h.detail.Store(string(b))
			if strings.HasPrefix(name, "restored") {
				h.c.Close()
				if name == "restored changed image" {
					before = bytes.Replace(before, []byte(h.pngRef.Name), []byte("other.png"), 1)
					write(h, before)
				}
				h = newAuthorityHarness(t, Route{Kind: RouteHome}, 1280, h, reader(false))
			} else {
				h.c.Reconnect()
			}
			h.wait(func() bool {
				m := h.model.Peek()
				p := answerPending(&m, authorityRef)
				return p.State == client.WriteDone && p.AnswerRecovered && p.AnswerCleared
			})
			if name == "notes save fails" {
				h.echo("Notes couldn’t be saved to this device.")
				if h.tt.HasText("Drafts kept on this device") {
					t.Fatal("desktop should publish the cleanup in memory even when the save fails")
				}
				unblock()
			}
			after := read(h)
			switch name {
			case "tracked newer edit":
				if bytes.Contains(after, []byte(passage)) || !bytes.Contains(after, []byte(whole+" Newer edit.")) {
					t.Fatalf("tracked cleanup did not preserve just the newer edit: %s", after)
				}
			case "restored exact":
				if string(after) != `{"drafts":{}}` {
					t.Fatalf("exact recovered draft remained on disk: %s", after)
				}
			default:
				if !bytes.Equal(before, after) {
					t.Fatalf("cleanup modified durable notes: %s", after)
				}
			}
			wantCaptures := []client.SnapshotRef{h.pngRef}
			if name == "restored exact" {
				wantCaptures = nil
			}
			captures, err := h.c.LoadCaptures(authorityRef.Project, decisionAttachmentSlot(authorityRef))
			if err != nil || !slices.Equal(captureRefs(captures), wantCaptures) {
				t.Fatalf("captures after receipt: %v, want %v (%v)", captureRefs(captures), wantCaptures, err)
			}
			var wantChain []client.WriteID
			if strings.HasPrefix(name, "restored") {
				m := h.model.Peek()
				wantChain = []client.WriteID{answerPending(&m, authorityRef).ID}
			}
			if !slices.Equal(chained, wantChain) {
				t.Fatalf("chained recovery = %v, want %v", chained, wantChain)
			}
			h.noWrite()
		})
	}
}
