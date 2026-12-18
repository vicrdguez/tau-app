package workspace

import (
	"bytes"
	"encoding/json"

	"tau/internal/client"
	"tau/internal/conversations"
)

// Preferences accompany the groups on disk. The shell supplies the default
// width and clamps it to the native layout before using a decoded width.
type Preferences struct {
	SidebarVisible bool    `json:"sidebarVisible"`
	SidebarWidth   float32 `json:"sidebarWidth"`
	DetailsVisible bool    `json:"detailsVisible"`
}

// Older workspaces omit expansion choices, folded, cursor and last label.
type workspaceSnapshot[T comparable] struct {
	Preferences
	Groups []groupSnapshot[T] `json:"groups"`
}
type groupSnapshot[T comparable] struct {
	Project       client.ProjectID        `json:"project"`
	Items         []itemSnapshot[T]       `json:"items"`
	Folded        bool                    `json:"folded,omitempty"`
	ExpandedRoots []client.ConversationID `json:"expandedRoots,omitempty"`
}
type itemSnapshot[T comparable] struct {
	Kind   string          `json:"kind"`
	ID     json.RawMessage `json:"id,omitempty"`
	Cursor *T              `json:"cursor,omitempty"`
	Label  string          `json:"label,omitempty"`
}

func decode(raw []byte, dst any) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(dst) == nil
}

func DecodeState[T comparable](raw []byte, defaultWidth float32) (State[T], Preferences, bool) {
	state := workspaceSnapshot[T]{Preferences: Preferences{SidebarVisible: true, SidebarWidth: defaultWidth}}
	if !decode(raw, &state) {
		return State[T]{}, Preferences{}, false
	}
	var groups []openGroup[T]
	seenProjects := map[client.ProjectID]bool{}
	seenItems := map[Route]bool{}
	for _, g := range state.Groups {
		if g.Project == "" || seenProjects[g.Project] || len(g.Items) == 0 {
			return State[T]{}, Preferences{}, false
		}
		seenProjects[g.Project] = true
		seenRoots := make(map[client.ConversationID]bool, len(g.ExpandedRoots))
		for _, id := range g.ExpandedRoots {
			if id == 0 || seenRoots[id] {
				return State[T]{}, Preferences{}, false
			}
			seenRoots[id] = true
		}
		group := openGroup[T]{project: g.Project, folded: g.Folded, expandedRoots: g.ExpandedRoots}
		for _, item := range g.Items {
			var r Route
			switch item.Kind {
			case "conversation":
				ref := client.ConvRef{Project: g.Project}
				if json.Unmarshal(item.ID, &ref.ID) != nil {
					return State[T]{}, Preferences{}, false
				}
				r = Route{Kind: RouteConversation, Conversation: ref}
			case "decision":
				ref := client.DecisionRef{Project: g.Project}
				if json.Unmarshal(item.ID, &ref.ID) != nil {
					return State[T]{}, Preferences{}, false
				}
				r = Route{Kind: RouteDecision, Decision: ref}
			case "project":
				if len(item.ID) != 0 {
					return State[T]{}, Preferences{}, false
				}
				r = Route{Kind: RouteProject, Project: g.Project}
			default:
				return State[T]{}, Preferences{}, false
			}
			if _, ok := r.Item(); !ok || seenItems[r] {
				return State[T]{}, Preferences{}, false
			}
			seenItems[r] = true
			label := conversations.FullLabel(item.Label)
			if r.Kind != RouteConversation {
				label = conversations.ShortLabel(label)
			}
			i := openItem[T]{route: r, label: label}
			if item.Cursor != nil {
				i.cursor = *item.Cursor
			}
			group.items = append(group.items, i)
		}
		groups = append(groups, group)
	}
	return State[T]{groups: groups}, state.Preferences, true
}

func (w *State[T]) Encode(prefs Preferences) ([]byte, error) {
	var zero T
	s := workspaceSnapshot[T]{Preferences: prefs, Groups: make([]groupSnapshot[T], 0, len(w.groups))}
	for _, g := range w.groups {
		group := groupSnapshot[T]{Project: g.project, Folded: g.folded, ExpandedRoots: g.expandedRoots}
		for _, i := range g.items {
			item := itemSnapshot[T]{Label: i.label}
			switch i.route.Kind {
			case RouteConversation:
				item.Kind = "conversation"
				item.ID, _ = json.Marshal(i.route.Conversation.ID)
			case RouteDecision:
				item.Kind = "decision"
				item.ID, _ = json.Marshal(i.route.Decision.ID)
			case RouteProject:
				item.Kind = "project"
			}
			if i.cursor != zero {
				item.Cursor = &i.cursor
			}
			group.Items = append(group.Items, item)
		}
		s.Groups = append(s.Groups, group)
	}
	return json.Marshal(s)
}
