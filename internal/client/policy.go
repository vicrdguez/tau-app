package client

import (
	"cmp"
	"errors"
	"slices"
	"time"
)

const (
	silenceMS        = 45_000
	offlineMS        = 60_000
	labelRetryMS     = 60_000
	conversationsMS  = 10_000
	faultsMS         = 300_000
	decisionMS       = 30_000
	metricsUnknownMS = 30_000
)

func retryMS(failures uint8) int64 {
	if failures >= 5 {
		return 30_000
	}
	return 1000 << failures
}

func later(at Stamp, ms int64) Stamp { return Stamp{Millis: at.Millis + ms, Present: true} }
func due(at, now Stamp) bool         { return at.Present && at.Millis <= now.Millis }
func earlier(a, b Stamp) Stamp {
	if !a.Present || b.Present && b.Millis < a.Millis {
		return b
	}
	return a
}

func metricCadence(r MetricRange) int64 {
	switch r {
	case Hour1:
		return 10_000
	case Hours24:
		return 60_000
	case Days7:
		return 300_000
	default:
		return 0
	}
}

func metricStart(q Query, at Stamp) int64 {
	var span, width int64
	switch q.Range {
	case Hour1:
		span, width = 3_600_000, 60_000
	case Hours24:
		span, width = 86_400_000, 900_000
	case Days7:
		span, width = 604_800_000, 7_200_000
	default:
		return at.Millis
	}
	// Modulo on the local grid. There is always a newest bucket containing now.
	shift := int64(q.OffsetMinutes%1440) * 60_000
	local := ((at.Millis%width+shift)%width + width) % width
	return at.Millis - local + width - span
}

func validConv(ref ConvRef) bool { return ref.Project != "" && ref.ID != 0 }
func validDecision(ref DecisionRef) bool {
	return ref.Project != "" && ref.Project != serverChatProject && ref.ID != ""
}

func indexBy[T any, K comparable](rows []T, key K, get func(T) K) int {
	return slices.IndexFunc(rows, func(row T) bool { return get(row) == key })
}

// withRow changes a published slice without touching its backing array.
func withRow[T any](rows []T, i int, row T) []T {
	if i < 0 {
		out := make([]T, len(rows)+1)
		copy(out, rows)
		out[len(rows)] = row
		return out
	}
	out := slices.Clone(rows)
	out[i] = row
	return out
}

func without[T any](rows []T, i int) []T {
	return slices.Delete(slices.Clone(rows), i, i+1)
}

func compareEntryID(a Entry, b EntryID) int { return cmp.Compare(a.ID, b) }
func sortEntries(es []Entry) {
	slices.SortFunc(es, func(a, b Entry) int { return compareEntryID(a, b.ID) })
}
func compareBlock(a, b Block) int {
	if c := cmp.Compare(a.Entry, b.Entry); c != 0 {
		return c
	}
	return cmp.Compare(a.Index, b.Index)
}

func replyRefusal(r wireReply) Refusal {
	if r.kind == wireRefused {
		return Refusal{r.code, r.message}
	}
	return Refusal{}
}

// Never display a raw transport error. wireProtocolError holds only validated facts.
func failureMessage(errs ...error) string {
	for _, err := range errs {
		var protocol wireProtocolError
		if errors.As(err, &protocol) {
			return protocol.Error()
		}
		if err != nil {
			return "No reply from the server."
		}
	}
	return ""
}

func retryDelay(now time.Time, at Stamp) time.Duration {
	return max(0, time.Duration(at.Millis-now.UnixMilli())*time.Millisecond)
}
