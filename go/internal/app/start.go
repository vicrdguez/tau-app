package app

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
	"tau/go/internal/keys"
	"tau/go/internal/local"
)

type startWith struct {
	Workflow client.ExtensionID `json:"workflow,omitempty"`
	Model    client.ModelID     `json:"model,omitempty"`
	Thinking string             `json:"thinking,omitempty"`
}

type startSelection struct {
	Project client.ProjectID `json:"project"`
	startWith
}

type startDraft struct {
	startSelection
	Text                   string               `json:"text"`
	AttachmentProject      client.ProjectID     `json:"attachmentProject,omitempty"`
	Attachments            []client.SnapshotRef `json:"attachments,omitempty"`
	Create                 client.WriteID       `json:"create,omitempty"`
	AttachmentConversation client.ConvRef       `json:"attachmentConversation,omitempty"`
}

// local.Start is shared with DemoProfile: lastProject is a project ID,
// lastWorkflow maps project IDs to {workflow} or {model, thinking}, and
// startDraft is null or {project, workflow|model, thinking?, text, …}.
// Snapshot receipts, when present, belong to attachmentProject.
type startDocument struct {
	LastProject  client.ProjectID               `json:"lastProject"`
	LastWorkflow map[client.ProjectID]startWith `json:"lastWorkflow"`
	StartDraft   *startDraft                    `json:"startDraft"`
}

type startBlock uint8

const (
	startReady startBlock = iota
	startLoading
	startNoProjects
	startChooseProject
	startNoModels
	startMissing
	startOptions
	startUnavailable
)

type startLine struct {
	startSelection
	block      startBlock
	diagnostic string
	option     client.OptionKey
}

type startAttempt struct {
	id        client.WriteID
	selection startSelection
	owner     *regionState
	field     FieldSnapshot
}

type startPage struct {
	PairedSession
	doc          startDocument
	intent       *ui.Signal[startSelection]
	line         *ui.Memo[startLine]
	writeReady   *ui.Memo[bool]
	attempt      *ui.Signal[startAttempt]
	failure      *ui.Signal[string]
	saveError    *ui.Signal[string]
	attachments  *ui.Signal[[]client.SnapshotRef]
	attachmentUI *AttachmentUI
	reset        *ui.Signal[uint64]
	drawn        startLine
	keyLine      *startLine // non-nil while ModalField dispatches a native event
	pickerCaret  *FieldSnapshot
	field        *ModalField
	readError    bool

	// Destinations and receipt tracking belong to the paired workspace.
	openBind   func(*App)
	openOption func(*App, client.ProjectID, client.OptionKey)
	opened     func(client.ConvRef)
}

func newStartPage(s PairedSession) *startPage {
	p := &startPage{PairedSession: s}
	data, err := s.Server.Read(local.Start)
	if err == nil && data != nil {
		err = json.Unmarshal(data, &p.doc)
	}
	var picked startSelection
	if err == nil && p.doc.StartDraft != nil {
		picked = p.doc.StartDraft.startSelection
	}
	p.intent = ui.NewSignal(picked)
	p.attempt = ui.NewSignal(startAttempt{})
	p.failure = ui.NewSignal("")
	p.saveError = ui.NewSignal("")
	p.reset = ui.NewSignal(uint64(0))
	if err != nil {
		p.readError = true
		p.doc = startDocument{}
		p.saveError.Set("Cannot read the saved Start draft. Changes cannot be saved on this device.")
	}
	var attachments []client.SnapshotRef
	if draft := p.doc.StartDraft; draft != nil {
		attachments = draft.Attachments
	}
	p.attachments = ui.NewSignalFunc(attachments, slices.Equal)
	p.line = s.Model.Select(func(m *client.Model) startLine { return p.selection(m, p.intent.Get()) })
	p.writeReady = s.Model.Select((*client.Model).WriteReady)
	return p
}

func (s *startPage) selection(m *client.Model, picked startSelection) startLine {
	v := startLine{startSelection: picked}
	if !m.ProjectsAt.Present {
		v.block = startLoading
		return v
	}
	if len(m.Projects) == 0 {
		v.block = startNoProjects
		return v
	}
	project := picked.Project
	if project == "" {
		project = s.doc.LastProject
	}
	i := slices.IndexFunc(m.Projects, func(p client.Project) bool { return p.ID == project })
	if i < 0 && picked.Project == "" && len(m.Projects) == 1 {
		i = 0
	}
	if i < 0 {
		v.startSelection = startSelection{}
		v.block = startChooseProject
		return v
	}
	p := m.Projects[i]
	v.Project = p.ID
	workflows := eligibleWorkflows(p, m.Extensions)
	if picked.Project != p.ID || picked.startWith == (startWith{}) {
		v.startWith = s.doc.LastWorkflow[p.ID]
		if v.startWith.Workflow == "" && v.startWith.Model == "" && len(workflows) == 1 {
			v.Workflow = workflows[0]
		}
	}
	if v.Workflow != "" {
		switch {
		case slices.Contains(p.Extensions, client.ProjectExtension{ID: v.Workflow, Missing: true}):
			v.block, v.diagnostic = startMissing, "missing on the server"
		case !m.ExtensionsAt.Present:
			v.block = startLoading
		case !slices.Contains(workflows, v.Workflow):
			v.block, v.diagnostic = startUnavailable, "not a workflow in this project"
		case p.OptionsRefusal.Code != "":
			v.block, v.diagnostic = startUnavailable, "cannot read workflow options"
		case !p.OptionsAt.Present:
			v.block = startLoading
		default:
			v.diagnostic, v.option = startOptionErrors(p, v.Workflow)
			if v.diagnostic != "" {
				v.block = startOptions
			}
		}
		return v
	}
	switch {
	case !m.ModelsAt.Present:
		v.block = startLoading
	case len(m.Models) == 0:
		v.block = startNoModels
	case v.Model == "":
		v.Model, v.Thinking = m.Models[0].ID, "off"
	case !slices.ContainsFunc(m.Models, func(row client.ModelInfo) bool { return row.ID == v.Model }):
		v.block, v.diagnostic = startUnavailable, "model not listed by the server"
	}
	if v.Thinking == "" {
		v.Thinking = "off"
	}
	return v
}

func eligibleWorkflows(p client.Project, extensions []client.Extension) []client.ExtensionID {
	var rows []client.ExtensionID
	for _, e := range p.Extensions {
		if !e.Missing && slices.Contains(extensions, client.Extension{ID: e.ID, Workflow: true}) {
			rows = append(rows, e.ID)
		}
	}
	return rows
}

func startOptionErrors(p client.Project, workflow client.ExtensionID) (string, client.OptionKey) {
	var first client.OptionKey
	var missing, invalid []string
	for _, problem := range p.OptionErrors {
		if problem.Extension != workflow {
			continue
		}
		key := startOptionKey(problem)
		if first.Extension == "" {
			first = key
		}
		name := key.Name
		if name == "" {
			name = "workflow options"
		}
		dst := &invalid
		if problem.Keyword == "required" || problem.Message == "missing" {
			dst = &missing
		}
		if !slices.Contains(*dst, name) {
			*dst = append(*dst, name)
		}
	}
	var words []string
	if len(missing) != 0 {
		words = append(words, "needs options: "+strings.Join(missing, ", "))
	}
	if len(invalid) != 0 {
		words = append(words, "options don't fit: "+strings.Join(invalid, ", "))
	}
	return strings.Join(words, " · "), first
}

func startOptionKey(problem client.OptionError) client.OptionKey {
	name, _, _ := strings.Cut(strings.TrimPrefix(problem.Path, "/"), "/")
	name = strings.NewReplacer("~1", "/", "~0", "~").Replace(name)
	return client.OptionKey{Extension: problem.Extension, Name: name}
}

func (s *startPage) shown() startLine {
	if s.keyLine != nil {
		return *s.keyLine
	}
	return s.drawn
}

func (s *startPage) save() bool {
	if s.readError {
		return false
	}
	b, err := json.Marshal(s.doc)
	if err == nil {
		err = s.Server.Write(local.Start, b)
	}
	if err != nil {
		s.saveError.Set("Cannot save the Start draft on this device.")
		return false
	}
	s.saveError.Set("")
	return true
}

func (s *startPage) keep(pick startSelection, text string) bool {
	if s.doc.StartDraft == nil {
		s.doc.StartDraft = &startDraft{}
	}
	s.doc.StartDraft.startSelection, s.doc.StartDraft.Text = pick, text
	return s.save()
}

// setAttachments is the handoff for the attachment unit after snapshot receipts.
// The Start draft keeps them across pickers, refusals, and unknown create outcomes.
func (s *startPage) setAttachments(project client.ProjectID, refs []client.SnapshotRef) bool {
	if s.attempt.Peek().id != "" || s.field == nil || len(refs) != 0 && project != s.line.Peek().Project {
		return false
	}
	before := s.doc.StartDraft
	var draft startDraft
	if before != nil {
		draft = *before
	}
	if len(refs) == 0 {
		project = ""
	}
	draft.AttachmentProject, draft.Attachments = project, slices.Clone(refs)
	s.doc.StartDraft = &draft
	if !s.keep(s.line.Peek().startSelection, s.field.Snapshot().Text) {
		s.doc.StartDraft = before
		return false
	}
	s.attachments.Set(draft.Attachments)
	return true
}

func (s *startPage) choose(pick startSelection) {
	s.intent.Set(pick)
	if s.field != nil {
		s.keep(s.line.Peek().startSelection, s.field.Snapshot().Text)
	} else if draft := s.doc.StartDraft; draft != nil {
		s.keep(s.line.Peek().startSelection, draft.Text)
	}
}

func (s *startPage) screen() Screen {
	return Screen{Ctx: keys.Start, Mode: keys.Insert, View: s.view, Why: s.why,
		Run: map[keys.CommandID]Handler{
			"peek":           s.peek,
			"start.send":     s.send,
			"start.project":  func(a *App, _ Run) { s.projectPicker(a) },
			"start.workflow": func(a *App, _ Run) { s.workflowPicker(a) },
			"yank.clipboard": s.yankClipboard,
		}}
}

func (s *startPage) why(a *App, r Run) string {
	switch r.Command {
	case "yank.clipboard":
		return s.whyYankClipboard(a, r)
	case "start.send", "start.project", "start.workflow":
		if s.attempt.Get().id != "" {
			return "starting…"
		}
		line := s.line.Get()
		if r.Command == "start.send" {
			if line.block == startLoading {
				return "Nothing received yet"
			}
			if line.block == startReady && !s.writeReady.Get() {
				return "offline · start when connected"
			}
		}
		if r.Command == "start.workflow" && line.Project == "" {
			return "choose a project first"
		}
		if r.Command == "start.project" && line.block == startNoProjects {
			return "No projects yet"
		}
	}
	return ""
}

func (s *startPage) send(a *App, r Run) {
	if r.Repeat || s.attempt.Peek().id != "" || s.field == nil {
		return
	}
	v := s.shown()
	switch v.block {
	case startChooseProject:
		s.projectPicker(a)
		return
	case startNoProjects:
		if s.openBind != nil {
			s.openBind(a)
		} else {
			a.Say("No projects yet")
		}
		return
	case startOptions:
		s.goToOption(a, v)
		return
	case startMissing:
		a.Say("the server has no code for " + string(v.Workflow))
		return
	case startLoading:
		a.Say("Nothing received yet")
		return
	case startNoModels:
		a.Say("bare agent · no models on the server")
		return
	case startUnavailable:
		a.Say(v.diagnostic)
		return
	}
	field := s.field.Snapshot()
	write := client.Start{Project: v.Project, Workflow: v.Workflow, Model: v.Model, Thinking: v.Thinking, Text: field.Text}
	if draft := s.doc.StartDraft; draft != nil && len(draft.Attachments) != 0 {
		if draft.AttachmentProject != v.Project {
			a.Say("The draft's attachments belong to " + string(draft.AttachmentProject))
			return
		}
		if draft.AttachmentConversation.ID != 0 {
			a.Say("A conversation was created · recover its first input in Outbox")
			return
		}
		var err error
		write.Snapshots, err = s.attachmentSlot(draft.AttachmentProject).read(draft.Attachments)
		if err != nil {
			a.Say(err.Error())
			return
		}
	}
	if strings.TrimSpace(write.Text) == "" && len(write.Snapshots) == 0 {
		return
	}
	if len(write.Text) > 1<<20 {
		a.Say("Over 1 MiB · nothing was sent")
		return
	}
	// A newer catalogue can veto the drawn identity, but must not replace it.
	m := s.Model.Peek()
	if latest := s.selection(&m, v.startSelection); latest.block != startReady || latest.startSelection != v.startSelection {
		a.Say("Start selection changed · check the start line")
		return
	}
	if !s.keep(v.startSelection, field.Text) {
		return
	}
	id, err := s.Client.Send(write)
	if err != nil {
		a.Say(err.Error())
		failure := s.Model.Peek().WriteFailure
		if failure.Option.Extension != "" && failure.Project == v.Project {
			v.option = startOptionKey(failure.Option)
			s.goToOption(a, v)
		}
		return
	}
	s.doc.StartDraft.Create = id
	s.save()
	s.failure.Set("")
	s.attempt.Set(startAttempt{id, v.startSelection, a.page.Peek(), field})
	// Keep the stage's navigation keys usable while the field is read-only.
	a.page.Peek().host.Focus(ui.FocusOptions{PreventScroll: true})
	a.SetScope(StageRegion, keys.Start, keys.Normal)
}

func startNoReply(project client.ProjectID) string {
	return "? No reply · a conversation may have been created; it would show as empty conversation in " + string(project)
}

func (s *startPage) goToOption(a *App, line startLine) {
	if s.openOption != nil {
		s.openOption(a, line.Project, line.option)
	} else {
		a.Say(line.diagnostic)
	}
}

func (s *startPage) observe(app *App) {
	s.observeAttachmentStart()
	var restored client.WriteID
	if draft := s.doc.StartDraft; draft != nil {
		restored = draft.Create
	}
	outcome := s.Model.Select(func(m *client.Model) client.Pending {
		id := s.attempt.Get().id
		if id == "" {
			id = restored
		}
		for _, row := range m.Outbox {
			if row.ID == id {
				return row
			}
		}
		return client.Pending{}
	})
	ui.Watch(outcome.Get, func(p, _ client.Pending) {
		if p.ID == "" || p.State == client.WriteSending {
			return
		}
		attempt := s.attempt.Peek()
		if p.ID == restored {
			restored = ""
			if attempt.id == "" && p.State == client.WriteUnknown {
				s.failure.Set(startNoReply(p.Conv.Project))
			}
			return
		}
		if attempt.id != p.ID {
			return
		}
		current := app.page.Peek() == attempt.owner && app.Focus() == StageRegion
		if len(s.attachments.Peek()) != 0 {
			switch p.State {
			case client.WriteUnknown:
				s.attempt.Set(startAttempt{})
				s.failure.Set(startNoReply(p.Conv.Project))
			case client.WriteRefused:
				s.attempt.Set(startAttempt{})
				s.failure.Set("Start refused · " + p.Refusal.Message)
			}
			return
		}
		s.attempt.Set(startAttempt{})
		switch p.State {
		case client.WriteDone:
			if p.Started.ID == 0 {
				return
			}
			if s.opened != nil {
				s.opened(p.Started)
			}
			s.doc.LastProject = attempt.selection.Project
			if s.doc.LastWorkflow == nil {
				s.doc.LastWorkflow = make(map[client.ProjectID]startWith)
			}
			s.doc.LastWorkflow[s.doc.LastProject] = attempt.selection.startWith
			s.doc.StartDraft = nil
			s.attachments.Set(nil)
			s.save()
			s.reset.Set(s.reset.Peek() + 1)
			if current {
				app.Show(Route{Kind: RouteConversation, Conversation: p.Started})
			}
		case client.WriteUnknown:
			s.failure.Set(startNoReply(attempt.selection.Project))
		case client.WriteRefused:
			if p.Refusal.Code == "options_invalid" {
				s.failure.Set(fmt.Sprintf("%s can't start: its options are not all set or don't fit", attempt.selection.Workflow))
				if current {
					line := s.line.Peek()
					if p.OptionProblem.Extension != "" {
						line.option = startOptionKey(p.OptionProblem)
					}
					s.goToOption(app, line)
				}
			} else {
				s.failure.Set("Start refused · " + p.Refusal.Message)
			}
		}
		if current && p.State != client.WriteDone {
			s.resumeField(app, attempt.field)
		}
	})
}
