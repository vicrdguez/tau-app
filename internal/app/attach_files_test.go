package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"tau/internal/attachfiles"
)

func TestAttachFilesReview(t *testing.T) {
	root := attachTestDir(t)
	for i := 1; i <= 30; i++ {
		attachTestWrite(t, filepath.Join(root, fmt.Sprintf("file-%02d.txt", i)), strings.Repeat("x", i))
	}
	rows, err := attachfiles.Scan(root, attachfiles.Folder)
	if err != nil {
		t.Fatal(err)
	}
	var submitted [][]attachfiles.Candidate
	cancels := 0
	window := ui.NewTester(func() {
		mountAttachFilesBody(rows, func(rows []attachfiles.Candidate) { submitted = append(submitted, rows) }, func() { cancels++ }, func() bool { return false }, true)
	}, 560, 440)
	defer window.Close()

	clickAttach(t, window, "file-09.txt")
	wantAttachText(t, window, "Selected 1 of 30 files · 9 B")
	r, ok := window.Find("file-02.txt")
	if !ok {
		t.Fatal("second row not shown")
	}
	window.Press(r.Center(), ui.Cmd)
	window.Release(r.Center())
	wantAttachText(t, window, "Selected 2 of 30 files · 11 B")
	window.Press(r.Center(), ui.Cmd)
	window.Release(r.Center())
	wantAttachText(t, window, "Selected 1 of 30 files · 9 B")

	clickAttach(t, window, "Select all")
	wantAttachText(t, window, "Selected 30 of 30 files · 465 B")
	clickAttach(t, window, "Clear selection")
	wantAttachText(t, window, "Selected 0 of 30 files · 0 B")
	_ = window.Click("Attach selected") // The button may not be a click target when disabled.
	if len(submitted) != 0 {
		t.Fatal("an empty selection was submitted")
	}

	if err := window.Focus("Files to attach"); err != nil {
		t.Fatal(err)
	}
	window.Key(ui.Cmd, ui.KeyA)
	wantAttachText(t, window, "Selected 30 of 30 files · 465 B")
	window.Key(0, ui.KeyEnd)
	wantAttachText(t, window, "Selected 1 of 30 files · 30 B")
	window.Key(ui.Shift, ui.KeyUp)
	wantAttachText(t, window, "Selected 2 of 30 files · 59 B")
	if len(submitted) != 0 || cancels != 0 {
		t.Fatal("reviewing or selecting files invoked a callback")
	}

	// The callback is a selection intent, not a capture or a host submission.
	// If it includes any unselected row, this removed file makes capture fail.
	if err := os.Remove(filepath.Join(root, "file-01.txt")); err != nil {
		t.Fatal(err)
	}
	clickAttach(t, window, "Attach selected")
	if len(submitted) != 1 || cancels != 0 {
		t.Fatalf("got %d submissions and %d cancellations", len(submitted), cancels)
	}
	files, err := attachfiles.Capture(submitted[0])
	if err != nil {
		t.Fatal(err)
	}
	want := []attachfiles.Snapshot{
		{Name: "file-29.txt", Bytes: strings.Repeat("x", 29)},
		{Name: "file-30.txt", Bytes: strings.Repeat("x", 30)},
	}
	if !slices.Equal(files, want) {
		t.Fatalf("captured %#v, want %#v", files, want)
	}
}

func TestAttachFilesFS4ReviewEscapesNames(t *testing.T) {
	const (
		name  = "folder/`draft`\u202egnp\u202c\u200b.txt"
		label = "folder/`draft`U+202EgnpU+202CU+200B.txt"
		data  = "original\x00\xff"
	)
	root := attachTestDir(t)
	path := filepath.Join(root, name)
	attachTestWrite(t, path, data)
	rows, err := attachfiles.Scan(root, attachfiles.Folder)
	if err != nil {
		t.Fatal(err)
	}

	var selected []attachfiles.Candidate
	window := ui.NewTester(func() {
		mountAttachFilesBody(rows, func(rows []attachfiles.Candidate) { selected = rows }, func() {}, func() bool { return false }, true)
	}, 560, 440)
	defer window.Close()

	texts := window.Texts()
	if !slices.Contains(texts, label) || strings.ContainsAny(strings.Join(texts, ""), "\u202e\u202c\u200b") {
		t.Errorf("review should show %q without invisible characters: %q", label, texts)
	}
	if row, ok := window.AccessByRole(ui.RoleListItem, ""); !ok || row.Name != label {
		t.Errorf("screen reader row should be named %q, got %q (found: %t)", label, row.Name, ok)
	}

	clickAttach(t, window, "Attach selected")
	got, err := attachfiles.Capture(selected)
	if err != nil {
		t.Fatal(err)
	}
	attachTestWrite(t, path, "edited")
	want := []attachfiles.Snapshot{{Name: name, Bytes: data}}
	if !slices.Equal(got, want) {
		t.Fatalf("captured %#v, want %#v", got, want)
	}
}

func TestAttachFilesCancel(t *testing.T) {
	root := attachTestDir(t)
	path := filepath.Join(root, "file.txt")
	attachTestWrite(t, path, "hello")
	rows, err := attachfiles.Scan(path, attachfiles.File)
	if err != nil {
		t.Fatal(err)
	}
	for _, keyboard := range []bool{false, true} {
		submits, cancels := 0, 0
		window := ui.NewTester(func() {
			mountAttachFilesBody(rows, func([]attachfiles.Candidate) { submits++ }, func() { cancels++ }, func() bool { return false }, true)
		}, 560, 440)
		defer window.Close()
		wantAttachText(t, window, "Selected 1 of 1 files · 5 B")
		if keyboard {
			window.Key(0, ui.KeyEscape)
		} else {
			clickAttach(t, window, "Cancel")
		}
		if submits != 0 || cancels != 1 {
			t.Errorf("keyboard=%v: got %d submissions and %d cancellations", keyboard, submits, cancels)
		}
	}
}

func TestAttachFilesReviewLimits(t *testing.T) {
	for _, tc := range []struct {
		name      string
		fileCount int
		large     bool
	}{
		{name: "file count", fileCount: 129},
		{name: "total bytes", fileCount: 2, large: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := attachTestDir(t)
			for i := range tc.fileCount {
				path := filepath.Join(root, fmt.Sprintf("file-%03d", i))
				if tc.large && i == 1 {
					attachTestSized(t, path, 16<<20)
				} else {
					attachTestWrite(t, path, "x")
				}
			}
			rows, err := attachfiles.Scan(root, attachfiles.Folder)
			if err != nil {
				t.Fatal(err)
			}
			submits := 0
			window := ui.NewTester(func() {
				mountAttachFilesBody(rows, func([]attachfiles.Candidate) { submits++ }, func() {}, func() bool { return false }, true)
			}, 560, 440)
			defer window.Close()
			if tc.fileCount > 128 {
				wantAttachText(t, window, "Selected 0 of 129 files · 0 B")
			}
			clickAttach(t, window, "Clear selection") // No-op if already empty.
			clickAttach(t, window, "Select all")
			wantAttachText(t, window, "Select up to 128 files and 16 MiB.")
			_ = window.Click("Attach selected")
			if submits != 0 {
				t.Fatal("an over-limit selection was submitted")
			}
			clickAttach(t, window, "file-000")
			wantAttachText(t, window, fmt.Sprintf("Selected 1 of %d files · 1 B", tc.fileCount))
			clickAttach(t, window, "Attach selected")
			if submits != 1 {
				t.Fatalf("narrowed selection got %d submissions", submits)
			}
		})
	}
}

func clickAttach(t *testing.T, window *ui.Tester, label string) {
	t.Helper()
	if err := window.Click(label); err != nil {
		t.Fatal(err)
	}
}

func wantAttachText(t *testing.T, window *ui.Tester, text string) {
	t.Helper()
	if _, ok := window.Find(text); !ok {
		t.Fatalf("missing %q: %q", text, window.Texts())
	}
}
