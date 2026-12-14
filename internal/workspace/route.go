package workspace

import (
	"tau/internal/client"
	"tau/internal/metrics"
)

// Route identifies the page, independent of its cursor, focus or current row order.
type Route struct {
	Kind         RouteKind
	Project      client.ProjectID
	Conversation client.ConvRef
	Decision     client.DecisionRef
	Metric       client.MetricName
	Source       client.MetricSource
	Chart        metrics.Key // a RouteChart's complete cut, not just the metric name
}

// RouteKind, SidebarTarget, and Region are saved numeric codes.
type RouteKind uint8

const (
	RouteConnect RouteKind = iota
	RouteStart
	RouteHome
	RouteConversations
	RouteTimeline
	RouteFaults
	RouteProjects
	RouteMetrics
	RouteConversation
	RouteDecision
	RouteProject
	RouteChart
	RouteAssistant
)

type SidebarTarget uint8

const (
	SidebarFind SidebarTarget = iota + 1
	SidebarServer
	SidebarGroup // Project scopes the Open heading, also the stop for a real project item
)

type Region uint8

const (
	StageRegion Region = iota
	SidebarRegion
)

// Item returns the canonical identity used for tracking an open route.
func (r Route) Item() (Route, bool) {
	switch r.Kind {
	case RouteConversation:
		return Route{Kind: r.Kind, Conversation: r.Conversation}, r.Conversation.Project != "" && r.Conversation.ID != 0 && !r.Conversation.IsServerChat()
	case RouteDecision:
		return Route{Kind: r.Kind, Decision: r.Decision}, r.Decision.Project != "" && r.Decision.ID != ""
	case RouteProject:
		return Route{Kind: r.Kind, Project: r.Project}, r.Project != ""
	}
	return Route{}, false
}

func (r Route) ProjectID() client.ProjectID {
	switch r.Kind {
	case RouteConversation:
		return r.Conversation.Project
	case RouteDecision:
		return r.Decision.Project
	default:
		return r.Project
	}
}
