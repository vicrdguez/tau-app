package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/internal/attachfiles"
)

func TestAttachmentChooserReview(t *testing.T) {
	root := filepath.Join(attachTestDir(t), ".outside", "picked")
	for i := range 30 {
		attachTestWrite(t, filepath.Join(root, fmt.Sprintf("nested/file-%02d.txt", i)), fmt.Sprint(i))
	}
	for i, variant := range []Variant{Ember, EmberLight, EmberSoft} {
		t.Run(fmt.Sprint(variant), func(t *testing.T) {
			var captured []attachfiles.Snapshot
			which := make(chan attachfiles.Kind, 1)
			reject := true
			w := ui.NewTester(func() {
				ui.Current().SetTheme(variant.UITheme())
				picker := mountAttachmentReview(func(kind attachfiles.Kind) (string, error) {
					which <- kind
					return root, nil
				})
				ui.Button("Attach folder").OnClick(func() {
					picker(attachfiles.Folder, func(files []attachfiles.Snapshot) error {
						if reject {
							reject = false
							return errors.New("The draft already uses 16 MiB")
						}
						captured = files
						return nil
					})
				})
			}, []float32{580, 900, 1440}[i], 680)
			defer w.Close()
			clickAttach(t, w, "Attach folder")
			waitAttachmentText(t, w, "Selected 30 of 30 files · 50 B")
			if <-which != attachfiles.Folder || len(captured) != 0 {
				t.Fatal("opening review copied files or chose the wrong native dialog mode")
			}
			if !w.Focused("Close attachment review") {
				t.Fatal("scanning moved focus")
			}
			clickAttach(t, w, "Clear selection")
			clickAttach(t, w, "Select all")
			// The real review must have enough height to reach more than a
			// five-row page at each width, including the narrow window.
			clickAttach(t, w, "nested/file-11.txt")
			r, ok := w.Find("nested/file-13.txt")
			if !ok {
				t.Fatal("thirteenth row not in the viewport")
			}
			w.Press(r.Center(), ui.Cmd)
			w.Release(r.Center())
			wantAttachText(t, w, "Selected 2 of 30 files · 4 B")
			clickAttach(t, w, "Attach selected")
			waitAttachmentText(t, w, "The draft already uses 16 MiB")
			wantAttachText(t, w, "Selected 2 of 30 files · 4 B")
			clickAttach(t, w, "Attach selected")
			waitAttachmentText(t, w, "Copied to this draft.")
			want := []attachfiles.Snapshot{{Name: "nested/file-11.txt", Bytes: "11"}, {Name: "nested/file-13.txt", Bytes: "13"}}
			attachTestWrite(t, filepath.Join(root, want[0].Name), "changed")
			if err := os.Remove(filepath.Join(root, want[1].Name)); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(captured, want) {
				t.Fatalf("copied %+v, want %+v", captured, want)
			}
			for _, f := range want {
				attachTestWrite(t, filepath.Join(root, f.Name), f.Bytes)
			}
			clickAttach(t, w, "Close attachment review")
			if !w.Focused("Attach folder") {
				t.Fatal("review didn't return focus to its opener")
			}
		})
	}
}

func TestAttachmentChooserReopensSelectionAfterCaptureFailure(t *testing.T) {
	root := attachTestDir(t)
	attachTestWrite(t, filepath.Join(root, "first.txt"), "a")
	path := filepath.Join(root, "nested", "second.txt")
	attachTestWrite(t, path, "b")

	var accepted [][]attachfiles.Snapshot
	w := ui.NewTester(func() {
		review := mountAttachmentReview(func(attachfiles.Kind) (string, error) { return root, nil })
		ui.Button("Attach folder").OnClick(func() {
			review(attachfiles.Folder, func(files []attachfiles.Snapshot) error {
				accepted = append(accepted, files)
				return nil
			})
		})
	}, 700, 620)
	defer w.Close()
	clickAttach(t, w, "Attach folder")
	waitAttachmentText(t, w, "Selected 2 of 2 files · 2 B")

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	clickAttach(t, w, "Attach selected")
	waitAttachmentText(t, w, `"nested/second.txt": no such file or directory`)
	if len(accepted) != 0 {
		t.Fatalf("capture failure reached the draft: %+v", accepted)
	}
	wantAttachText(t, w, "Selected 2 of 2 files · 2 B")

	// Review is a metadata preview, not a claim on the original file.
	attachTestWrite(t, path, "replacement")
	clickAttach(t, w, "Attach selected")
	waitAttachmentText(t, w, "Copied to this draft.")
	want := []attachfiles.Snapshot{
		{Name: "first.txt", Bytes: "a"},
		{Name: "nested/second.txt", Bytes: "replacement"},
	}
	if len(accepted) != 1 || !slices.Equal(accepted[0], want) {
		t.Fatalf("retry accepted %+v, want exactly one batch %+v", accepted, want)
	}
}

func TestAttachmentChooserCancelBeforeScanReturns(t *testing.T) {
	pick := make(chan string)
	path := filepath.Join(attachTestDir(t), "one.txt")
	attachTestWrite(t, path, "x")
	w := ui.NewTester(func() {
		review := mountAttachmentReview(func(kind attachfiles.Kind) (string, error) {
			if kind != attachfiles.File {
				return "", errors.New("expected the file chooser")
			}
			return <-pick, nil
		})
		ui.Button("Attach file").OnClick(func() {
			review(attachfiles.File, func([]attachfiles.Snapshot) error {
				t.Error("copied bytes after cancellation")
				return nil
			})
		})
	}, 700, 620)
	defer w.Close()
	clickAttach(t, w, "Attach file")
	w.Key(0, ui.KeyEscape)
	pick <- path
	clickAttach(t, w, "Attach file")
	pick <- ""
	// A cancelled native chooser is not a file or a scan failure.
	waitAttachmentText(t, w, "No file selected.")
	if !w.Focused("Close attachment review") {
		t.Fatal("a late result stole focus")
	}
}

func waitAttachmentText(t *testing.T, w *ui.Tester, s string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !slices.Contains(w.Texts(), s) && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
		w.Advance(time.Millisecond)
	}
	wantAttachText(t, w, s)
}
