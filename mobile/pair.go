package main

import (
	"errors"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
)

type pairStep uint8

const (
	enterPairCode pairStep = iota
	pairingPhone
	confirmPlainHTTP
)

func (s *phoneSession) pairForm(initialAddress string) {
	address, code := ui.NewSignal(initialAddress), ui.NewSignal("")
	problem := ui.NewSignal("")
	step := ui.NewSignal(enterPairCode)
	canSubmit := func() bool {
		return s.activity.available.Get() && strings.TrimSpace(address.Get()) != "" && strings.TrimSpace(code.Get()) != ""
	}
	submit := func(consent bool) {
		expected := enterPairCode
		if consent {
			expected = confirmPlainHTTP
		}
		addr, entered := strings.TrimSpace(address.Peek()), strings.TrimSpace(code.Peek())
		if step.Peek() != expected || !s.activity.available.Peek() || addr == "" || entered == "" {
			return
		}
		problem.Set("")
		step.Set(pairingPhone)
		profile := s.profile
		go func() {
			server, err := client.Pair(s.ctx, profile, addr, entered, consent)
			s.deliver(func() {
				if errors.Is(err, client.ErrPlainHTTP) {
					// Pair has made no request. Only a fresh tap for these inputs
					// may run it again with explicit consent.
					step.Set(confirmPlainHTTP)
					return
				}
				code.Set("")
				if err == nil {
					s.home(server)
					return
				}
				var failure client.PairError
				message := "Couldn't pair this phone. Get a new device code before trying again."
				if errors.As(err, &failure) {
					message = failure.Error()
				}
				problem.Set(message)
				step.Set(enterPairCode)
			})
		}()
	}
	showUpdates := ui.NewSignal(false)
	form := func(stepNow pairStep) {
		cancel := func() { step.Set(enterPairCode) }
		if stepNow == confirmPlainHTTP {
			ui.Shortcut(0, ui.KeyBack, cancel)
			ui.Shortcut(0, ui.KeyEscape, cancel)
		}
		phoneScreen(func() {
			phoneBar(func() {
				if stepNow == confirmPlainHTTP {
					phoneButton("Cancel", cancel).Children(func() { ui.Text("‹  Back") })
				}
				titleText("Pair this phone")
				if stepNow == enterPairCode && s.updates != nil {
					spacer()
					phoneButton("Updates", func() { showUpdates.Set(true) }).
						Style(style.Padding(0, 10), style.Background(style.Palette.Surface)).
						Children(func() { ui.Text("Updates") })
				}
			})
		}, func() {
			switch stepNow {
			case pairingPhone:
				noticeText("Pairing with Tau…")
			case confirmPlainHTTP:
				titleText("Plain HTTP")
				ui.Text("HTTP doesn't protect your device code or token. Continue only over a trusted connection, such as your private tailnet. Use HTTPS when available.")
			case enterPairCode:
				ui.Text("Server URL:").Style(metaText).AccessHidden(true)
				ui.TextInput(address).Keyboard(ui.KeyboardURL).Autocorrect(false).Placeholder("https://tau.example.net").
					Label("Server URL").Style(style.Width(style.Fill), style.MinHeight(48))
				ui.Text("Device code:").Style(metaText).AccessHidden(true)
				ui.TextInput(code).Password(true).Autocorrect(false).Placeholder("One-time code").
					Label("Device code").Style(style.Width(style.Fill), style.MinHeight(48))
				ui.DynamicOn(problem.Get, func(msg string) {
					if msg != "" {
						errorLine(msg)
					}
				})
				noticeText("On the server, run tau device pair <new name>. Use the code within 10 minutes. This phone saves its token in the system credential store.")
			}
		}, func() {
			switch stepNow {
			case enterPairCode:
				pairButton("Pair phone", func() { submit(false) }, canSubmit)
			case confirmPlainHTTP:
				pairButton("Pair over HTTP", func() { submit(true) }, canSubmit)
			}
		})
	}
	ui.DynamicOn(showUpdates.Get, func(open bool) {
		if !open {
			ui.DynamicOn(step.Get, form)
			return
		}
		back := func() { showUpdates.Set(false) }
		ui.Shortcut(0, ui.KeyBack, back)
		ui.Shortcut(0, ui.KeyEscape, back)
		s.updates.view(back)
	})
}

func pairButton(label string, action func(), enabled func() bool) {
	phoneButton(label, action).Disabled(func() bool { return !enabled() }).
		Style(style.Width(style.Fill), style.MinHeight(52), style.Background(func() style.Color {
			if enabled() {
				return style.Palette.Accent
			}
			return style.Palette.Surface
		}), style.TextColor(func() style.Color {
			if enabled() {
				return style.Palette.AccentText
			}
			return style.Palette.TextMuted
		}), style.FontWeight(style.Semibold)).Children(func() { ui.Text(label) })
}

type rePairRoute struct{ forget func() }

func (r rePairRoute) view(a *app) {
	phoneScreen(func() {
		phoneBar(func() { phoneButton("Cancel", a.back).Children(func() { ui.Text("‹  Back") }) })
	}, func() {
		titleText("Forget this connection?")
		ui.Text("This removes this phone's token and local data for this server, including unsent drafts. It does not revoke the device on the server.")
		noticeText("To pair again, run tau device pair <new name> on the server. To revoke the old device there, run tau device revoke <old name>.")
	}, func() {
		pairButton("Forget and re-pair", func() {
			if a.foreground.Peek() {
				r.forget()
			}
		}, a.foreground.Get)
	})
}
