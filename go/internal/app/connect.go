package app

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"tau/design"
	"tau/go/internal/client"
	"tau/go/internal/edit"
	"tau/go/internal/keys"
	"tau/go/internal/local"
)

const connectWarning = "This address is not encrypted. Anyone on the network path can read this device’s token. Use https:// (Tailscale Serve or a TLS proxy) or an SSH tunnel."

type connectProblemArea uint8

const (
	connectFormArea connectProblemArea = iota
	connectServerArea
	connectCodeArea
)

type connectProblem struct {
	area    connectProblemArea
	message string
	tried   uint64 // field's text version, never a second copy of its input
}

type connectForm struct {
	root         *root
	server, code *ModalField
	pairing      *ui.Signal[bool]
	problem      *ui.Signal[connectProblem]
}

func (r *root) connect() Screen {
	f := &connectForm{root: r, pairing: ui.NewSignal(false), problem: ui.NewSignal(connectProblem{message: r.bootErr})}
	return Screen{
		Ctx: keys.Connect, Mode: keys.Insert, View: f.view,
		Run: map[keys.CommandID]Handler{"connect.submit": f.submit},
		Why: func(_ *App, run Run) string {
			if run.Command == "connect.submit" {
				return r.bootErr
			}
			return ""
		},
	}
}

func (f *connectForm) submit(a *App, _ Run) {
	if f.pairing.Peek() {
		return // the form already shows the pending status
	}
	address := strings.TrimSpace(f.server.Snapshot().Text)
	if address == "" {
		f.server.Focus()
		return
	}
	triedServer := f.server.state.Version()
	canonical, err := local.CanonicalURL(address)
	if err != nil {
		area, message := connectFailure(client.PairInvalidAddress, "")
		f.problem.Set(connectProblem{area: area, message: message, tried: triedServer})
		f.server.Focus()
		return
	}
	if strings.TrimSpace(f.code.Snapshot().Text) == "" {
		f.code.Focus()
		return
	}
	if plainHTTP(canonical) {
		confirmSession(a, "Pair over plain HTTP?", "Anyone on the network path can read this device’s token.",
			"pairs", func() { f.pair(canonical, triedServer, true) })
		return
	}
	f.pair(canonical, triedServer, false)
}

// The address is canonical here, like client.Pair's independent check.
func plainHTTP(address string) bool {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "http" || u.Hostname() == "" {
		return false
	}
	switch u.Hostname() {
	case "127.0.0.1", "localhost", "::1":
		return false
	default:
		return true
	}
}

func (f *connectForm) pair(address string, triedServer uint64, allowHTTP bool) {
	code := strings.TrimSpace(f.code.Snapshot().Text)
	triedCode := f.code.state.Version()
	origin := connectOrigin(address, code)
	f.problem.Set(connectProblem{})
	f.pairing.Set(true)
	r := f.root
	go func() {
		server, err := r.Pair(r.ctx, r.Profile, address, code, allowHTTP)
		r.ui.Post(func() {
			if r.ctx.Err() != nil {
				return
			}
			if err == nil {
				r.start(server)
				return
			}
			area, message := connectFailure(err, origin)
			tried := triedServer
			if area == connectCodeArea {
				tried = triedCode
			} else if f.code.state.Version() == triedCode {
				f.clearCode(true)
			}
			f.problem.Set(connectProblem{area: area, message: message, tried: tried})
			f.pairing.Set(false)
		})
	}()
}

// Reset drops undo and redo; a fresh grammar drops the modal register and
// repeat recipe. Neither clearing nor receiving a reply moves focus.
func (f *connectForm) clearCode(keepInsert bool) {
	field := f.code
	insert := keepInsert && field.grammar.Mode() == edit.Insert
	field.leave(false)
	field.state.Buffer.Reset("")
	field.state.Select(0, 0)
	field.grammar = edit.New(edit.SingleLine)
	if insert {
		field.BeginInsert()
	} else {
		field.observeNative()
	}
}

// For diagnostics, show only the origin of the canonical request URL. Even
// a valid proxy path can contain a secret. Don't repeat unusual host spellings
// or an origin containing the attempt's code (including normalized aliases).
func connectOrigin(address, code string) string {
	u, err := url.Parse(address)
	if err != nil || u.Host == "" {
		return ""
	}
	for _, c := range u.Host {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.ContainsRune(".-:[]", c)) {
			return ""
		}
	}
	origin := u.Scheme + "://" + u.Host
	compact := func(s string) string {
		return strings.Map(func(c rune) rune {
			if c == '-' || unicode.IsSpace(c) {
				return -1
			}
			return unicode.ToUpper(c)
		}, s)
	}
	if code := compact(code); code != "" && strings.Contains(compact(origin), code) {
		return ""
	}
	return origin
}

// Use only typed outcomes. Even a wrapper around a safe PairError may
// contain private text, so neither the view nor a log receives err.Error().
func connectFailure(err error, origin string) (connectProblemArea, string) {
	if errors.Is(err, client.ErrPlainHTTP) {
		return connectServerArea, "Pair over plain HTTP only after confirming the warning."
	}
	var detail client.PairDetail
	errors.As(err, &detail)
	var failure client.PairError
	if errors.As(err, &failure) {
		switch failure {
		case client.PairInvalidAddress:
			return connectServerArea, "Enter an HTTP(S) server address without credentials, query or fragment."
		case client.PairUnreachable:
			message := "No tau server answered"
			if origin != "" {
				message += " at " + origin
			}
			switch detail.Reason {
			case client.PairConnectionRefused:
				message += ": Connection refused"
			case client.PairNetworkUnreachable:
				message += ": Network unreachable"
			case client.PairLookupFailed:
				message += ": Could not resolve the server name"
			case client.PairTimedOut:
				message += ": Connection timed out"
			}
			return connectServerArea, message + ". Check the address, and that tau is running there."
		case client.PairHostRefused:
			return connectServerArea, "This Host or Origin is not allowed. If you reach the server through a proxy, start it with tau --allow-host <name>"
		case client.PairProtocolMismatch:
			switch detail.Reason {
			case client.PairOtherVersion:
				return connectServerArea, "This server speaks protocol " + strconv.Itoa(int(detail.Version)) + "; this client speaks 1."
			case client.PairProtocolMissing:
				return connectServerArea, "This address did not return a Tau-Protocol header. Check the server address."
			case client.PairProtocolInvalid:
				return connectServerArea, "This address returned an invalid Tau-Protocol header. Check the server address."
			}
			return connectServerArea, "This address did not return Tau protocol 1. Check the server address."
		case client.PairCodeRefused:
			message := "That code does not work."
			if detail.Reason == client.PairWrongOrExpired {
				message = "The pairing code is wrong or expired."
			}
			return connectCodeArea, message + " A code works once, for 10 minutes, and five wrong tries cancel every pending code. Run tau device pair <name> again."
		case client.PairReplyLost:
			return connectFormArea, "No reply from the server. If the code was accepted, the name chosen on the server is now used and this device has no saved token. Run tau device pair <new name> on the server, pair with the new code, then revoke the old name: tau device revoke <old name>."
		case client.PairCredentialStorage:
			return connectFormArea, "Cannot save this device’s token. Check the credential store before pairing a new name."
		case client.PairRefused:
			switch detail.Reason {
			case client.PairBodyTooLarge:
				return connectFormArea, "Not done: The body is over 1 MiB."
			case client.PairBodyDoesNotFit:
				return connectFormArea, "Not done: The body does not fit the call."
			}
			return connectFormArea, "The server refused to pair this device."
		}
	}
	return connectFormArea, "Pairing did not finish. Check whether the device was added on the server before trying again."
}

func (f *connectForm) view(a *App, _ Route) {
	field := func(label, text string, next func() *ModalField) *ModalField {
		return NewModalField(ModalFieldOptions{
			Context: keys.Connect, Variant: f.root.Variant,
			Label: label, Text: text, Selection: edit.Selection{Anchor: len(text), Head: len(text)},
			OnFocusMove: func(bool) { next().Focus() },
		})
	}
	f.server = field("Server address", f.root.address, func() *ModalField { return f.code })
	f.code = field("Pairing code", "", func() *ModalField { return f.server })
	ui.OnCleanup(func() { f.clearCode(false) })
	ui.Column().Style(style.Size(style.Percent(100)), style.Overflow(style.Scroll),
		style.Align(style.Center), style.PaddingX(20)).Children(func() {
		ui.Column().Style(style.Width(style.Percent(100)), style.MaxWidth(600), style.Shrink(0),
			style.PaddingTop(96), style.PaddingBottom(24), style.Gap(16)).Children(func() {
			marks := connectWordmarks()
			logo := marks[0]
			if f.root.Variant == EmberLight {
				logo = marks[1]
			}
			w, h := logo.Size()
			ui.Icon(logo).Style(style.Height(44), style.Width(44*w/h)).Label("tau")
			a.text("Connect to a tau server", "title.page", "state.attn")
			f.drawField(a, "Server", f.server, false)
			ui.Show(func() bool {
				url, _ := local.CanonicalURL(f.server.Snapshot().Text)
				return plainHTTP(url)
			}, func() {
				a.text(connectWarning, "prose.small", "fg.default").Style(style.MarginLeft(120))
			})
			f.drawProblem(a, connectServerArea)
			f.drawField(a, "Pairing code", f.code, true)
			f.drawProblem(a, connectCodeArea)
			f.drawProblem(a, connectFormArea)
			a.text("On the server’s machine, run tau device pair <name> with a new name for this device, such as laptop. The code works once, for 10 minutes. This device’s token is kept in the system credential store.", "prose", "fg.alt")
			ui.Show(f.pairing.Get, func() { a.text("pairing…", "ui", "fg.muted").Role(ui.RoleStatus) })
			ui.Show(func() bool { return !f.pairing.Get() }, func() {
				a.Chip("connect.submit", ChipOptions{Label: "connect"})
			})
		})
	})
}

func (f *connectForm) drawProblem(a *App, area connectProblemArea) {
	ui.Show(func() bool {
		p := f.problem.Get()
		if p.area != area || p.message == "" {
			return false
		}
		switch area {
		case connectServerArea:
			return f.server.state.Version() == p.tried
		case connectCodeArea:
			return f.code.state.Version() == p.tried
		default:
			return true
		}
	}, func() {
		ui.Text(func() string { return "× " + f.problem.Get().message }).Style(Type("prose.small").Style(),
			style.TextColor(a.paint("text.failed")), style.MarginLeft(120)).Role(ui.RoleStatus)
	})
}

var connectWordmarks = sync.OnceValue(func() [2]*ui.SVG {
	var marks [2]*ui.SVG
	for i, theme := range []string{"dark", "light"} {
		b, err := design.Brand.ReadFile("brand/tau-wordmark-on-" + theme + "-coral.svg")
		if err != nil {
			panic(err)
		}
		marks[i] = ui.MustParseSVG(b)
	}
	return marks
})

func (f *connectForm) drawField(a *App, label string, field *ModalField, masked bool) {
	ui.Row().Style(style.Align(style.Center)).Children(func() {
		a.text(label, "ui.small", "kind.you").Style(style.Width(120)).AccessHidden(true)
		font := Type("float.input")
		field.state.Font = editor.Font{Family: font.Family, Size: font.Size, Weight: int(font.Weight)}
		field.state.LineHeight = font.Line / font.Size
		field.state.Theme.Background = a.theme.Peek().Color("surface.sunken")
		if masked {
			field.state.Theme.Text = style.Transparent // also conceals uncommitted native text
			input := field.state.OnInput
			field.state.OnInput = func(ev editor.InputEvent) bool {
				if ev.Kind == editor.InputCommand && (ev.Text == "copy" || ev.Text == "cut") ||
					ev.Kind == editor.InputKeyDown && ev.Mods&ui.Cmd != 0 && (ev.Key == ui.KeyC || ev.Key == ui.KeyX) {
					return true
				}
				return input(ev)
			}
		}
		el := a.FieldView(StageRegion, field, true).Style(style.Height(30), style.Grow(1), style.MinWidth(0),
			style.BorderWidth(1), style.BorderColor(func() style.Color {
				if field.mount.root.Focused() && field.Snapshot().Mode == edit.Insert {
					return a.Color("state.attn")
				}
				return a.Color("border.hairline")
			}))
		if masked {
			el.Access(nil).ContextMenu(func(*ui.Menu) {}).Description("Masked pairing code")
			ui.Watch(field.state.Version, func(_, _ uint64) {
				text := field.state.Buffer.String()
				if text == "" && (field.state.Buffer.CanUndo() || field.state.Buffer.CanRedo()) {
					f.clearCode(true)
				}
				var bullets []editor.Replacement
				for i := range text {
					_, width := utf8.DecodeRuneInString(text[i:])
					bullets = append(bullets, editor.Replacement{Start: i, End: i + width, Text: "•", Color: a.Color("fg.default")})
				}
				field.state.SetReplacements(bullets)
			})
		}
		if field == f.server {
			el.AutoFocus()
		}
	})
}
