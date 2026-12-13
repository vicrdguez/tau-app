package app

import (
	"bytes"
	"errors"
	"image/png"
	"slices"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

func hasAttachmentPaste(clip ui.Clipboard) bool {
	return slices.Contains(clip.Formats(), transfer.PNG)
}

// Take the image representation without replacing simultaneous real text.
// The native editor calls this only for a paste, never for text or preedit.
func pasteAttachment(clip ui.Clipboard, accept func(attachSnapshot) error) (bool, error) {
	if !hasAttachmentPaste(clip) {
		return false, nil
	}
	taken := clip.Text() == ""
	data, err := clip.Data(transfer.PNG).Read(transfer.PNG)
	if err != nil {
		return taken, errors.New("Cannot read the clipboard image.")
	}
	if len(data) > attachMaxBytes {
		return taken, errors.New("The clipboard image exceeds 16 MiB.")
	}
	if _, err := png.DecodeConfig(bytes.NewReader(data)); err != nil {
		return taken, errors.New("Cannot read the clipboard PNG.")
	}
	return taken, accept(attachSnapshot{Name: "Screenshot.png", Bytes: string(data)})
}
