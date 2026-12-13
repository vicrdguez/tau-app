package app

import (
	"math"
	"testing"
)

func TestTurnSpanCopy(t *testing.T) {
	for _, tc := range []struct {
		ms   int64
		want string
	}{
		{0, "0.0 s"}, {9999, "9.9 s"}, {10000, "10 s"}, {59900, "59 s"}, {60000, "1 m"},
		{3600000, "1 h 0 m"}, {86399000, "23 h 59 m"}, {86400000, "1 d 0 h"},
		{604800000, "7 d"}, {1036800000, "12 d"}, {math.MaxInt64, "106751991167 d"},
	} {
		if got := span(tc.ms); got != tc.want {
			t.Errorf("span(%d) = %q, want %q", tc.ms, got, tc.want)
		}
	}
}

func TestTurnVerbCopy(t *testing.T) {
	for _, head := range []uint64{9, 25} {
		if got := summaryCopy(head, 42000); got != "Boogied for 42 s" {
			t.Errorf("head %d: %q", head, got)
		}
	}
	for _, tc := range []struct {
		now    int64
		motion bool
		want   string
	}{
		{64000, true, "Boogieing…"}, {68000, true, "Befuddling…"},
		{64000, false, "Boogieing…"}, {68000, false, "Boogieing…"},
	} {
		if got := workingVerb(9, tc.motion, tc.now); got != tc.want {
			t.Errorf("working verb at %d ms, motion %v: %q", tc.now, tc.motion, got)
		}
	}
}
