package main

import (
	"slices"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/local"
)

// appOptions is the paired-session seam. The caller supplies a phone profile
// and its selected server; mount owns one client and store until unmount.
// Dial defaults to client.Dial. The host preview overrides it with client.Demo.
type appOptions struct {
	Profile local.Profile
	Server  local.Server
	Dial    func(client.Env) *client.Client
	Demo    bool
}

type app struct {
	profile      local.Profile
	startFile    local.StartFile
	composerFile local.ComposerDraftsFile
	model        *ui.Store[client.Model]
	client       *client.Client
	drafts       *decisionDrafts
	page         *ui.Signal[*page]
	demo         bool
	updates      *phoneUpdates

	// Live write controls must also check their route-specific readback.
	active     *ui.Signal[bool]
	foreground *ui.Signal[bool]
	rePair     func()

	theme         *ui.Signal[themeID]
	preferred     *ui.Signal[client.ProjectID]
	project       *ui.Memo[client.ProjectID]
	settingsError *ui.Signal[string]
	picker        *ui.Signal[pickerKind]
	pickerError   *ui.Signal[string]
}

func mount(o appOptions) { mountApp(o, nil, nil, nil) }

func mountApp(o appOptions, activity *phoneActivity, forget func(), updates *phoneUpdates) {
	if themeErr != nil {
		errorLine("Couldn't load Tau's appearance.")
		return
	}
	p := readPreferences(o.Profile)
	a := &app{
		profile: o.Profile, demo: o.Demo, model: ui.NewStore(client.Model{}), drafts: newDecisionDrafts(o.Server.NotesFile()),
		startFile: o.Server.StartFile(), composerFile: o.Server.ComposerDraftsFile(),
		page: ui.NewSignal(&page{target: homeRoute{}}), theme: ui.NewSignal(p.theme), updates: updates,
		preferred: ui.NewSignal(p.project), settingsError: ui.NewSignal(p.problem),
		picker: ui.NewSignal(noPicker), pickerError: ui.NewSignal(""),
		active: ui.NewSignal(activity == nil), foreground: ui.NewSignal(activity == nil),
	}
	a.project = ui.NewMemo(func() client.ProjectID {
		projects, preferred := a.model.Get().Projects, a.preferred.Get()
		if slices.ContainsFunc(projects, func(p client.Project) bool { return p.ID == preferred }) {
			return preferred
		}
		if len(projects) != 0 {
			return projects[0].ID
		}
		return ""
	})

	c := ui.Current()
	ui.Watch(a.theme.Get, func(id, _ themeID) { c.SetTheme(phoneThemes[id]) })
	dial := o.Dial
	if dial == nil {
		dial = client.Dial
	}
	// Dial's first commit is synchronous. Start it on the UI loop, not while
	// rendering the mount. This is also the only writer of the client model.
	closed := false
	closeSession := func() {
		closed = true
		if a.client != nil {
			a.client.Close()
		}
	}
	ui.OnCleanup(closeSession)
	if activity != nil {
		a.followActivity(activity)
	}
	a.drafts.observeAnswerReceipts(a.model)
	if forget != nil {
		a.rePair = func() {
			a.open(rePairRoute{forget: func() {
				closeSession() // stop the old profile's writers before Forget
				forget()
			}})
		}
	}
	c.Post(func() {
		if !closed {
			a.client = dial(client.Env{Local: o.Server, Post: c.Post, After: c.After, Now: c.Now, Commit: a.model.Update})
			if !a.foreground.Peek() {
				a.client.SetFocused(false)
			}
		}
	})

	ui.DynamicOn(a.page.Get, func(p *page) {
		if p.previous != nil {
			ui.Shortcut(0, ui.KeyBack, a.back)
			ui.Shortcut(0, ui.KeyEscape, a.back)
		}
		p.target.view(a)
	})
	a.pickers()
	a.observeWork()
}

// A route carries only the typed identity its destination needs. Labels and
// snapshots are not route parameters; they may change while a page is open.
type route interface{ view(*app) }

type homeRoute struct{}

func (homeRoute) view(a *app) { a.home() }

type page struct {
	target   route
	previous *page
}

func (a *app) open(target route) {
	a.page.Set(&page{target: target, previous: a.page.Peek()})
}

func (a *app) back() {
	if previous := a.page.Peek().previous; previous != nil {
		a.page.Set(previous)
	}
}
