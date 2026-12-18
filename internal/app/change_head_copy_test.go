package app

import (
	"testing"

	"tau/internal/conversations"
)

func TestChangeHeadCopy(t *testing.T) {
	for _, tc := range []struct {
		name   string
		counts conversations.ChangeCounts
		want   string
	}{
		{"waiting", conversations.ChangeCounts{Total: 3, Waiting: true}, "waits on you"},
		{"running takes precedence", conversations.ChangeCounts{Total: 3, Running: 1, Waiting: true}, "1 of 3 running"},
		{"settled", conversations.ChangeCounts{Total: 3, Failed: 1}, "3 conversations"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := changeCountText(tc.counts); got != tc.want {
				t.Errorf("change head = %q; want %q", got, tc.want)
			}
		})
	}
}
