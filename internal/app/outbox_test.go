package app

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/local"
)

func TestAnswerAuthoritySource(t *testing.T) {
	// The project-wide typed guard checks production uses of Answer and
	// Stored. Also guard this package's tests and the new Recorded seam.
	err := filepath.WalkDir(".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || path == "readback.go" {
			return err
		}
		set := token.NewFileSet()
		f, err := parser.ParseFile(set, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if s, ok := n.(*ast.SelectorExpr); ok && slices.Contains([]string{"Answer", "Stored", "Recorded"}, s.Sel.Name) {
				t.Errorf("%s: %s is reserved for readback.go (including method values)", set.Position(s.Pos()), s.Sel.Name)
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestFC12MountedOutboxRestoredOptionAndInputPolicies(t *testing.T) {
	h := newAuthorityHarness(t, Route{Kind: RouteHome}, 999, nil)
	conv := client.ConvRef{Project: "render-core", ID: 3}
	h.c.Show(client.Stage, conv)
	h.wait(func() bool {
		return slices.ContainsFunc(h.model.Peek().Open, func(c client.Conv) bool { return c.Ref == conv && c.StreamLive })
	})
	if _, err := h.c.Send(client.SetModel{Conv: conv, Model: "model-from-yesterday"}); err != nil {
		t.Fatal(err)
	}
	set := h.take("setModel")
	set.reply <- h.wire("refusals", "unknown (storage)", "reply")
	h.wait(func() bool { return hasRecoveryState(h, "setModel", client.WriteUnknown) })
	if _, err := h.c.Send(client.InputWrite{Conv: conv, Text: "keep my  spaces\nand newline", Mode: client.Steer}); err != nil {
		t.Fatal(err)
	}
	input := h.take("input")
	input.reply <- h.wire("refusals", "unknown (storage)", "reply")
	h.wait(func() bool { return hasRecoveryState(h, "input", client.WriteUnknown) })
	h.c.Close()

	h = newAuthorityHarness(t, Route{Kind: RouteHome}, 999, h)
	h.tt.Advance(70 * time.Second)
	h.outbox()
	h.echo("may not have been applied · set it again")
	h.echo("not sent automatically")
	if err := h.tt.Click("setModel · render-core #3"); err != nil {
		t.Fatal(err)
	}
	h.press(ui.KeySpace, ui.KeyR, ui.KeyT)
	h.echo("set it again")
	h.noWrite()
	// Select the input through its visible row, independent of default order.
	if err := h.tt.Click("input · render-core #3"); err != nil {
		t.Fatal(err)
	}
	h.tt.Key(ui.Shift, ui.KeyK)
	h.echo("and newline")
	h.assertNoSecrets()
	h.tt.Key(ui.Shift, ui.KeyK)
	h.press(ui.KeySpace, ui.KeyR, ui.KeyT)
	x := h.take("input")
	assertAuthorityBody(t, x, input.body)
}

func TestFC12SixAttemptsThenManualInMountedOutbox(t *testing.T) {
	h := newAuthorityHarness(t, Route{Kind: RouteHome}, 999, nil)
	if _, err := h.c.Send(client.InputWrite{Conv: client.ConvRef{Project: "render-core", ID: 3}, Text: "once"}); err != nil {
		t.Fatal(err)
	}
	first := h.take("input")
	x := first
	for _, sec := range []int{1, 2, 4, 8, 16, 30} {
		x.reply <- h.wire("refusals", "unknown (storage)", "reply")
		h.wait(func() bool { return hasRecoveryState(h, "input", client.WriteUnknown) })
		h.tt.Advance(time.Duration(sec) * time.Second)
		x = h.take("input")
		assertAuthorityBody(t, x, first.body)
	}
	x.reply <- h.wire("refusals", "unknown (storage)", "reply")
	h.wait(func() bool { return hasRecoveryState(h, "input", client.WriteUnknown) })
	h.tt.Advance(30 * time.Second)
	h.noWrite()
	h.outbox()
	h.echo("not sent automatically")
	h.press(ui.KeySpace, ui.KeyR, ui.KeyT)
	assertAuthorityBody(t, h.take("input"), first.body)
}

func TestFK13OutboxForgetIsImmediateAndLocal(t *testing.T) {
	h := newAuthorityHarness(t, authorityRoute, 999, nil)
	x := h.revise()
	x.reply <- h.wire("refusals", "unknown (storage)", "reply")
	h.wait(func() bool { return h.a.Focus() == StageRegion && hasRecoveryState(h, "answer", client.WriteUnknown) })
	h.outbox()
	h.press(ui.KeyX)
	h.echo("No writes in the outbox.")
	h.noWrite()
	h.press(ui.KeyEscape)
	h.openAnswer()
	h.echo("◆ ANSWER")
	if len(h.drafts) != 2 {
		t.Fatal("local removal discarded drafts")
	}
}

func TestOutboxRefusedInputRestoresBeforeRemovingAndNavigating(t *testing.T) {
	for _, failure := range []string{"older draft", "outbox save"} {
		t.Run(failure, func(t *testing.T) {
			h := newAuthorityHarness(t, Route{Kind: RouteHome}, 999, nil)
			conv := client.ConvRef{Project: "render-core", ID: 3}
			h.c.Show(client.Stage, conv)
			h.wait(func() bool {
				m := h.model.Peek()
				return m.ConversationWriteReady(conv) && m.ModelAcceptsImages(authorityImageModel) &&
					slices.ContainsFunc(m.Open, func(c client.Conv) bool { return c.Ref == conv && c.Agent.Model == authorityImageModel })
			})
			source := filepath.Join(t.TempDir(), h.pngRef.Name)
			if err := os.WriteFile(source, h.pngBytes, 0o600); err != nil {
				t.Fatal(err)
			}
			selected, err := os.ReadFile(source)
			if err != nil {
				t.Fatal(err)
			}
			shot, err := client.NewAttachmentSnapshot(conv.Project, h.pngRef.Name, string(selected))
			if err != nil || shot.Ref() != h.pngRef {
				t.Fatalf("capture did not match the file digest: %v, %v", shot.Ref(), err)
			}
			if err := os.WriteFile(source, []byte("changed after selecting"), 0o600); err != nil {
				t.Fatal(err)
			}
			in := client.InputWrite{Conv: conv, Text: " keep  spaces\n", Mode: client.FollowUp, Snapshots: []client.AttachmentSnapshot{shot}}
			// The draft owner persists exact bytes, not a path to the now changed file.
			type draft struct {
				Conv  client.ConvRef
				Text  string
				Mode  client.InputMode
				File  client.SnapshotRef
				PNG64 string
			}
			want := draft{conv, in.Text, in.Mode, h.pngRef, base64.StdEncoding.EncodeToString(h.pngBytes)}
			write := func(value draft) error {
				b, err := json.Marshal(value)
				if err != nil {
					return err
				}
				return h.server.Write(local.ComposerDrafts, b)
			}
			load := func() draft {
				t.Helper()
				b, err := h.server.Read(local.ComposerDrafts)
				if err != nil {
					t.Fatal(err)
				}
				var stored draft
				if b != nil {
					if err := json.Unmarshal(b, &stored); err != nil {
						t.Fatal(err)
					}
				}
				return stored
			}
			older := draft{Conv: conv, Text: "an existing draft"}
			if failure == "older draft" {
				if err := write(older); err != nil {
					t.Fatal(err)
				}
			}
			h.r.RestoreInput = func(got client.InputWrite) error {
				if len(got.Attachments) != 0 || len(got.Snapshots) != 1 {
					t.Fatal("restore did not supply the captured bytes")
				}
				file := got.Snapshots[0]
				value := draft{got.Conv, got.Text, got.Mode, file.Ref(), base64.StdEncoding.EncodeToString([]byte(file.Bytes()))}
				if value != want || file.Kind() != client.AttachmentPNG || file.Project() != conv.Project {
					t.Fatalf("did not restore typed input, mode and attachment: %+v", value)
				}
				stored := load()
				if stored != (draft{}) && stored != value {
					return errors.New("existing draft")
				}
				return write(value)
			}
			id, err := h.c.Send(in)
			if err != nil {
				t.Fatal(err)
			}
			x := h.take("input")
			assertAuthorityBody(t, x, fmt.Sprintf(`{"project":"render-core","conversation":3,"text":" keep  spaces\n","requestId":%q,"whenBusy":"followUp","attachments":[{"id":%q,"name":"capture.png"}]}`,
				"r-"+strings.TrimPrefix(string(id), "w-"), h.pngRef.ID))
			x.reply <- `{"refused":{"code":"bad_request","message":"The input was not accepted."}}`
			h.wait(func() bool {
				p, ok := pendingWrite(h.model.Peek().Outbox, id)
				return ok && p.State == client.WriteRefused && p.Refusal.Code == "bad_request"
			})
			h.readPNG() // the digest named on the input resolves to the uploaded original
			h.outbox()
			h.echo("The input was not accepted.")
			before, err := h.server.Read(local.Outbox)
			if err != nil || !bytes.Contains(before, []byte(want.PNG64)) {
				t.Fatalf("refused outbox did not retain the original PNG on disk: %v", err)
			}

			var unblock func()
			if failure == "outbox save" {
				var path string
				err := filepath.WalkDir(h.profile, func(p string, d fs.DirEntry, err error) error {
					if err == nil && d.Name() == string(local.Outbox) {
						path = p
					}
					return err
				})
				if err != nil || path == "" {
					t.Fatalf("find the real outbox: %v", err)
				}
				saved := path + ".before"
				if err := os.Rename(path, saved); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
				unblock = func() {
					if err := os.Remove(path); err != nil {
						t.Fatal(err)
					}
					if err := os.Rename(saved, path); err != nil {
						t.Fatal(err)
					}
				}
			}
			h.press(ui.KeyEnter)
			h.noWrite()
			if h.a.Route().Kind != RouteHome || h.a.Focus() != FloatRegion || !hasRecoveryState(h, "input", client.WriteRefused) {
				t.Fatal("failed restore/removal navigated or removed the outbox row")
			}
			if unblock != nil {
				h.echo("draft saved")
				if f := h.model.Peek().WriteFailure; f.ID != id || !f.Persistence || f.Message != "could not save the outbox" {
					t.Fatalf("wrong removal failure: %+v", f)
				}
				if load() != want {
					t.Fatal("draft was not saved before the failing removal")
				}
				unblock()
			} else {
				h.echo("current draft")
				if load() != older {
					t.Fatal("the older draft was overwritten")
				}
				if err := write(draft{}); err != nil {
					t.Fatal(err)
				}
			}
			if raw, err := h.server.Read(local.Outbox); err != nil || !bytes.Equal(raw, before) {
				t.Fatalf("failed restore/removal changed the durable outbox: %v", err)
			}
			h.press(ui.KeyEnter)
			h.noWrite()
			if load() != want || len(h.model.Peek().Outbox) != 0 || h.a.Route().Conversation != conv || h.a.Focus() != StageRegion {
				t.Fatal("retry did not complete the local transfer and open the conversation")
			}
			h.c.Close()
			reopened := newAuthorityHarness(t, Route{Kind: RouteHome}, 999, h)
			if len(reopened.model.Peek().Outbox) != 0 || load() != want {
				t.Fatal("removed row or restored draft did not survive reopening the profile")
			}
			t.Logf("server refused the exact follow-up with %s (%d bytes); reopened with the preserved draft and no outbox row", h.pngRef.ID, len(h.pngBytes))
		})
	}
}

func TestConversationRestoreButtonKeepsStartReceipt(t *testing.T) {
	conv := client.ConvRef{Project: "render-core", ID: 3}
	h := newAuthorityHarness(t, Route{Kind: RouteConversation, Conversation: conv}, 999, nil)
	const first = "  original café  \nsecond line\n"
	parent, err := h.c.Send(client.Start{Project: conv.Project, Model: authorityImageModel, Text: first})
	if err != nil {
		t.Fatal(err)
	}
	h.take("create").reply <- `{"result":{"conversation":3}}`
	h.take("input").reply <- `{"refused":{"code":"bad_request","message":"The input was not accepted."}}`
	h.wait(func() bool { return hasRecoveryState(h, "input", client.WriteRefused) })
	before := slices.Clone(h.model.Peek().Outbox)
	if len(before) != 2 || before[0].ID != parent || before[1].State != client.WriteRefused {
		t.Fatalf("expected creation receipt and refused first input: %+v", before)
	}
	h.press(ui.KeyI)
	h.tt.Type("newer native edit")
	if err := h.tt.Click("restore draft"); err != nil {
		t.Fatal(err)
	}
	h.echo("keep or clear the current draft")
	if got := LoadConversationDrafts(h.server.ComposerDraftsFile()).forRef(conv).Peek().Text; got != "newer native edit" || !slices.Equal(h.model.Peek().Outbox, before) {
		t.Fatalf("button replaced the newer edit or consumed its source: %q", got)
	}

	h.press(ui.KeyI)
	h.tt.Key(ui.Cmd, ui.KeyA)
	h.tt.Key(0, ui.KeyBackspace)
	if err := h.tt.Click("restore draft"); err != nil {
		t.Fatal(err)
	}
	h.noWrite()
	if got := LoadConversationDrafts(h.server.ComposerDraftsFile()).forRef(conv).Peek(); got.Text != first || got.Selection.Anchor != len(first) || got.Selection.Head != len(first) {
		t.Fatalf("restored draft changed the text or end selection: %+v", got)
	}
	rows := h.model.Peek().Outbox
	if !slices.Equal(rows, before[:1]) || h.a.Route().Conversation != conv {
		t.Fatalf("restore changed route or consumed the creation receipt: %+v", rows)
	}
	if label, ok := rows[0].StartedDraft(); !ok || label.Conv != conv || label.Text != first {
		t.Fatalf("creation receipt can no longer supply the Start label: %+v", label)
	}
}

func hasRecoveryState(h *authorityHarness, kind, state string) bool {
	return slices.ContainsFunc(h.model.Peek().Outbox, func(p client.Pending) bool { return p.Kind == kind && p.State == state })
}

func (h *authorityHarness) saveFrame(dir, scene string, width float32) {
	h.Helper()
	path := filepath.Join(dir, strconv.Itoa(int(width))+"x800")
	if err := os.MkdirAll(path, 0o755); err != nil {
		h.Fatal(err)
	}
	f, err := os.Create(filepath.Join(path, scene+".png"))
	if err != nil {
		h.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, h.tt.Image()); err != nil {
		h.Fatal(err)
	}
}
