package app

import (
	"slices"

	"tau/go/internal/client"
)

// Pages with their own decision stops keep their local motions. The workspace
// fallback walks the same oldest-first inbox as "next decision" from the
// decision pinned at the first key, never from an unrelated stage cursor.
func cycleInboxDecision(a *App, r Run) {
	m := a.Model.Peek()
	open := openDecisions(&m)
	if len(open) == 0 {
		a.Say("Nothing needs you")
		return
	}
	at := slices.IndexFunc(open, func(d client.Decision) bool { return d.Ref == r.Target.Decision })
	if at < 0 {
		at = 0
	} else {
		step := int(max(1, r.Count)%uint32(len(open))) * workspaceDirection(r)
		at = (at + step + len(open)) % len(open)
	}
	a.Show(Route{Kind: RouteDecision, Decision: open[at].Ref})
}

func followWorkspaceLink(a *App, r Run) {
	m, t := a.Model.Peek(), r.Target
	if t.Decision.ID != "" {
		for _, rows := range [][]client.Decision{m.Inbox, m.Decisions} {
			if i := slices.IndexFunc(rows, func(d client.Decision) bool { return d.Ref == t.Decision }); i >= 0 && rows[i].Conv.ID != 0 {
				a.Show(Route{Kind: RouteConversation, Conversation: rows[i].Conv})
				return
			}
		}
	} else if t.Task != 0 {
		for _, p := range m.Projects {
			if p.ID != t.Project {
				continue
			}
			if i := slices.IndexFunc(p.Faults, func(f client.Fault) bool { return f.Task == t.Task }); i >= 0 {
				f := p.Faults[i]
				if f.Decision.ID != "" {
					a.Show(Route{Kind: RouteDecision, Decision: f.Decision})
					return
				}
				if f.Conv.ID != 0 {
					a.Show(Route{Kind: RouteConversation, Conversation: f.Conv})
					return
				}
			}
			break
		}
	}
	a.Say("no linked object at the cursor")
}
