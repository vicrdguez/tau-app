package keys_test

import "testing"

func TestFT15LintRejectsAChartKeyCollision(t *testing.T) {
	// Leave both commands correctly scoped; only their normal-mode keys
	// collide. This must fail the base map, not the override policy.
	rejectMutant(t,
		`ctx = "chart", seq = "l", shadows = "parent"`,
		`ctx = "chart", seq = "k", shadows = "parent"`,
		"KL2 chart.time k in chart/n overlaps chart.strip k in chart/n")
}
