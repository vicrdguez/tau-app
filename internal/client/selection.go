package client

import "slices"

// EligibleWorkflows returns the project's present workflow extensions in
// project order. It does not check option readiness or choose a default.
func (m *Model) EligibleWorkflows(p Project) []ExtensionID {
	var workflows []ExtensionID
	for _, e := range p.Extensions {
		if !e.Missing && slices.Contains(m.Extensions, Extension{ID: e.ID, Workflow: true}) {
			workflows = append(workflows, e.ID)
		}
	}
	return workflows
}

// DecisionChoices returns the choices for ref in snapshot order. It does
// not indicate whether the decision can be answered.
func (m *Model) DecisionChoices(ref DecisionRef) []Choice {
	var out []Choice
	for _, c := range m.Choices {
		if c.Decision == ref {
			out = append(out, c)
		}
	}
	return out
}
