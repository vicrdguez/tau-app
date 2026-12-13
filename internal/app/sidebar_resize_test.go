package app

import (
	"bytes"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/internal/client"
	"tau/internal/local"
)

func requireResizeLayout(t *testing.T, tt *ui.Tester, sidebar, stageX, stageWidth float32) {
	t.Helper()
	if side, ok := tt.AccessByRole(ui.RoleGroup, "Sidebar"); ok != (sidebar > 0) || ok && (side.Bounds.X != 0 || side.Bounds.W != sidebar) {
		t.Fatalf("sidebar width want %g: %+v (present: %t)", sidebar, side.Bounds, ok)
	}
	if stage, ok := tt.AccessByRole(ui.RoleRegion, "Stage"); !ok || stage.Bounds.X != stageX || stage.Bounds.W != stageWidth {
		t.Fatalf("stage want x=%g width=%g: %+v (present: %t)", stageX, stageWidth, stage.Bounds, ok)
	}
}

func TestSidebarResizeCaptureKeepsEditor(t *testing.T) {
	if *nativeEvidence != "" {
		if err := validateNativeOutput(); err != nil {
			t.Fatal(err)
		}
		if err := RegisterFonts(); err != nil {
			t.Fatal(err)
		}
	}
	a, tt := coverageWorkspace(t, 1512, nil)
	a.SetReduceMotion(false)
	tt.Frame()
	const editor = "What do you want to work on?"
	tt.Type("A draft in the focused editor")
	requireResizeLayout(t, tt, 248, 248, 1264)

	edge := ui.Point{X: 246, Y: 60}
	far := ui.Point{X: 446, Y: 790} // beyond the old edge AND below the handle
	tt.MoveTo(edge)
	if tt.Cursor() != style.CursorResizeEW {
		t.Errorf("sidebar edge cursor = %v, want resize EW", tt.Cursor())
	}
	if grip, ok := tt.AccessByRole(ui.RoleSplitter, "Resize sidebar"); !ok || grip.Disabled || !grip.Vertical || grip.Now != 248 {
		t.Errorf("resize edge's accessible role, name, orientation and width: %+v", grip)
	}

	tt.PressButton(edge, 1, 1)
	tt.MoveTo(far)
	tt.ReleaseButton(far, 1)
	requireResizeLayout(t, tt, 248, 248, 1264)

	tt.PressButton(edge, 0, 1)
	tt.MoveTo(far)
	requireResizeLayout(t, tt, 448, 448, 1064) // same frame, with motion on, before release
	if tt.Cursor() != style.CursorResizeEW || !tt.Focused(editor) || a.Focus() != StageRegion || a.Route().Kind != RouteStart {
		t.Fatal("captured drag lost the cursor, native editor focus or stage route")
	}
	if *nativeEvidence != "" {
		if err := writeNativePNG(filepath.Join(*nativeEvidence, "sidebar-resize-docked-drag.png"), tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
	tt.ReleaseButton(far, 0)
	tt.MoveTo(ui.Point{X: 1300, Y: 790})
	if tt.Cursor() == style.CursorResizeEW || !tt.Focused(editor) {
		t.Fatal("release did not leave capture and retain editor focus")
	}
	tt.Type(" stays intact")
	if f, ok := tt.AccessByRole(ui.RoleTextField, editor); !ok || f.Value != "A draft in the focused editor stays intact" {
		t.Fatalf("draft or native insertion point lost: %+v", f)
	}
	coveragePress(t, tt, "<Esc>-+")
	requireResizeLayout(t, tt, 448, 448, 1064) // stage keys do not resize
	coveragePress(t, tt, "<C-h>-")
	requireResizeLayout(t, tt, 432, 432, 1080)
	coveragePress(t, tt, "+")
	requireResizeLayout(t, tt, 448, 448, 1064)
	coveragePress(t, tt, "<leader>hk")
	tt.Type("sidebar")
	if !tt.HasText("narrow sidebar") || !tt.HasText("widen sidebar") {
		t.Fatalf("sidebar shortcuts missing from Keys help: %q", tt.Texts())
	}
}

func TestSidebarResizeWorkspaceRestart(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "profile")
	t.Setenv("TAU_TOKEN_DIR", filepath.Join(root, "tokens"))
	open := func() local.Profile {
		t.Helper()
		p, err := local.Open(dir, nil)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	server, err := open().Remember("https://example.test", "resize-test", "test-token")
	if err != nil {
		t.Fatal(err)
	}
	const legacy = `{"sidebarVisible":true,"detailsVisible":true,"groups":[{"project":"alpha","items":[{"kind":"conversation","id":7,"label":"Retained Alpha"}]}]}`
	if err := server.Write(local.Workspace, []byte(legacy)); err != nil {
		t.Fatal(err)
	}
	mount := func(server local.Server, width float32) (*ui.Tester, *App) {
		t.Helper()
		tt, a, w := workspaceTest(t, width, server, Route{Kind: RouteHome}, ui.NewStore(client.Model{}), WorkspaceOptions{}, nil)
		if !w.DetailsVisible() || !tt.HasText("Retained Alpha") {
			t.Fatal("workspace resize discarded other workspace fields")
		}
		return tt, a
	}
	read := func() []byte {
		t.Helper()
		b, err := server.Read(local.Workspace)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	tt, _ := mount(server, 1512)
	requireResizeLayout(t, tt, 248, 248, 1264)
	edge, far := ui.Point{X: 246, Y: 60}, ui.Point{X: 700, Y: 60}
	tt.PressButton(edge, 0, 1)
	tt.MoveTo(far)
	requireResizeLayout(t, tt, 480, 480, 1032)
	if string(read()) != legacy {
		t.Fatal("pointer move wrote to the workspace before release")
	}
	tt.CancelPress()
	requireResizeLayout(t, tt, 248, 248, 1264)
	if string(read()) != legacy {
		t.Fatal("cancel wrote to the workspace")
	}
	tt.PressButton(edge, 0, 1)
	tt.ReleaseButton(far, 0)
	requireResizeLayout(t, tt, 480, 480, 1032)
	if string(read()) == legacy {
		t.Fatal("completed drag did not save to disk")
	}

	tt.Close()
	// Mount a fresh workspace from a reopened disk profile at the dock limit.
	reopened, ok, err := open().Current()
	if err != nil || !ok {
		t.Fatalf("reopen profile: ok=%t, err=%v", ok, err)
	}
	tt, a := mount(reopened, 1000)
	requireResizeLayout(t, tt, 248, 248, 752)
	before := read()
	coveragePress(t, tt, "<C-h>+")
	if !bytes.Equal(before, read()) {
		t.Fatal("grow at the dock limit overwrote the preferred width")
	}
	coveragePress(t, tt, "q")
	tt.Resize(720, 600)
	requireResizeLayout(t, tt, 0, 0, 720)
	if _, ok := tt.AccessByRole(ui.RoleSplitter, "Resize sidebar"); ok {
		t.Fatal("hidden sidebar has an accessible resize handle")
	}
	coveragePress(t, tt, "<leader>tb")
	requireResizeLayout(t, tt, 360, 0, 720)
	if a.Focus() != SidebarRegion {
		t.Fatal("narrow toggle must focus the overlay")
	}
	tt.Resize(1512, 600)
	requireResizeLayout(t, tt, 480, 480, 1032)
	coveragePress(t, tt, "<leader>tb")
	requireResizeLayout(t, tt, 0, 0, 1512)
	coveragePress(t, tt, "<C-h>") // hidden by choice on a wide window is also an overlay
	requireResizeLayout(t, tt, 480, 0, 1512)
	edge = ui.Point{X: 478, Y: 60}
	far.X = 10
	tt.PressButton(edge, 0, 1)
	tt.MoveTo(far)
	requireResizeLayout(t, tt, 216, 0, 1512)
	tt.ReleaseButton(far, 0)
	coveragePress(t, tt, "q<leader>tb")
	requireResizeLayout(t, tt, 216, 216, 1296)
	coveragePress(t, tt, "<C-h>-+")
	requireResizeLayout(t, tt, 232, 232, 1280)
	tt.Close()
	final, _ := mount(reopened, 1512)
	requireResizeLayout(t, final, 232, 232, 1280)
}

func TestSidebarResizePeekAndModalInterruption(t *testing.T) {
	tt, a, _, _ := peekTester(t, design.Fixture, client.DemoNormal, 1280, Route{Kind: RouteHome}, nil)
	tt.Advance(360 * time.Millisecond)
	basis := "2,335 characters"
	if r, ok := tt.Find(basis); !ok || r.X < 840 {
		t.Fatalf("expected the initial wide-stage peek rail, got %+v", r)
	}
	edge, far := ui.Point{X: 246, Y: 60}, ui.Point{X: 346, Y: 60}
	tt.PressButton(edge, 0, 1)
	tt.MoveTo(far)
	requireResizeLayout(t, tt, 348, 348, 932)
	if tt.HasExactText(basis) {
		t.Fatal("peek rail remained visible after the stage narrowed")
	}
	tt.ReleaseButton(far, 0)
	coveragePress(t, tt, "K")
	tt.Advance(360 * time.Millisecond)
	if r, ok := tt.Find(basis); !ok || r.Y < 480 || a.Focus() != FloatRegion {
		t.Fatalf("expected a narrow-stage peek float, got %+v", r)
	}
	edge, far = far, ui.Point{X: 400, Y: 60}
	if grip, ok := tt.AccessByRole(ui.RoleSplitter, "Resize sidebar"); ok && !grip.Disabled {
		t.Fatal("resize handle is enabled behind the modal")
	}
	tt.PressButton(edge, 0, 1)
	tt.ReleaseButton(far, 0)
	coveragePress(t, tt, "+")
	requireResizeLayout(t, tt, 348, 348, 932)
	coveragePress(t, tt, "<Esc>")

	tt.PressButton(edge, 0, 1)
	tt.MoveTo(far)
	requireResizeLayout(t, tt, 402, 402, 878)
	coveragePress(t, tt, "K") // the modal opens during capture
	requireResizeLayout(t, tt, 348, 348, 932)
	tt.ReleaseButton(far, 0)
	coveragePress(t, tt, "<Esc>")
	requireResizeLayout(t, tt, 348, 348, 932)
}
