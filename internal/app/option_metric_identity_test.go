package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/local"
	"tau/internal/metrics"
)

func TestIdentityChartKey(t *testing.T) {
	s := placeServer(t)
	const legacyKey = `{"project":"alpha","metric":"legacy","range":"7d"}`
	writeIdentityDoc(t, s, local.Metrics, `{"pins":[{"metric":"legacy","project":"alpha"}],"unpinned":null}`)
	m := newMetricsPage(s.MetricsFile(), metricsOptions{})
	if got := m.SelectedPin(); got != legacyKey {
		t.Fatalf("legacy pin without a range: %q, want %q", got, legacyKey)
	}
	c, err := metrics.Key(`{"plot":{"mark":"line","stat":"mean"},"filters":{"z":"false","n":9.007199254740993e15,"a":false},"by":"worker","range":"24h","metric":"work","project":"alpha"}`).Decode()
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Key(); got != identityChartKey {
		t.Fatalf("chart key = %s\nwant %s", got, identityChartKey)
	}
	m.open(c, "")
	m.Run("chart.pin", 0, 1, "")
	same := metrics.Chart{Project: "alpha", Metric: "work", Range: client.Hours24, By: "worker", Plot: metrics.Plot{Stat: "mean", Mark: "line"}}
	same = same.WithFilter("a", client.Scalar{Kind: client.BoolScalar}).
		WithFilter("n", client.Scalar{Kind: client.NumberScalar, Number: "9007199254740993.00"}).
		WithFilter("z", client.Scalar{Kind: client.StringScalar, Text: "false"})
	m.open(same, "")
	m.Run("chart.pin", 0, 1, "")
	requireIdentityDoc(t, s, local.Metrics, `{"pins":[`+legacyKey+`,`+identityChartKey+`],"unpinned":null}`)
	m = newMetricsPage(s.MetricsFile(), metricsOptions{})
	if got := m.visiblePins(); len(got) != 2 || got[0].Key() != legacyKey || got[1].Key() != identityChartKey {
		t.Fatalf("reopened pin identities/order: %+v", got)
	}
}

func TestIdentityOptionDrafts(t *testing.T) {
	s := placeServer(t)
	token := client.Option{Key: client.OptionKey{Extension: "z", Name: "token"}, Type: "string", Format: "secret"}
	quota := client.Option{Key: client.OptionKey{Extension: "a", Name: "quota"}, Type: "integer"}
	enabled := client.Option{Key: client.OptionKey{Extension: "a", Name: "enabled"}, Type: "boolean"}
	mode := client.Option{Key: client.OptionKey{Extension: "z", Name: "mode"}, Type: "string", Default: client.Scalar{Kind: client.StringScalar, Text: "auto"}}
	options := []client.Option{token, quota, enabled, mode}
	m := ui.NewStore(client.Model{Projects: []client.Project{{ID: testProject, Options: options, OptionsAt: client.Stamp{Present: true}}}})
	tt, a, p := projectMount(t, m, s, nil, RouteProject)
	target := func(op client.Option) Target { return Target{Project: testProject, Option: op.Key} }
	const secret = "synthetic-secret-value"
	p.draft(a, testProject, token, client.Scalar{Kind: client.StringScalar, Text: secret})
	raw, err := s.Read(local.ProjectOptions)
	if err != nil || raw != nil {
		t.Fatalf("secret edit created a document: %s, %v", raw, err)
	}
	tt.Frame()
	projectText(t, tt, "set · hidden")

	options = slices.Clone(options)
	options[0].Format = ""
	m.Update(func(m *client.Model) {
		m.Projects = []client.Project{{ID: testProject, Options: options, OptionsAt: client.Stamp{Present: true}}}
	})
	tt.Frame()
	if !tt.HasExactText("hidden") || tt.HasText(secret) {
		t.Fatal("the plain-schema row should still mask a secret-origin draft")
	}
	a.SetTarget(StageRegion, target(token))
	tt.Frame()
	projectKey(tt, ui.KeyI)
	if tt.TextInputState().Active || !strings.Contains(a.echo.Peek(), "reset the hidden draft first") {
		t.Fatal("the plain editor must not open on a secret-origin draft")
	}
	p.saveOptions(a, Run{Route: Route{Kind: RouteProject, Project: testProject}})
	if !strings.Contains(a.echo.Peek(), "no longer available") {
		t.Fatalf("secret-origin draft was not rejected under the plain schema: %q", a.echo.Peek())
	}

	// An unrelated plain edit forces a disk save under the new schema.
	p.resetOption(a, Run{Target: target(mode)})
	p.draft(a, testProject, quota, client.Scalar{Kind: client.NumberScalar, Number: "9007199254740993"})
	p.draft(a, testProject, enabled, client.Scalar{Kind: client.BoolScalar, Bool: true})
	const want = `{"drafts":[{"project":"render-core","extension":"a","key":"enabled","value":{"Kind":3,"Text":"","Bool":true,"Number":""}},` +
		`{"project":"render-core","extension":"a","key":"quota","value":{"Kind":4,"Text":"","Bool":false,"Number":"9007199254740993"}},` +
		`{"project":"render-core","extension":"z","key":"mode","value":{"Kind":1,"Text":"","Bool":false,"Number":""}}]}`
	requireIdentityDoc(t, s, local.ProjectOptions, want)
	tt.Close()
	tt, a, p = projectMount(t, m, s, nil, RouteProject)
	projectText(t, tt, "3 not saved", "9007199254740993", "default auto")
	if !tt.HasExactText("on") || tt.HasExactText("hidden") || tt.HasText(secret) {
		t.Fatal("reopened options lost the boolean draft or restored the secret")
	}
	plain := options[0]
	p.draft(a, testProject, plain, client.Scalar{Kind: client.StringScalar, Text: "public"})
	requireIdentityDoc(t, s, local.ProjectOptions, strings.TrimSuffix(want, `]}`)+`,{"project":"render-core","extension":"z","key":"token","value":{"Kind":2,"Text":"public","Bool":false,"Number":""}}]}`)

	const bad = `{"drafts":[{"project":"render-core","extension":"a","key":"enabled","value":true}]}`
	tt.Close()
	writeIdentityDoc(t, s, local.ProjectOptions, bad)
	tt, a, p = projectMount(t, m, s, nil, RouteProject)
	projectText(t, tt, "Option drafts on this device couldn't be read.")
	p.resetOption(a, Run{Target: target(mode)})
	if p.DraftCount(a) != 1 {
		t.Fatal("unreadable option document should not prevent an in-memory edit")
	}
	requireIdentityDoc(t, s, local.ProjectOptions, bad)
}
