package figure

import (
	"math"
	"testing"
)

func TestInlineRendition(t *testing.T) {
	for _, tc := range []struct {
		name          string
		size          Size
		physicalWidth float32
		longest       int
	}{
		{"retina column retains source", Size{1280, 800}, 840 * 2, 1280},
		{"narrow column", Size{1280, 800}, 319.25 * 2, 639},
		{"small bitmap is not enlarged", Size{96, 48}, 840 * 2, 96},
		{"portrait is sized from width", Size{600, 1200}, 249 * 2, 996},
		{"long edge bound", Size{512, 8192}, 840 * 2, 4096},
		{"pixel budget", Size{4096, 4096}, 4096, 2048},
		{"one pixel column", Size{400, 80}, .5, 1},
		{"unmeasured", Size{400, 80}, 0, 0},
		{"empty source", Size{}, 100, 0},
		{"not finite", Size{400, 80}, float32(math.Inf(1)), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := InlineRendition(tc.size, tc.physicalWidth); got != tc.longest {
				t.Fatalf("longest decode edge = %d, want %d", got, tc.longest)
			}
		})
	}
}
