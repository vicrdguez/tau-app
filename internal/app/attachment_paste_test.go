package app

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"slices"
	"testing"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"tau/internal/attachfiles"
	"tau/internal/edit"
	"tau/internal/keys"
)

func testAttachmentPNG(t *testing.T) []byte {
	t.Helper()
	im := image.NewRGBA(image.Rect(0, 0, 96, 48))
	for y := range 48 {
		for x := range 96 {
			c := color.RGBA{255, 0, 255, 255}
			if x >= 48 {
				c = color.RGBA{0, 255, 0, 255}
			}
			im.SetRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, im); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestAttachmentPastePreservesTextAndIME(t *testing.T) {
	for _, ctx := range []keys.Context{keys.Start, keys.Composer, keys.Note} {
		t.Run(string(ctx), func(t *testing.T) {
			var attempts []attachfiles.Snapshot
			var failures []error
			opts := ModalFieldOptions{Context: ctx, Text: "draft: ", Selection: edit.Selection{Anchor: 7, Head: 7}}
			opts.OnPaste = func(clip ui.Clipboard) bool {
				taken, err := pasteAttachment(clip, func(file attachfiles.Snapshot) error {
					attempts = append(attempts, file)
					return nil
				})
				if err != nil {
					failures = append(failures, err)
				}
				return taken
			}
			f, w, _ := mountModalField(t, opts)
			f.BeginInsert()
			w.SetClipboard("actual text")
			w.Key(ui.Cmd, ui.KeyV)
			checkField(t, f, "draft: actual text", edit.Insert)
			if len(attempts) != 0 || len(failures) != 0 {
				t.Fatal("text-only paste was treated as an attachment")
			}
			png := testAttachmentPNG(t)
			w.SetClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, png),
				transfer.Bytes(transfer.Text, []byte(" and caption")))))
			w.Key(ui.Cmd, ui.KeyV)
			checkField(t, f, "draft: actual text and caption", edit.Insert)
			w.SetClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, png))))
			before := f.Snapshot()
			w.Key(ui.Cmd, ui.KeyV)
			if f.Snapshot() != before || !w.Focused("draft") {
				t.Fatal("image-only paste moved the caret, changed text/mode or moved focus")
			}
			want := attachfiles.Snapshot{Name: "Screenshot.png", Bytes: string(png)}
			if !slices.Equal(attempts, []attachfiles.Snapshot{want, want}) || len(failures) != 0 {
				t.Fatalf("wanted two copies of exact clipboard bytes, got %d captures and %v", len(attempts), failures)
			}
			w.Compose("にほ", 2)
			w.Key(ui.Cmd, ui.KeyV)
			if _, marked := w.TextInputState().Client.MarkedRange(); !marked || len(attempts) != 2 {
				t.Fatal("paste interrupted IME preedit or captured an image in preedit")
			}
			w.Type("日本")
			checkField(t, f, "draft: actual text and caption日本", edit.Insert)

			w.SetClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, []byte("invalid")))))
			w.Key(ui.Cmd, ui.KeyV)
			if len(attempts) != 2 || len(failures) != 1 {
				t.Fatalf("corrupt PNG should leave the draft intact: %d captures and %v", len(attempts), failures)
			}
		})
	}
}
