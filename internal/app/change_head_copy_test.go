package app

import "testing"

func TestChangeHeadCopy(t *testing.T) {
	for _, tc := range []struct {
		name   string
		counts changeCounts
		want   string
	}{
		{"waiting", changeCounts{Total: 3, Waiting: true}, "waits on you"},
		{"running takes precedence", changeCounts{Total: 3, Running: 1, Waiting: true}, "1 of 3 running"},
		{"settled", changeCounts{Total: 3, Failed: 1}, "3 conversations"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := changeCountText(tc.counts); got != tc.want {
				t.Errorf("change head = %q; want %q", got, tc.want)
			}
		})
	}
}
