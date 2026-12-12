package app

import (
	"net/url"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
	"tau/go/internal/keys"
	"tau/go/internal/local"
)

func (r *root) start(server local.Server) {
	store := ui.NewStore(client.Model{})
	c := r.Dial(client.Env{
		Local: server, Commit: store.Update, Post: r.ui.Post,
		After: r.ui.After, Now: r.ui.Now,
	})
	if !r.focused {
		c.SetFocused(false)
	}
	r.session.Set(&session{
		PairedSession: PairedSession{Client: c, Model: store, Server: server, Profile: r.Profile},
		forget:        ui.NewSignal(forgetIdle),
	})
}

type forgetState uint8

const (
	forgetIdle forgetState = iota
	forgetDeleting
	forgetFailed
)

func (r *root) confirmForget(a *App, s *session) {
	u, _ := url.Parse(s.Server.URL())
	confirmSession(a, "Forget "+u.Host+"?",
		"This device’s token and its state for this server are deleted. The server lists the device until it is revoked there.",
		"forgets", func() { r.forget(s) })
}

func (r *root) forget(s *session) {
	if r.session.Peek() != s || s.forget.Peek() == forgetDeleting {
		return
	}
	s.Client.Close() // stop writes before the worker removes the server directory
	s.forget.Set(forgetDeleting)
	go func() {
		err := s.Server.Forget()
		r.ui.Post(func() {
			if r.ctx.Err() != nil {
				return
			}
			if err != nil {
				s.forget.Set(forgetFailed)
				return
			}
			r.address = s.Server.URL()
			r.session.Set(nil)
		})
	}()
}

func (r *root) forgetView(s *session, state forgetState) {
	ui.Column().Style(style.Size(style.Percent(100)), style.Background(r.Variant.Color("surface.read")),
		style.Justify(style.Center), style.Align(style.Center), style.Gap(12)).Children(func() {
		if state == forgetDeleting {
			ui.Text("Forgetting server…")
			return
		}
		ui.Text("Cannot remove this device’s token or server state.")
		ui.Button("Retry forget").OnClick(func() { r.forget(s) }).AutoFocus()
	})
}

// All session confirmations share the shell's key resolution and availability.
// A held key, a click, Enter and the form's printable y cannot confirm.
func confirmSession(a *App, title, body, yes string, confirm func()) {
	a.Float(Float{
		Ctx: keys.Confirm, Title: title, Keep: a.Target(StageRegion),
		Body: func() {
			a.text(body, "prose", "fg.default")
		},
		Foot: func() {
			a.Chip("confirm.keys", ChipOptions{Region: FloatRegion, Design: "y", Label: yes})
			a.Chip("confirm.keys", ChipOptions{Region: FloatRegion, Design: "n", Label: "cancels"})
		},
		Run: map[keys.CommandID]Handler{"confirm.keys": func(a *App, r Run) {
			if len(r.Keys) != 1 || r.Repeat {
				return
			}
			switch r.Keys[0] {
			case "y":
				if !r.Click {
					a.CloseFloat()
					confirm()
				}
			case "n", "<Esc>", "q":
				a.CloseFloat()
			}
		}},
	})
}
