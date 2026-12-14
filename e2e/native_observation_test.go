//go:build e2e

package e2e

import (
	"encoding/json"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func (w *window) noVisible(fragment string) {
	w.t.Helper()
	for _, line := range strings.Split(w.Run("snapshot", "--full"), "\n") {
		if strings.Contains(line, fragment) && !strings.Contains(line, " offscreen") {
			w.t.Fatalf("native window unexpectedly painted %q", fragment)
		}
	}
}

func (w *window) visibleWithin(fragment, timeout string) {
	w.t.Helper()
	d, err := time.ParseDuration(timeout)
	if err != nil {
		w.t.Fatal(err)
	}
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		for _, line := range strings.Split(w.Run("snapshot", "--full"), "\n") {
			if strings.Contains(line, fragment) && !strings.Contains(line, " offscreen") {
				return
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	w.t.Fatalf("native window did not paint %q within %s (platform window focused=%t)", fragment, timeout, w.nativeGeometry().Focused)
}

type nativeBounds struct{ X, Y, Width, Height float64 }

type nativeGeometry struct {
	Focused       bool
	ContentBounds nativeBounds
}

func (w *window) nativeGeometry() nativeGeometry {
	w.t.Helper()
	var reply struct{ Windows []nativeGeometry }
	if json.Unmarshal([]byte(w.Run("windows", "--json")), &reply) != nil || len(reply.Windows) != 1 {
		w.t.Fatal("cannot read the native window geometry")
	}
	return reply.Windows[0]
}

// Hints and cursor bands are painted, not accessibility elements. Locate the
// underlying row via the public native tree and compare pixels in that row.
// Keep captures opt-in and call this only on non-secret screens.
func (w *window) paintRow(role, label, capture string) rowPaint {
	w.t.Helper()
	var tree struct {
		Nodes []struct {
			Role, Label string
			Bounds      nativeBounds
			States      []string
		}
	}
	if json.Unmarshal([]byte(w.Run("snapshot", "--json")), &tree) != nil {
		w.t.Fatal("cannot read the native accessibility geometry")
	}
	var row nativeBounds
	for _, n := range tree.Nodes {
		if n.Role == role && strings.HasPrefix(n.Label, label) && !slices.Contains(n.States, "offscreen") {
			row = n.Bounds
			break
		}
	}
	size := w.nativeGeometry().ContentBounds
	if row.Width <= 0 || row.Height <= 0 || size.Width <= 0 || size.Height <= 0 {
		w.t.Fatalf("no visible native %s bounds for %q", role, label)
	}
	f, err := os.Open(w.screenshot(capture))
	if err != nil {
		w.t.Fatal(err)
	}
	defer f.Close()
	im, err := png.Decode(f)
	if err != nil {
		w.t.Fatal(err)
	}
	sx, sy := float64(im.Bounds().Dx())/size.Width, float64(im.Bounds().Dy())/size.Height
	clip := image.Rect(int(row.X*sx), int(row.Y*sy), int(math.Ceil((row.X+row.Width)*sx)), int(math.Ceil((row.Y+row.Height)*sy))).Intersect(im.Bounds())
	if clip.Empty() {
		w.t.Fatalf("native %s %q is outside its window: %+v", role, label, row)
	}
	return rowPaint{im, clip}
}

func (w *window) screenshot(name string) string {
	w.t.Helper()
	dir := os.Getenv("TAU_E2E_CAPTURES")
	if dir == "" {
		dir = w.home
	}
	path := filepath.Join(dir, name+".png")
	w.Run("screenshot", path)
	return path
}

type rowPaint struct {
	image image.Image
	clip  image.Rectangle
}

func (a rowPaint) changed(t *testing.T, b rowPaint) int {
	t.Helper()
	if a.clip != b.clip {
		t.Fatalf("native row geometry changed: %v to %v", a.clip, b.clip)
	}
	count := 0
	for y := a.clip.Min.Y; y < a.clip.Max.Y; y++ {
		for x := a.clip.Min.X; x < a.clip.Max.X; x++ {
			if a.image.At(x, y) != b.image.At(x, y) {
				count++
			}
		}
	}
	return count
}

func (a rowPaint) mustChange(t *testing.T, b rowPaint, what string) {
	t.Helper()
	if n := a.changed(t, b); n < 32 {
		t.Fatalf("%s (%d changed pixels)", what, n)
	}
}

func (a rowPaint) mustMatch(t *testing.T, b rowPaint, what string) {
	t.Helper()
	if n := a.changed(t, b); n != 0 {
		t.Fatalf("%s (%d changed pixels)", what, n)
	}
}

func (o *observer) callMark() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.calls)
}

func (o *observer) callCountAfter(name string, mark int) int {
	o.mu.Lock()
	defer o.mu.Unlock()
	count := 0
	for _, c := range o.calls[mark:] {
		if c.name == name {
			count++
		}
	}
	return count
}

func (o *observer) assertNoActionAfter(t *testing.T, mark int, allow ...string) {
	t.Helper()
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, c := range o.calls[mark:] {
		if slices.Contains(allow, c.name) {
			continue
		}
		// projectActivity is a background read stream, not a user action.
		switch c.name {
		case "open", "create", "input", "answer", "stop", "continue", "setModel", "setOptions", "bind", "addExtensions", "removeExtensions", "putAttachment":
			t.Errorf("unexpected %s request before an explicit action", c.name)
		}
	}
}
