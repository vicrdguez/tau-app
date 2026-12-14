package app

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/local"
)

func TestAttachmentInlinePixelsAndReadLifecycle(t *testing.T) {
	alt := "The screenshot shows the entire toolbar and the request list underneath. " + strings.Repeat("overflow", 19) + " Finally \u202e the last row."
	caption := strings.ReplaceAll(alt, "\u202e", "U+202E")
	label := "Inspect " + caption
	top, bottom := color.NRGBA{R: 235, G: 60, B: 75, A: 255}, color.NRGBA{R: 22, G: 153, B: 215, A: 255}
	picture := func(w, h int) (client.SnapshotID, string) {
		im := image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			ink := top
			if y >= h/2 {
				ink = bottom
			}
			for x := range w {
				im.SetNRGBA(x, y, ink)
			}
		}
		var b bytes.Buffer
		if err := png.Encode(&b, im); err != nil {
			t.Fatal(err)
		}
		return authorityPNGID(b.Bytes()), fmt.Sprintf(`{"result":{"mimeType":"image/png","data":"%s"}}`, base64.StdEncoding.EncodeToString(b.Bytes()))
	}
	id, full := picture(1280, 800)
	tallID, tall := picture(128, 288)
	type read struct {
		Project  client.ProjectID
		ID       client.SnapshotID
		reply    chan string
		canceled <-chan struct{}
	}
	reads := make(chan read, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Tau-Protocol", "1")
		if r.Header.Get("Authorization") != "Bearer "+authoritySecret {
			t.Error("request lost device authentication")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/v1/":
			fmt.Fprint(w, `{"refused":{"code":"unknown_call","message":"Choose a call","calls":["inbox","getAttachment"]}}`)
		case "/v1/inbox":
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"ops\":[[\"r\",{}]]}\n\n")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case "/v1/getAttachment":
			x := read{reply: make(chan string, 1), canceled: r.Context().Done()}
			if err := json.NewDecoder(r.Body).Decode(&x); err != nil {
				t.Error(err)
			}
			reads <- x
			select {
			case reply := <-x.reply:
				fmt.Fprint(w, reply)
			case <-x.canceled:
			}
		default:
			fmt.Fprint(w, `{"refused":{"code":"unknown_call"}}`)
		}
	}))
	defer server.Close()
	root := t.TempDir()
	t.Setenv("TAU_TOKEN_DIR", filepath.Join(root, "tokens"))
	profile, err := local.Open(filepath.Join(root, "profile"), nil)
	if err != nil {
		t.Fatal(err)
	}
	paired, err := profile.Remember(server.URL, "laptop", authoritySecret)
	if err != nil {
		t.Fatal(err)
	}
	type selection struct {
		project client.ProjectID
		tall    bool
	}
	page := ui.NewSignal(selection{project: "reviews"})
	var c *client.Client
	w := ui.NewTester(func() {
		ctx := ui.Current()
		ctx.SetTheme(Ink.UITheme())
		model := ui.NewStore(client.Model{})
		c = client.Dial(client.Env{Local: paired, Now: ctx.Now, Post: ctx.Post, After: ctx.After, Commit: model.Update})
		u := InstallAttachments(c, model)
		ui.Column().Style(style.Padding(20)).Children(func() {
			ui.Column().Style(style.MaxWidth(840), style.MinWidth(0)).Children(func() {
				ui.DynamicOn(page.Get, func(s selection) {
					if s.project == "" {
						return
					}
					f := MarkdownFigure{ID: id, Alt: alt}
					if s.tall {
						f = MarkdownFigure{ID: tallID}
					}
					u.figure(s.project, f)
					ui.Text("After the figure.")
				})
			})
		})
	}, 390, 1000)
	defer w.Close()
	defer c.Close()
	request := func(project client.ProjectID, id client.SnapshotID) read {
		t.Helper()
		var x read
		waitRoot(t, w, "attachment read did not start", func() bool {
			if x.reply == nil {
				select {
				case x = <-reads:
				default:
				}
			}
			return x.reply != nil
		})
		if x.Project != project || x.ID != id {
			t.Fatalf("attachment read got %s/%s; want %s/%s", x.Project, x.ID, project, id)
		}
		return x
	}
	noRead := func() {
		t.Helper()
		select {
		case x := <-reads:
			t.Fatalf("unexpected read for %s/%s", x.Project, x.ID)
		case <-time.After(25 * time.Millisecond):
		}
	}
	pixels := func(name string, width, height float32) ui.Rect {
		t.Helper()
		var box ui.Rect
		waitRoot(t, w, "inline picture did not paint both ends", func() bool {
			var ok bool
			box, ok = w.Find(name)
			if !ok || !nearDIP(box.W, width) || !nearDIP(box.H, height) {
				return false
			}
			im := w.Image()
			return color.NRGBAModel.Convert(im.At(int(box.X)+5, int(box.Y)+5)) == top &&
				color.NRGBAModel.Convert(im.At(int(box.X+box.W)-6, int(box.Y+box.H)-6)) == bottom
		})
		return box
	}
	focus := func(name string) {
		t.Helper()
		if err := w.Focus(name); err != nil {
			t.Fatal(err)
		}
	}
	first := request("reviews", id)
	focus(label)
	ax := w.Access()
	opener := ax.Focus
	namedButton := false
	for _, node := range ax.Nodes {
		if node.ID == opener && node.Role == ui.RoleButton && node.Label == label {
			namedButton = true
		}
	}
	if !namedButton {
		t.Fatal("the image opener was not the named, focused accessibility button")
	}
	w.Key(0, ui.KeyEnter)
	wantAttachText(t, w, "Loading attachment…")
	noRead()            // inspect shares the request already started by the inline figure
	first.reply <- tall // valid PNG, but not the requested snapshot
	waitRoot(t, w, "viewer did not offer retry after invalid payload", func() bool {
		return w.HasText("Attachment unavailable.") && w.HasText("Retry attachment preview")
	})
	if err := w.Click("Retry attachment preview"); err != nil {
		t.Fatal(err)
	}
	request("reviews", id).reply <- full
	waitRoot(t, w, "retry did not restore the original", func() bool { return w.HasText("1280 × 800 pixels") })
	if !w.Focused("Close attachment preview") {
		t.Fatal("viewer load or retry moved focus")
	}
	w.Key(0, ui.KeyEscape)
	box := pixels(label, 350, 218.75)
	if !w.Focused(label) || w.Access().Focus != opener {
		t.Fatal("loading and closing the viewer lost the image opener")
	}
	cap := decisionNativeBounds(t, w, caption)
	captions := 0
	for _, text := range w.Texts() {
		if text == caption {
			captions++
		}
	}
	if cap.X != box.X || cap.Y < box.Y+box.H || cap.W > box.W || cap.H < 4*Type("ui.small").Line || captions != 1 {
		t.Fatalf("expected one complete wrapping caption below %v, got %v", box, cap)
	}
	w.ClickAt(cap.Center())
	if w.HasText("Close attachment preview") {
		t.Fatal("caption was an inspect hit region")
	}
	bare := w.Image()
	focus(label)
	if inspectorSamePixels(bare, w.Image(), box) {
		t.Fatal("keyboard focus did not visibly ring the picture")
	}
	decisionNativeCapture(t, w, "inline-narrow-wrapping-caption")
	w.Resize(1040, 1000)
	box = pixels(label, 840, 525)
	if !w.Focused(label) || decisionNativeBounds(t, w, caption).H >= cap.H {
		t.Fatal("resize lost the opener or did not reflow the caption")
	}
	decisionNativeCapture(t, w, "inline-wide")
	w.ClickAt(ui.Point{X: box.X + box.W - 6, Y: box.Y + box.H - 6})
	wantAttachText(t, w, "1280 × 800 pixels")
	w.Key(0, ui.KeyEscape)
	noRead()

	page.Set(selection{project: "foreign"})
	request("foreign", id).reply <- `{"refused":{"code":"not_found"}}`
	waitRoot(t, w, "foreign snapshot was not refused with a retry", func() bool {
		return w.HasText("Retry " + caption)
	})
	focus("Retry " + caption)
	w.Key(0, ui.KeyEnter)
	retry := request("foreign", id)
	page.Set(selection{})
	w.Frame()
	select {
	case <-retry.canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("unmount did not cancel the abandoned inline read")
	}
	page.Set(selection{project: "foreign"})
	lost := request("foreign", id)
	c.Reconnect()
	replacement := request("foreign", id)
	select {
	case <-lost.canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("reconnect did not release the obsolete request")
	}
	replacement.reply <- `{"refused":{"code":"not_found","message":"Not found"}}`
	waitRoot(t, w, "reconnect left the inline preview waiting", func() bool { return w.HasText("Retry " + caption) })
	page.Set(selection{project: "reviews"})
	pixels(label, 840, 525)
	noRead() // reopening a cached project does not depend on the abandoned read

	w.Resize(390, 1000)
	page.Set(selection{project: "reviews", tall: true})
	request("reviews", tallID).reply <- tall
	box = pixels("Inspect Figure", 350, 787.5)
	after := decisionNativeBounds(t, w, "After the figure.")
	if !nearDIP(after.Y, box.Y+box.H) || slices.Contains(w.Texts(), "Figure") {
		t.Fatal("an empty alt inserted a caption or filler")
	}
	decisionNativeCapture(t, w, "inline-tall-empty-caption")
}
