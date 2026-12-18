package app

import (
	"bytes"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/local"
)

const branchRootName = "Export the event log"

var (
	branchWorker = treeConv("alpha", 9)
	branchOwner  = treeConv("alpha", 8)
)

const branchWorkspace = `{"sidebarVisible":true,"groups":[
  {"project":"alpha","items":[{"kind":"conversation","id":9},{"kind":"decision","id":"w1:7:design#2"},{"kind":"conversation","id":8}]},
  {"project":"beta","items":[{"kind":"project"}]}
]}`

func branchModel() *ui.Store[client.Model] {
	m := foldModel().Peek()
	m.Conversations = []client.ConvRow{
		polled("alpha", 7, 0, branchRootName, client.Running),
		polled("alpha", 8, 7, "Coordinator", client.Failed),
		polled("alpha", 9, 8, "Worker with a needle", client.Running),
		polled("alpha", 10, 7, "Unopened sibling", client.Running),
	}
	return ui.NewStore(m)
}

func sidebarOpenButton(t *testing.T, tt *ui.Tester, name string) ui.AccessInfo {
	t.Helper()
	b, ok := tt.AccessByRole(ui.RoleButton, name)
	if !ok || b.Disabled || !b.Focusable {
		t.Fatalf("want open button %q, got %+v (present=%t)", name, b, ok)
	}
	return b
}

// Regression cases: a folded child leaks into commands, a context stop acts
// like an item, replacing a poll breaks existing controls, or closing and
// cycling use the projected order instead of the real items and draft.
func TestSidebarBranchCommands(t *testing.T) {
	server := workspaceServer(t, branchWorkspace)
	draft := []byte(`{"kept":"worker draft"}`)
	if err := server.Write(local.ComposerDrafts, draft); err != nil {
		t.Fatal(err)
	}
	m := branchModel()
	hidden := ui.NewSignal(false)
	peek := func(_ *App, read func() PlacePeek) { ui.Text(func() string { return "Peek: " + read().Title }) }
	tt, a, w := workspaceTest(t, 1280, server, branchWorker, m, WorkspaceOptions{
		Peek: peek, FailureHidden: func(_ *App, target Target) bool { return hidden.Get() && target.Conv == branchOwner.Conversation },
	}, nil)
	press := func(s string) { coveragePress(t, tt, s) }
	root := defaultTarget(workA)
	alpha := groupHeading("alpha")
	at := func(want Target) { t.Helper(); foldAt(t, a, want, branchWorker) }
	const rootLabel = branchRootName + " #7"
	const workerLabel = "Worker with a needle #9"
	press("<C-h>")
	at(root)
	if tt.HasText("Unopened sibling") || tt.HasText(workerLabel) || sidebarOpenButton(t, tt, rootLabel).Description != "failed, running" {
		t.Fatalf("folded branch lost aggregate marks or drew hidden rows: %q", tt.Texts())
	}
	hidden.Set(true)
	tt.Frame()
	if b := sidebarOpenButton(t, tt, rootLabel); b.Description != "running" {
		t.Fatalf("hidden failure still contributes to the folded parent: %+v", b)
	}
	press("xK")
	at(root)
	if !tt.HasExactText("No item to peek") || !slices.Equal(w.itemRoutes(), []Route{branchWorker, workD, branchOwner, {Kind: RouteProject, Project: "beta"}}) {
		t.Fatal("a context anchor was treated as a real open item")
	}
	press("/")
	tt.Type("needle")
	press("<CR>")
	at(root)
	if !tt.HasExactText("No matching rows.") {
		t.Fatal("search included a folded child")
	}
	press("za")
	at(root)
	sidebarOpenButton(t, tt, workerLabel)
	press("j")
	at(defaultTarget(branchWorker))
	press("za") // child folds its anchor, not Alpha
	at(root)
	foldHeading(t, tt, "alpha", true)
	press("]g")
	at(groupHeading("beta"))
	press("[g")
	at(alpha)
	press("j")
	at(root)
	press("l") // context link opens the original, without expanding
	if a.Route() != workA || a.Focus() != StageRegion || tt.HasText(workerLabel) {
		t.Fatal("l did not open the folded root name without expanding")
	}
	press("<C-h>K")
	if a.Focus() != FloatRegion || !tt.HasExactText("Peek: "+branchRootName) {
		t.Fatal("opening the original didn't make it a Peek item")
	}
	press("<Esc>x")
	if a.Route().Kind != RouteProject || a.Route().Project != "beta" || slices.Contains(w.itemRoutes(), workA) || !slices.Contains(w.itemRoutes(), branchWorker) {
		t.Fatal("closing the real root closed its descendants or changed the actual cycle order")
	}
	sidebarOpenButton(t, tt, rootLabel)
	press("]b")
	if a.Route() != branchWorker {
		t.Fatal("cycle skipped a folded actual child")
	}
	press("<C-h>")
	at(root)
	// A live poll can split and regroup rows without remounting the original.
	w.Track(workA)
	m.Update(func(m *client.Model) {
		m.Conversations = []client.ConvRow{
			polled("alpha", 7, 0, "Renamed original", client.Idle),
			polled("alpha", 8, 0, "Independent coordinator", client.Failed),
			polled("alpha", 9, 0, "Independent worker", client.Running),
		}
	})
	tt.Frame()
	at(root)
	sidebarOpenButton(t, tt, "Renamed original #7")
	if _, ok := tt.AccessByRole(ui.RoleButton, "Open items for Renamed original #7"); ok {
		t.Fatal("a still-mounted leaf kept its old disclosure")
	}
	press("<C-l><C-h>")
	at(defaultTarget(branchWorker))
	m.Update(func(m *client.Model) { m.Conversations = branchModel().Peek().Conversations })
	tt.Frame()
	at(root) // owner metadata hid the cursor; don't jump the stage
	if _, ok := tt.AccessByRole(ui.RoleButton, "Open items for "+rootLabel); !ok {
		t.Fatal("a still-mounted root did not regain its disclosure")
	}
	if got, err := server.Read(local.ComposerDrafts); err != nil || !bytes.Equal(got, draft) {
		t.Fatalf("fold, close, and cycle changed draft: %q (%v)", got, err)
	}
}

// Raster evidence complements the accessible label: a driver can read the
// full name even when the renderer crops every glyph after its first line.
func TestSidebarBranchNative(t *testing.T) {
	if os.Getenv("TAU_ASSETS") == "" && *nativeEvidence == "" {
		t.Skip("native Sidebar geometry requires packaged TAU_ASSETS")
	}
	if err := validateNativeOutput(); err != nil {
		t.Fatal(err)
	}
	if err := RegisterFonts(); err != nil {
		t.Fatal(err)
	}
	const long = "The original event log is already visible from the main view, but we should preserve the `distribution notes` \u202e after folding"
	const plain = "The original event log is already visible from the main view, but we should preserve the distribution notes U+202E after folding"
	word := strings.Repeat("WRAP", 24) + "TAIL"
	const lastTitle = "Check polling on each client after the device reconnects"
	for _, width := range []int{216, 248} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			m := branchModel()
			m.Update(func(m *client.Model) {
				m.Conversations = slices.Clone(m.Conversations)
				m.Conversations[0].Name = long
				m.Conversations[2].Name = word
				m.Conversations[1].Name = lastTitle
			})
			const expanded = `{"sidebarVisible":true,"sidebarWidth":%d,"groups":[{"project":"alpha","items":[{"kind":"conversation","id":9},{"kind":"conversation","id":8},{"kind":"conversation","id":7},{"kind":"decision","id":"w1:7:design#2"}]},{"project":"beta","items":[{"kind":"project"}]}]}`
			server := workspaceServer(t, fmt.Sprintf(expanded, width))
			tt, a, _ := workspaceTest(t, 1280, server, branchWorker, m, WorkspaceOptions{}, nil, func(o *ShellOptions) { o.Variant = Ink })
			tt.Resize(1280, 960)
			capture := func(name string) {
				t.Helper()
				if *nativeEvidence != "" {
					if err := writeNativePNG(filepath.Join(*nativeEvidence, "sidebar-branch", fmt.Sprintf("%d-%s.png", width, name)), tt.Image()); err != nil {
						t.Fatal(err)
					}
				}
			}
			root := sidebarOpenButton(t, tt, plain+" #7")
			serverBox := sidebarOpenButton(t, tt, "Server").Bounds
			if root.Bounds.H <= 56 || root.Bounds.X != 56 || root.Bounds.X+root.Bounds.W > float32(width) {
				t.Fatalf("long plain title didn't wrap inside sidebar: %+v", root)
			}
			capture("folded-current")
			chevron := foldHeading(t, tt, plain+" #7", false)
			tt.ClickAt(chevron.Center())
			foldHeading(t, tt, plain+" #7", true)
			child := sidebarOpenButton(t, tt, word+" #9").Bounds
			last := sidebarOpenButton(t, tt, lastTitle+" #8").Bounds
			if child.H <= 56 || child.X != 69 || child.X+child.W > float32(width) || last.H <= 28 || last.Y < child.Y+child.H || a.Route() != branchWorker {
				t.Fatalf("unbroken child did not wrap and indent: root=%v child=%v last=%v stage=%v", root.Bounds, child, last, a.Route())
			}
			img := tt.Image()
			idLine := image.Rect(int(child.X), int(child.Y+child.H)-22, int(child.X+child.W), int(child.Y+child.H)-3)
			if markdownInk(img, idLine, Ink, "fg.muted") < 6 {
				t.Fatal("no trailing ID ink on the last wrapped line")
			}
			x := int(chevron.Center().X)
			painted := func(y int) bool {
				return markdownInk(img, image.Rect(x-1, y, x+2, y+1), Ink, "border.hairline") != 0
			}
			if !painted(int(child.Y+child.H)-3) || !painted(int(last.Y)+8) || painted(int(last.Y)+20) {
				t.Fatal("child guide did not span the wrapped row and end at the last first-line center")
			}
			if got := sidebarOpenButton(t, tt, "Server").Bounds; got != serverBox {
				t.Fatalf("wrapping moved the non-scrolling Server row: %v -> %v", serverBox, got)
			}
			capture("expanded-child-current")
			press := func(seq string) { coveragePress(t, tt, seq) }
			press("<C-h>gs")
			typeHint(tt, hintAt(t, tt, a, word+" #9"))
			foldAt(t, a, defaultTarget(branchWorker), branchWorker)
			press("]g[g")
			foldAt(t, a, groupHeading("alpha"), branchWorker)
			capture("selected-project")
			press("<C-l>")
			name := sidebarOpenButton(t, tt, "alpha").Bounds
			before := tt.Image()
			tt.MoveTo(ui.Point{X: name.X + 4, Y: name.Center().Y})
			after := tt.Image()
			if bytes.Equal(before.Pix, after.Pix) {
				t.Fatal("hovering the project name did not paint an underline")
			}
			capture("project-hover")
			a.SetVariant(Paper)
			tt.Frame()
			if got := sidebarOpenButton(t, tt, word+" #9").Bounds; got != child {
				t.Fatalf("palette changed wrapped geometry: %v -> %v", child, got)
			}
			capture("paper")
			tt.ClickAt(foldHeading(t, tt, "alpha", true).Center())
			tt.ClickAt(name.Center())
			if a.Route() != (Route{Kind: RouteProject, Project: "alpha"}) || a.Focus() != StageRegion {
				t.Fatal("clicking the folded project name did not open the project")
			}
			foldHeading(t, tt, "alpha", false)
			// A refusal and restart must keep the long literal last name.
			m.Update(func(m *client.Model) {
				m.Open = []client.Conv{{Ref: workA.Conversation, StreamRefusal: client.Refusal{Code: "unknown_conversation"}}}
			})
			tt.Frame()
			tt.Close()
			tt, _, _ = workspaceTest(t, 1280, server, Route{Kind: RouteHome}, m, WorkspaceOptions{}, nil)
			tt.Resize(1280, 960)
			tt.ClickAt(foldHeading(t, tt, "alpha", false).Center())
			if b := sidebarOpenButton(t, tt, plain+" #7"); b.Description != "gone from the server" || b.Bounds.H <= 56 {
				t.Fatalf("restored title was cropped or lost its gone state: %+v", b)
			}
			sidebarOpenButton(t, tt, word+" #9") // branch expansion survived restart
		})
	}
}
