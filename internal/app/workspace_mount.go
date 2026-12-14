package app

import (
	"maps"
	"math"

	"tau/internal/client"
	"tau/internal/content"
	"tau/internal/keys"
	"tau/internal/passagehistory"
)

// workspaceMount assembles the completed paired screens. MountRoot supplies
// the store, keymap and appearance; its lifetime is one paired session.
func workspaceMount(s PairedSession) ShellOptions {
	start := newStartPage(s.Client, s.Model, s.Server.StartFile())
	attachments := InstallAttachments(s.Client, s.Model)
	attachments.installStart(start)
	now := s.now
	lastProject := func() client.ProjectID { return start.doc.LastProject }
	peek := NewPeek(s.Client)
	places := NewListPlaces(PlaceOptions{PlacesFile: s.Server.PlacesFile(), HomeFile: s.Server.HomeFile(), Client: s.Client, Now: now, Peek: peek, StartLabel: func(ref client.ConvRef) string {
		for _, pending := range s.Model.Peek().Outbox {
			if pending.Started == ref {
				if draft, ok := pending.StartedDraft(); ok {
					return draft.Text
				}
			}
		}
		return ""
	}})
	drafts := LoadConversationDrafts(s.Server.ComposerDraftsFile())
	recovery := NewRecovery(s.Client, s.Server.Device())
	recovery.RestoreInput = drafts.RestoreInput
	recovery.FaultRestarted = places.FaultRestarted
	project := NewProjectDetail(ProjectDetailOptions{
		Client: s.Client, Model: s.Model, Drafts: s.Server.ProjectOptionsFile(), LastProject: lastProject,
		FilterPlace: func(a *App, kind RouteKind, id client.ProjectID) {
			places.SetPlaceFilter(a, kind, PlaceFilter{Project: id})
		},
	})
	start.openBind, start.openOption = project.OpenBind, project.OpenOptionsAt
	pages := places.Screens()
	pages.Start, pages.Project = start.screen(), project.ProjectScreen()
	o := ShellOptions{
		Model: s.Model, Initial: Route{Kind: RouteStart}, Pages: pages,
		Global: map[keys.CommandID]Handler{"conv.new": start.open},
		BottomRight: func(a *App) {
			start.observeReceipts(a)
			places.Observe(a)
			recovery.Observe(a)
			project.BottomDrafts(a)
		},
	}
	maps.Copy(o.Global, recovery.Commands())
	maps.Copy(o.Global, project.ProjectHandlers())
	w := InstallWorkspace(&o, WorkspaceOptions{
		WorkspaceFile: s.Server.WorkspaceFile(), JumpsFile: s.Server.JumpsFile(),
		Client: s.Client, ServerURL: s.Server.URL(), Device: s.Server.Device(), Now: now, Places: places,
		Counts: places.Counts, ShowFailed: places.ShowFailed, FailureHidden: places.FailureHidden,
		Outbox: recovery.OpenOutbox, Peek: peek,
	})
	start.opened = func(ref client.ConvRef) { w.Track(Route{Kind: RouteConversation, Conversation: ref}) }
	saveDetails := func(bool) { w.saveWorkspace() }
	decision := DecisionOptions{
		Client: s.Client, Model: s.Model, Notes: s.Server.NotesFile(), Device: s.Server.Device(), Recovery: recovery,
		Details: w.details, SaveDetails: saveDetails, Now: now, RegisterHint: (*App).hintDecision,
		Evidence: publishedReviewEvidence,
	}
	conversation := ConversationOptions{
		Client: s.Client, Drafts: drafts, Details: w.details, SaveDetails: saveDetails,
		Measure: (*App).ReadingWidth, Now: now, RegisterHint: (*App).hintTarget,
	}
	o.Pages.Assistant = AssistantScreen(conversation)
	attachments.InstallDecision(&decision)
	attachments.InstallConversation(&conversation)
	o.Pages.Decision = DecisionScreen(decision)
	o.Pages.Conversation = ConversationScreen(conversation)
	InstallMetrics(&o, s.Server.MetricsFile(), s.Client, MetricsOptions{
		Places: places, DetailsVisible: w.DetailsVisible, LastProject: lastProject, RegisterHint: (*App).hintTarget,
	})
	InstallCommands(&o, s.Profile)
	return o
}

func publishedReviewEvidence(row client.Decision) (passagehistory.Publication, bool) {
	p, ok := row.Publication()
	if !ok || p.Number > math.MaxInt {
		return passagehistory.Publication{}, false
	}
	return passagehistory.Publication{
		Row: row, Document: p.Document, Number: int(p.Number), Body: &content.ByteSpan{Start: p.Start, End: p.End},
		Previous: passagehistory.Revision{Ref: p.Previous, Basis: p.PreviousBasis},
	}, true
}

func (s *startPage) open(a *App, r Run) {
	target := defaultTarget(r.Route)
	if a.Focus() == SidebarRegion {
		target = r.Target
	}
	project := target.Project
	if target.Conv.Project != "" {
		project = target.Conv.Project
	} else if target.Decision.Project != "" {
		project = target.Decision.Project
	}
	if project != "" && s.attempt.Peek().id == "" && project != s.line.Peek().Project {
		s.choose(startSelection{Project: project})
	}
	alreadyStart := a.Route().Kind == RouteStart
	a.Show(Route{Kind: RouteStart})
	if alreadyStart && s.field != nil && s.attempt.Peek().id == "" {
		field := s.field
		a.ctx.Post(func() {
			if a.Focus() == StageRegion && a.Route().Kind == RouteStart && field == s.field {
				field.BeginInsert()
				field.Focus()
			}
		})
	}
}
