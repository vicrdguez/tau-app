package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
)

var figureMark = color.RGBA{235, 40, 235, 255}
var figureCorner = color.RGBA{40, 200, 80, 255}

func phoneFigurePNG(t *testing.T, x int) (id, data string) {
	t.Helper()
	pic := image.NewRGBA(image.Rect(0, 0, 1000, 400))
	paint := func(r image.Rectangle, c color.Color) {
		draw.Draw(pic, r, image.NewUniform(c), image.Point{}, draw.Src)
	}
	paint(pic.Bounds(), color.RGBA{218, 225, 235, 255})
	paint(image.Rect(0, 0, 70, 70), figureCorner)
	paint(image.Rect(930, 330, 1000, 400), figureCorner)
	paint(image.Rect(x-12, 168, x+12, 192), figureMark)
	var b bytes.Buffer
	if err := png.Encode(&b, pic); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%x.png", sha256.Sum256(b.Bytes())), base64.StdEncoding.EncodeToString(b.Bytes())
}

func waitPhoneFigure(t *testing.T, p *ui.Tester, label string) ui.Rect {
	t.Helper()
	label = "Published image: " + label
	awaitPhone(t, p, func() bool { _, ok := p.Find(label); return ok })
	return target(t, p, label)
}

func phoneFigurePixel(t *testing.T, p *ui.Tester, at ui.Point, color color.RGBA) {
	t.Helper()
	if got := p.Image().RGBAAt(int(at.X), int(at.Y)); got != color {
		t.Fatalf("figure pixel at %v = %v, want %v", at, got, color)
	}
}

func TestPhoneFigureViewport(t *testing.T) {
	name := "A detailed request list with " + strings.Repeat("an important item and its description ", 4) + "more details"
	id, data := phoneFigurePNG(t, 300)
	body := strings.Repeat("Read this passage before inspecting the request list.\n\n", 7) + fmt.Sprintf("![%s](attachment:%s)", name, id)
	o := decisionRecording(t, cleanDecisionDemo(t), "Image inspection", body, 34, func(root map[string]any) {
		caps := root["server"].(map[string]any)["discovery"].(map[string]any)["reply"].(map[string]any)["refused"].(map[string]any)
		caps["calls"] = append(caps["calls"].([]any), "getAttachment")
		root["calls"].(map[string]any)["getAttachment figure"] = map[string]any{
			"request": map[string]any{"project": "render-core", "id": id},
			"result":  map[string]any{"mimeType": "image/png", "data": data},
		}
	})
	p := mountPhone(t, o, 320, 640)
	defer p.Close()
	openPhoneDecision(t, p)
	drag := func(from, to ui.Point) {
		p.FingerDown(from)
		p.FingerMove(ui.Point{X: from.X + (to.X-from.X)/10, Y: from.Y + (to.Y-from.Y)/10})
		p.FingerMove(to)
		p.Advance(140 * time.Millisecond)
		p.FingerUp(to)
		p.Frame()
	}
	opener, imageLabel := "Inspect figure: "+name, "Published image: "+name
	awaitPhone(t, p, func() bool { return target(t, p, opener).H >= 99 })
	drag(ui.Point{X: 150, Y: 570}, ui.Point{X: 150, Y: 155})
	if err := p.Focus(opener); err != nil {
		t.Fatal(err)
	}
	p.Frame()
	passage := target(t, p, opener)
	if passage.Y < 86 || passage.Y+passage.H > 616 {
		t.Fatalf("opener not visible after scrolling: %v", passage)
	}
	p.Key(0, ui.KeyEnter)
	p.Advance(60 * time.Millisecond)
	fit := waitPhoneFigure(t, p, name)
	if fit.X != 10 || fit.W != 302 || fit.H < 120 || fit.H > 122 {
		t.Fatalf("non-square image didn't fill the safe width at Fit: %v", fit)
	}
	dark := p.Image().RGBAAt(2, 2)
	if dark.A != 255 || int(dark.R)+int(dark.G)+int(dark.B) > 120 {
		t.Fatalf("viewer does not cover the entire window in dark: %v", dark)
	}
	controls := func(w, h float32, in ui.Insets, labels ...string) map[string]ui.Rect {
		t.Helper()
		r := make(map[string]ui.Rect)
		for _, label := range labels {
			box := target(t, p, label)
			if box.W < 48 || box.H < 48 || box.X < in.Left || box.Y < in.Top || box.X+box.W > w-in.Right || box.Y+box.H > h-in.Bottom {
				t.Fatalf("%s target outside safe area or smaller than 48: %v", label, box)
			}
			if a, ok := p.AccessByRole(ui.RoleButton, label); !ok || a.Name != label {
				t.Fatalf("missing accessible control %q: %+v", label, a)
			}
			r[label] = box
		}
		return r
	}
	in := ui.Insets{Top: 26, Right: 8, Bottom: 24, Left: 10}
	initial := controls(320, 640, in, "Zoom out", "Zoom in", "Actual size", "Close")
	dimensions := target(t, p, "1000 × 400 pixels")
	if dimensions.X < in.Left || dimensions.X+dimensions.W > 320-in.Right || dimensions.Y < fit.Y+fit.H {
		t.Fatalf("long caption pushed dimensions out of the footer: %v", dimensions)
	}
	visible(t, p, "30%")
	snapshot(t, p, "320-figure-fit")
	at := ui.Point{X: fit.X + fit.W*.3, Y: fit.Y + fit.H*.45}
	phoneFigurePixel(t, p, at, figureMark)
	p.Pinch(at, 5)
	p.Frame()
	visible(t, p, "151%")
	phoneFigurePixel(t, p, at, figureMark)
	phoneFigurePixel(t, p, ui.Point{X: 5, Y: at.Y}, dark)
	initialZoom := target(t, p, imageLabel)
	p.Pinch(ui.Point{X: 5, Y: at.Y}, 1.25)
	p.Frame()
	if got := target(t, p, imageLabel); got != initialZoom {
		t.Fatalf("clipped pixels accepted a pinch: %v -> %v", initialZoom, got)
	}
	zoomed := controls(320, 640, in, "Zoom out", "Zoom in", "Fit", "Close")
	for _, label := range []string{"Zoom out", "Zoom in", "Close"} {
		if zoomed[label] != initial[label] {
			t.Fatalf("%s moved while zooming: %v -> %v", label, initial[label], zoomed[label])
		}
	}
	if zoomed["Fit"] != initial["Actual size"] {
		t.Fatal("Fit and Actual size don't share a stable target")
	}
	snapshot(t, p, "320-figure-pinch")

	drag(at, ui.Point{X: 2400, Y: 1200})
	panned := target(t, p, imageLabel)
	if panned.X != fit.X || panned.Y >= fit.Y {
		t.Fatalf("finger drag didn't clamp at the top-left: %v", panned)
	}
	phoneFigurePixel(t, p, ui.Point{X: panned.X + 4, Y: panned.Y + 4}, figureCorner)
	drag(at, ui.Point{X: -2400, Y: -1200})
	panned = target(t, p, imageLabel)
	if right := panned.X + panned.W; right < 311 || right > 313 {
		t.Fatalf("finger drag didn't clamp right: %v", panned)
	}
	bottom := panned.Y + panned.H
	if bottom <= fit.Y+fit.H || bottom >= initial["Close"].Y {
		t.Fatalf("finger drag didn't clamp at the bottom of the viewport: %v", panned)
	}
	phoneFigurePixel(t, p, ui.Point{X: 308, Y: bottom - 4}, figureCorner)
	snapshot(t, p, "320-figure-drag-clamp")
	tap(t, p, "Fit")
	if got := target(t, p, imageLabel); got != fit {
		t.Fatalf("Fit didn't put all four corners back: %v -> %v", fit, got)
	}
	tap(t, p, "Zoom in")
	visible(t, p, "38%")
	phoneFigurePixel(t, p, ui.Point{X: fit.Center().X - fit.W*.2*1.25, Y: fit.Center().Y - fit.H*.05*1.25}, figureMark)
	tap(t, p, "Zoom out")
	visible(t, p, "30%")
	tap(t, p, "Actual size")
	visible(t, p, "100%")
	if r := target(t, p, imageLabel); r.W != 1000 || r.H != 400 || r.X != fit.X {
		t.Fatalf("Actual size didn't use source dimensions/start at the left clamp: %v", r)
	}
	p.Resize(640, 320)
	landscape := ui.Insets{Top: 10, Right: 42, Bottom: 20, Left: 26}
	p.SetInsets(landscape.Top, landscape.Right, landscape.Bottom, landscape.Left)
	rotated := target(t, p, imageLabel)
	if rotated.W >= 640 || rotated.H >= 320 || rotated.Center().X != 312 {
		t.Fatalf("rotation didn't refit and center in the landscape safe area: %v", rotated)
	}
	controls(640, 320, landscape, "Zoom out", "Zoom in", "Actual size", "Close")
	snapshot(t, p, "landscape-figure-fit")
	p.Resize(320, 640)
	p.SetInsets(in.Top, in.Right, in.Bottom, in.Left)
	if got := target(t, p, imageLabel); got != fit {
		t.Fatalf("rotating back restored stale zoom: %v -> %v", fit, got)
	}

	for _, dismiss := range []func(){
		func() { p.Key(0, ui.KeyBack) },
		func() { p.Key(0, ui.KeyEscape) },
		func() { tap(t, p, "Close") },
	} {
		tap(t, p, "Zoom in")
		dismiss()
		if got := target(t, p, opener); got != passage || !p.Focused(opener) {
			t.Fatalf("dismissal didn't restore reader scroll/focus: %v -> %v, focused=%v", passage, got, p.Focused(opener))
		}
		p.Key(0, ui.KeyEnter)
		if got := waitPhoneFigure(t, p, name); got != fit {
			t.Fatalf("reopen didn't start fitted: %v -> %v", fit, got)
		}
	}
}

func TestPhoneFigureReads(t *testing.T) {
	id, data := phoneFigurePNG(t, 300)
	other, _ := phoneFigurePNG(t, 700)
	type read struct {
		body  string
		reply chan string
		done  <-chan struct{}
	}
	reads := make(chan read, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Tau-Protocol", "1")
		if r.Header.Get("Authorization") != "Bearer figure-token" {
			t.Error("figure route isn't using the paired device")
		}
		switch r.URL.Path {
		case "/v1/":
			fmt.Fprint(w, `{"refused":{"code":"unknown_call","message":"Select a call","calls":["inbox","projects","decision","getAttachment"]}}`)
		case "/v1/projects":
			fmt.Fprint(w, `{"result":{"items":[{"project":"render-core"},{"project":"notes-cli"}]}}`)
		case "/v1/inbox":
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"ops\":[[\"r\",{\"render-core\":{\"w1:3:design\":{\"id\":\"w1:3:design#phone\",\"title\":\"Review the design\",\"requestedAt\":1794664500000,\"conversation\":3}}}]]}\n\n")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case "/v1/decision":
			fmt.Fprintf(w, `{"result":{"decision":{"id":"w1:3:design#phone","subject":"w1:3:design","title":"Inspect snapshots","basis":34,"conversation":3,"status":"open"},"text":%q}}`,
				fmt.Sprintf("![Pending chart](attachment:%s)\n\n![Same snapshot](attachment:%s)\n\n[Other chart](attachment:%s)\n\nText with ![Mixed image](attachment:%s).\n\n`![In code](attachment:%s)`\n\n<img src=\"attachment:%s\">\n\n![Incomplete](attachment:%s", id, id, other, other, other, other, other))
		case "/v1/getAttachment":
			b, _ := io.ReadAll(r.Body)
			x := read{string(b), make(chan string, 1), r.Context().Done()}
			reads <- x
			select {
			case reply := <-x.reply:
				fmt.Fprint(w, reply)
			case <-x.done:
			}
		default:
			fmt.Fprint(w, `{"result":{"items":[]}}`)
		}
	}))
	t.Cleanup(server.Close)
	open, _, _ := privatePhone(t)
	profile, err := open()
	if err != nil {
		t.Fatal(err)
	}
	paired, err := profile.Remember(server.URL, "figure-device", "figure-token")
	if err != nil {
		t.Fatal(err)
	}
	var connection *client.Client
	p := mountPhone(t, appOptions{Profile: profile, Server: paired, Dial: func(env client.Env) *client.Client {
		connection = client.Dial(env)
		return connection
	}}, 390, 780)
	defer p.Close()
	openReader := func() {
		workAwaitText(t, p, decisionHomeLabel)
		tap(t, p, decisionHomeLabel)
		workAwaitText(t, p, "Inspect figure: Pending chart")
	}
	take := func(id string) read {
		t.Helper()
		var x read
		awaitPhone(t, p, func() bool {
			select {
			case x = <-reads:
				return true
			default:
				return false
			}
		})
		(workWire{body: x.body}).check(t, "render-core", 0, map[string]string{"id": id})
		return x
	}
	openReader()
	first := take(id) // The standalone picture (not the link or mixed block) loads before any tap.
	visible(t, p, "Pending chart", "Loading published figure", "Inspect figure: Mixed image")
	for _, name := range []string{"In code", "Incomplete"} {
		if _, ok := p.Find("Inspect figure: " + name); ok {
			t.Fatalf("inspection offered for %s", name)
		}
	}
	tap(t, p, "Inspect figure: Pending chart")
	visible(t, p, "Pending chart", "Loading published figure")
	snapshot(t, p, "390-figure-loading")
	p.Key(0, ui.KeyBack)
	tap(t, p, "Inspect figure: Pending chart")
	first.reply <- `{"refused":{"code":"unavailable","message":"Please try again"}}`
	workAwaitText(t, p, "Couldn't load this figure from render-core")
	visible(t, p, "Pending chart", "Retry")
	snapshot(t, p, "390-figure-retry")
	p.Key(0, ui.KeyBack)
	visible(t, p, "Pending chart", "Couldn't load this figure")
	tap(t, p, "Retry figure: Pending chart")
	second := take(id)
	visible(t, p, "Loading published figure")
	tap(t, p, "Inspect figure: Other chart")
	pending := take(other)
	second.reply <- fmt.Sprintf(`{"result":{"mimeType":"image/png","data":%q}}`, data)
	// Wait for the real reply to close the HTTP request, then reopen the
	// original snapshot. It must not fill the Other chart dialog or refetch.
	awaitPhone(t, p, func() bool {
		select {
		case <-second.done:
			return true
		default:
			return false
		}
	})
	visible(t, p, "Other chart", "Loading published figure")
	if _, ok := p.Find("Published image: Pending chart"); ok {
		t.Fatal("closed viewer's read painted into the new viewer")
	}
	tap(t, p, "Close")
	awaitPhone(t, p, func() bool {
		return target(t, p, "Inspect figure: Pending chart").H >= 120 && target(t, p, "Inspect figure: Same snapshot").H >= 120
	})
	tap(t, p, "Inspect figure: Pending chart")
	waitPhoneFigure(t, p, "Pending chart")
	p.Key(0, ui.KeyBack)
	p.Key(0, ui.KeyBack)
	workAwaitText(t, p, "Needs you")
	awaitPhone(t, p, func() bool {
		select {
		case <-pending.done:
			return true
		default:
			return false
		}
	})
	select {
	case x := <-reads:
		t.Fatalf("viewer made a duplicate read before leaving the reader: %s", x.body)
	default:
	}
	// A new reader authorizes the same snapshot again. Leaving before opening
	// the viewer still cancels the automatic inline read.
	openReader()
	inlineOnly := take(id)
	p.Key(0, ui.KeyBack)
	awaitPhone(t, p, func() bool {
		select {
		case <-inlineOnly.done:
			return true
		default:
			return false
		}
	})
	openReader()
	take(id)
	tap(t, p, "Inspect figure: Pending chart")
	connection.Reconnect() // the client cancels the download without a callback
	workAwaitText(t, p, "Couldn't load this figure from render-core")
	// The new connection can try the same immutable snapshot again.
	awaitPhone(t, p, func() bool { r, ok := p.AccessNamed("Retry"); return ok && !r.Disabled })
	tap(t, p, "Retry")
	last := take(id)
	last.reply <- fmt.Sprintf(`{"result":{"mimeType":"image/png","data":%q}}`, data)
	waitPhoneFigure(t, p, "Pending chart")
}
