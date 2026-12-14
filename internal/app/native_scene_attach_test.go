package app

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/internal/attachfiles"
)

func nativeAttachmentFolder(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), ".hidden-ancestor", "export-review")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	for n := 1; n <= 24; n++ {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("record-%02d.ndjson", n)), []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// Supply the picker result at the device boundary, not a prebuilt row list.
// The production dialog scans this actual folder above the mounted workspace.
// Testers cannot drive the block in the OS Open panel.
func (s *nativeScene) mountAttachmentCapture(path string) {
	ctx := ui.Current()
	open := mountAttachmentReview(func(kind attachfiles.Kind) (string, error) {
		if kind != attachfiles.Folder {
			return "", fmt.Errorf("expected folder picker, got %v", kind)
		}
		return path, nil
	})
	s.openAttachmentReview = func() {
		ctx.Post(func() {
			open(attachfiles.Folder, func([]attachfiles.Snapshot) error {
				s.t.Error("file selection copied files without confirmation")
				return nil
			})
		})
	}
}

func (s *nativeScene) attachmentReview() {
	s.start()
	s.openAttachmentReview()
	// The scanner is a real filesystem worker. Advance the UI timer, but
	// give the worker a bounded wall-clock opportunity to post its result.
	deadline := time.Now().Add(2 * time.Second)
	for !s.tt.HasExactText("Selected 24 of 24 files · 72 B") {
		if time.Now().After(deadline) {
			s.t.Fatalf("native review did not scan files under hidden ancestor: %q", s.tt.Texts())
		}
		s.tt.Advance(5 * time.Millisecond)
		time.Sleep(time.Millisecond)
	}
	if r, ok := s.tt.AccessByRole(ui.RoleListItem, "record-11.ndjson"); !ok || r.Offscreen || r.Bounds.H <= 0 {
		s.t.Errorf("row 11 was not reachable in the first viewport: %+v", r)
	}
	if panel, ok := s.tt.AccessByRole(ui.RoleDialog, "Review attachments"); !ok || panel.Bounds.H < 700 {
		s.t.Errorf("attachment review did not use the full window height: %+v", panel)
	}
	for _, label := range []string{"Clear selection", "Select all"} {
		if err := s.tt.Click(label); err != nil {
			s.t.Fatal(err)
		}
		if label == "Clear selection" {
			s.texts("Selected 0 of 24 files · 0 B")
		}
	}
	s.texts("Selected 24 of 24 files · 72 B", "Attach selected", "Cancel")
}
