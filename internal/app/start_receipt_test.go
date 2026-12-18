package app

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/internal/client"
	"tau/internal/local"
)

// Restore real outbox rows in a single publication, with the inputs ahead of
// their create. The Start screen, device draft, and capture slot are mounted.
func TestAttachmentStartRestoredReceipts(t *testing.T) {
	for _, name := range []string{"done", "duplicate match", "unrelated inputs", "unknown input", "refused input", "unknown create", "capture save fails", "draft save fails"} {
		t.Run(name, func(t *testing.T) {
			const project = "render-core"
			const prompt = "Keep this first input"
			ref := client.ConvRef{Project: project, ID: 79}
			root := t.TempDir()
			t.Setenv("TAU_TOKEN_DIR", filepath.Join(root, "tokens"))
			profile, err := local.Open(filepath.Join(root, "profile"), nil)
			if err != nil {
				t.Fatal(err)
			}
			server, err := profile.Remember("https://start.example.test", "laptop", "start-test-token")
			if err != nil {
				t.Fatal(err)
			}
			write := func(doc local.Document, data []byte) {
				t.Helper()
				if err := server.Write(doc, data); err != nil {
					t.Fatal(err)
				}
			}
			jsonText := func(v any) string {
				t.Helper()
				b, err := json.Marshal(v)
				if err != nil {
					t.Fatal(err)
				}
				return string(b)
			}
			var files []client.AttachmentSnapshot
			var captures []map[string]string
			for _, name := range []string{"one.txt", "two.txt"} {
				f, err := client.NewAttachmentSnapshot(project, name, "Snapshot from "+name)
				if err != nil {
					t.Fatal(err)
				}
				files = append(files, f)
				captures = append(captures, map[string]string{"id": string(f.Ref().ID), "name": name, "data": base64.StdEncoding.EncodeToString([]byte(f.Bytes()))})
			}
			wantRefs := []client.SnapshotRef{files[0].Ref(), files[1].Ref()}
			write(local.Start, []byte(fmt.Sprintf(`{"lastProject":"notes-cli","lastWorkflow":{"render-core":{"workflow":"w1"}},"startDraft":{"project":%q,"workflow":"w1","text":%q,"attachmentProject":%q,"attachments":%s,"create":"w-create"}}`, project, prompt, project, jsonText(wantRefs))))
			_, _, epoch, err := client.DemoProfile(design.Fixture)
			if err != nil {
				t.Fatal(err)
			}
			stamp := client.Stamp{Millis: epoch.UnixMilli(), Present: true}
			input := func(id, state string, conv client.ConvRef, text string, cap []map[string]string, submission int) map[string]any {
				return map[string]any{"id": "w-" + id, "call": "input", "state": state, "at": stamp, "doneAt": stamp, "submission": submission,
					"body":            fmt.Sprintf(`{"project":%q,"conversation":%d,"text":%q,"requestId":%q}`, conv.Project, conv.ID, text, "r-"+id),
					"attachmentDraft": jsonText(client.InputWrite{Conv: conv, Text: text}), "captures": jsonText(cap),
					"refusal": client.Refusal{Code: "bad_request", Message: "try again"}}
			}
			create := map[string]any{"id": "w-create", "call": "create", "state": "done", "at": stamp, "doneAt": stamp, "attachmentStarted": ref.ID,
				"body": `{"project":"render-core","workflow":"w1"}`, "attachmentDraft": jsonText(client.InputWrite{Conv: client.ConvRef{Project: project}, Text: prompt}), "captures": jsonText(captures)}
			var rows []map[string]any
			switch name {
			case "unrelated inputs":
				rows = append(rows, input("wrong-dest", "done", client.ConvRef{Project: project, ID: 80}, prompt, captures, 1),
					input("wrong-text", "done", ref, "Different text", captures, 2),
					input("wrong-order", "done", ref, prompt, []map[string]string{captures[1], captures[0]}, 3),
					input("no-submission", "done", ref, prompt, captures, 0))
			case "unknown input", "refused input":
				state := "unknown"
				if name == "refused input" {
					state = "refused"
				}
				rows = append(rows, input("first", state, ref, prompt, captures, 0))
			case "unknown create":
				create["state"] = "unknown"
				delete(create, "attachmentStarted")
			default:
				rows = append(rows, input("first", "done", ref, prompt, captures, 1))
				if name == "duplicate match" {
					// The later matching refusal still runs even though the
					// earlier acknowledgment already cleared the draft.
					rows = append(rows, input("second", "refused", ref, prompt, captures, 0))
				}
			}
			rows = append(rows, create)
			write(local.Outbox, []byte(jsonText(map[string]any{"device": "laptop", "rows": rows})))

			findFile := func(base string) string {
				t.Helper()
				paths, err := filepath.Glob(filepath.Join(root, "profile", "servers", "*", base))
				if err != nil || len(paths) != 1 {
					t.Fatalf("find %s: %v, %v", base, paths, err)
				}
				return paths[0]
			}
			var c *client.Client
			var app *App
			var receipts []client.Pending
			var tracked []client.ConvRef
			var restore func()
			w := ui.NewTester(func() {
				MountRoot(RootOptions{Profile: profile, ReduceMotion: true, Dial: func(env client.Env) *client.Client {
					c = client.Demo(design.Fixture, env)
					if err := c.SaveCaptures(project, startAttachmentSlot, files); err != nil {
						t.Fatal(err)
					}
					return c
				}, Paired: func(s PairedSession) ShellOptions {
					// Replay the restored rows after both Start watchers mount.
					s.Model.Update(func(m *client.Model) {
						receipts, m.Outbox = m.Outbox, nil
					})
					start := newStartPage(s.Client, s.Model, s.Server.StartFile())
					InstallAttachments(s.Client, s.Model).installStart(start)
					var blocked string
					switch name {
					case "capture save fails":
						blocked = findFile("capture-*")
					case "draft save fails":
						blocked = findFile(string(local.Start))
					}
					if blocked != "" {
						restore = blockDraftFile(t, blocked)
					}
					start.opened = func(dest client.ConvRef) {
						tracked = append(tracked, dest)
						if name != "draft save fails" {
							b, err := server.Read(local.Start)
							if err != nil || !jsonContainsStartDestination(b, dest) {
								t.Fatalf("destination not saved before tracking: %s, %v", b, err)
							}
						}
					}
					return ShellOptions{Initial: Route{Kind: RouteStart}, Pages: Pages{Start: start.screen()}, BottomRight: func(a *App) {
						app = a
						start.observeReceipts(a)
					}}
				}})
			}, 980, 680)
			defer w.Close()
			if len(receipts) != len(rows) {
				t.Fatalf("restored %d receipts, want %d: model %+v", len(receipts), len(rows), app.Model.Peek().WriteFailure)
			}
			app.Model.Update(func(m *client.Model) { m.Outbox = receipts })
			w.Advance(100 * time.Millisecond)
			if app.Route().Kind != RouteStart || app.Focus() != StageRegion {
				t.Fatal("restored receipt navigated away from Start")
			}
			if restore != nil {
				restore()
			}
			wantTrack := []client.ConvRef{ref}
			if name == "unknown create" {
				wantTrack = nil
			}
			if !slices.Equal(tracked, wantTrack) {
				t.Fatalf("tracked %v; want %v", tracked, wantTrack)
			}
			diskCleared := name == "done" || name == "duplicate match"
			capturesCleared := diskCleared || name == "draft save fails"
			if diskCleared {
				// Resetting the mounted field re-saves it as an empty draft.
				assertStartDraft(t, server, project, "")
				assertStartField(t, w, "")
			} else {
				assertStartDraft(t, server, project, prompt)
			}
			kept, err := c.LoadCaptures(project, startAttachmentSlot)
			if capturesCleared {
				wantRefs = nil
			}
			if err != nil || !slices.Equal(captureRefs(kept), wantRefs) {
				t.Fatalf("stored capture refs %v, want %v: %v", captureRefs(kept), wantRefs, err)
			}
			for _, msg := range map[string][]string{
				"done": {"First input acknowledged."}, "duplicate match": {"First input refused · try again · draft kept"},
				"refused input": {"First input refused · try again · draft kept"}, "unknown input": {"First input not acknowledged · check Outbox · draft kept"},
				"unknown create": {"a conversation may have been created"}, "draft save fails": {"Cannot save the Start draft on this device.", "First input acknowledged."},
				"capture save fails": {"could not save"},
			}[name] {
				decisionText(t, w, msg)
			}
		})
	}
}

func jsonContainsStartDestination(b []byte, dest client.ConvRef) bool {
	var stored struct {
		StartDraft struct{ AttachmentConversation client.ConvRef }
	}
	return json.Unmarshal(b, &stored) == nil && stored.StartDraft.AttachmentConversation == dest
}

// Put a directory at the document path so reads/replacements fail on disk,
// even as root, without damaging the last durable bytes.
func blockDraftFile(t *testing.T, path string) func() {
	t.Helper()
	if err := os.Rename(path, path+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(path+".saved", path); err != nil {
			t.Fatal(err)
		}
	}
}
