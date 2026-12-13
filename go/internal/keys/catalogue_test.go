package keys_test

import "testing"

func TestFT15LintRejectsAChartKeyCollision(t *testing.T) {
	// Leave both commands correctly scoped; only their normal-mode keys
	// collide. The design must reject the overlap.
	rejectMutant(t,
		`ctx = "chart", seq = "l"`,
		`ctx = "chart", seq = "k"`,
		"KL2 chart.time k in chart/n overlaps chart.strip k in chart/n")
}
