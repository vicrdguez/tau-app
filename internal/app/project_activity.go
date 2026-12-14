package app

import (
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
)

const activityStale = "out of date"

func directoryStatus(m *client.Model) string {
	if m.ProjectsCurrent() {
		return ""
	}
	if m.ProjectsAt.Present {
		return "Project directory " + activityStale
	}
	return "Waiting for project directory"
}

func directoryPickerStatus(model *ui.Store[client.Model]) func(string) string {
	status := model.Select(directoryStatus)
	return func(string) string { return status.Get() }
}

// Receipt is evidence of held data, not evidence that it is still current.
// Global views require a resolved directory; a project filter only needs its
// own list, unless that project is absent and the directory must settle it.
type placeReadiness struct{ received, current bool }

func placeData(m *client.Model, kind RouteKind, id client.ProjectID) placeReadiness {
	directory := placeReadiness{m.ProjectsAt.Present, m.ProjectsCurrent()}
	if kind == RouteProjects || len(m.Projects) == 0 {
		return directory
	}
	out := placeReadiness{current: directory.current}
	for _, p := range m.Projects {
		if id != "" && p.ID != id {
			continue
		}
		var r placeReadiness
		switch kind {
		case RouteConversations:
			r = placeReadiness{p.ConversationsAt.Present, m.ConversationsCurrent(p.ID)}
		case RouteFaults:
			r = placeReadiness{p.FaultsAt.Present, m.FaultsCurrent(p.ID)}
		case RouteTimeline:
			r = placeReadiness{p.Timeline.ReceivedAt.Present, m.EventsCurrent(p.ID)}
		}
		if id != "" {
			return r
		}
		out.received = out.received || r.received
		out.current = out.current && r.current
	}
	if id != "" {
		return directory
	}
	return out
}

type eventDemand struct {
	project client.ProjectID // empty means all when active
	active  bool
}

// Each mounted consumer owns its own release. Post changes outside the UI
// effect/cleanup: the client publishes to the model on the UI thread. Do not
// key the subscription on link state or discovery; it survives reconnects and
// includes new projects while the view is visible.
func mountEventDemand(ctx *ui.Context, c *client.Client, read func() eventDemand) {
	if c == nil {
		return
	}
	var held eventDemand
	var release func()
	mounted := true
	ui.Watch(read, func(next, _ eventDemand) {
		ctx.Post(func() {
			if !mounted || read() != next || held == next {
				return
			}
			old := release
			held, release = next, nil
			if next.active {
				release = c.WatchEvents(next.project)
			}
			if old != nil {
				old()
			}
		})
	})
	ui.OnCleanup(func() {
		mounted = false
		if release != nil {
			ctx.Post(release)
		}
	})
}
