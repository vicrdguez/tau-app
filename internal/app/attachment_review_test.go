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
)

func TestAttachmentChooserReview(t *testing.T) {
	root := filepath.Join(attachTestDir(t), ".outside", "picked")
	for i := range 30 {
		attachTestWrite(t, filepath.Join(root, fmt.Sprintf("nested/file-%02d.txt", i)), fmt.Sprint(i))
	}
	for i, variant := range []Variant{Ember, EmberLight, EmberSoft} {
		t.Run(fmt.Sprint(variant), func(t *testing.T) {
			var captured []attachSnapshot
			which := make(chan attachFileKind, 1)
			reject := true
			w := ui.NewTester(func() {
				ui.Current().SetTheme(variant.UITheme())
				picker := mountAttachmentReview(func(kind attachFileKind) (string, error) {
					which <- kind
					return root, nil
				})
				ui.Button("Attach folder").OnClick(func() {
					picker(attachFolder, func(files []attachSnapshot) error {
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
			if <-which != attachFolder || len(captured) != 0 {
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
			want := []attachSnapshot{{Name: "nested/file-11.txt", Bytes: "11"}, {Name: "nested/file-13.txt", Bytes: "13"}}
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

func TestAttachmentChooserCancelBeforeScanReturns(t *testing.T) {
	pick := make(chan string)
	path := filepath.Join(attachTestDir(t), "one.txt")
	attachTestWrite(t, path, "x")
	w := ui.NewTester(func() {
		review := mountAttachmentReview(func(kind attachFileKind) (string, error) {
			if kind != attachFile {
				return "", errors.New("expected the file chooser")
			}
			return <-pick, nil
		})
		ui.Button("Attach file").OnClick(func() {
			review(attachFile, func([]attachSnapshot) error {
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
