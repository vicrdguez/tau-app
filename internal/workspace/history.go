package workspace

import (
	"encoding/json"
	"slices"
)

const jumpLimit = 100 // keymap.toml [meta].jumplist_size

type Spot[T comparable] struct {
	Route  Route  `json:"route"`
	Target T      `json:"target"`
	Region Region `json:"region,omitempty"`
}

// History includes the live end (when Next is past the last entry). Starting
// a walk can capture the live stop so Forward has somewhere to return to.
type History[T comparable] struct {
	spots []Spot[T]
	next  int
}

// JumpList is a detached view for a picker and the on-disk representation.
type JumpList[T comparable] struct {
	Entries []Spot[T] `json:"entries"`
	Next    int       `json:"next"`
}

func (s JumpList[T]) Initial() int { return min(s.Next, len(s.Entries)-1) }

func (j History[T]) List() JumpList[T] {
	return JumpList[T]{Entries: slices.Clone(j.spots), Next: j.next}
}

func (j History[T]) Encode() ([]byte, error) {
	return json.Marshal(JumpList[T]{Entries: j.spots, Next: j.next})
}

func DecodeHistory[T comparable](raw []byte) (History[T], bool) {
	var s JumpList[T]
	if !decode(raw, &s) || len(s.Entries) > jumpLimit || s.Next < 0 || s.Next > len(s.Entries) {
		return History[T]{}, false
	}
	for _, e := range s.Entries {
		if e.Route.Kind <= RouteConnect || e.Route.Kind > RouteAssistant || e.Region > SidebarRegion {
			return History[T]{}, false
		}
	}
	if len(s.Entries) == 0 {
		s.Entries = nil // even an old empty array saves as null
	}
	return History[T]{spots: s.Entries, next: s.Next}, true
}

func (j *History[T]) append(at Spot[T]) {
	j.spots = slices.DeleteFunc(j.spots, func(old Spot[T]) bool { return old == at })
	j.spots = append(j.spots, at)
	if len(j.spots) > jumpLimit {
		j.spots = j.spots[1:]
	}
	j.next = len(j.spots)
}

func (j *History[T]) Record(from, here Spot[T]) bool {
	if from.Route.Kind == RouteConnect || from == here {
		return false
	}
	j.append(from)
	return true
}

// Step walks the history, optionally skipping a route kind (RouteConnect
// skips nothing). If the destination cannot land, the newly captured live
// stop remains in memory but is not saved.
func (j *History[T]) Step(here Spot[T], count int, backward bool, skip RouteKind, land func(Spot[T]) bool) bool {
	n := max(1, count)
	dir := 1
	if backward {
		dir = -1
		if j.next == len(j.spots) {
			// Don't capture the live stop if the requested move won't fit.
			// append will either remove the duplicate stop or evict the oldest.
			first := 0
			if len(j.spots) == jumpLimit && !slices.Contains(j.spots, here) {
				first = 1
			}
			room := 0
			for _, at := range j.spots[first:] {
				if at != here && at.Route.Kind != skip {
					room++
				}
			}
			if n > room {
				return false
			}
			j.append(here)
			j.next--
		}
	}
	for i := j.next + dir; i >= 0 && i < len(j.spots); i += dir {
		if j.spots[i].Route.Kind == skip {
			continue
		}
		n--
		if n == 0 {
			if land(j.spots[i]) {
				j.next = i
				return true
			}
			return false
		}
	}
	return false
}

func (j History[T]) WouldEvict(here, to Spot[T]) bool {
	return j.next == len(j.spots) && len(j.spots) == jumpLimit && to == j.spots[0] && !slices.Contains(j.spots, here)
}

type VisitResult uint8

const (
	JumpUnavailable VisitResult = iota
	JumpMissing
	JumpLanded
)

// Visit selects a held stop from a picker's snapshot. Unlike Step, it lands
// before capturing the live end, so a refused selection does not change it.
func (j *History[T]) Visit(here, to Spot[T], land func(Spot[T]) bool) VisitResult {
	if !slices.Contains(j.spots, to) {
		return JumpMissing
	}
	if j.WouldEvict(here, to) || !land(to) {
		return JumpUnavailable
	}
	if j.next == len(j.spots) && here != to {
		j.append(here)
	}
	j.next = slices.Index(j.spots, to)
	return JumpLanded
}

// BackTo seeks the nearest earlier stop of a kind, skipping intervening
// stops without removing them. It reports whether there was a matching stop
// (even if it could not land). Chart's board return does not save this edit.
func (j *History[T]) BackTo(here Spot[T], kind RouteKind, target *T, land func(Spot[T]) bool) bool {
	if j.next == len(j.spots) {
		j.append(here)
		j.next--
	}
	for i := j.next - 1; i >= 0; i-- {
		to := j.spots[i]
		if to.Route.Kind != kind {
			continue
		}
		if target != nil {
			to.Target = *target
			j.spots[i] = to
		}
		if land(to) {
			j.next = i
		}
		return true
	}
	return false
}

// RetargetPrior updates only the immediately preceding stop, not an older
// match. Pin edits can do this without landing or saving the history.
func (j *History[T]) RetargetPrior(kind RouteKind, target T) {
	if i := min(j.next, len(j.spots)) - 1; i >= 0 && j.spots[i].Route.Kind == kind {
		j.spots[i].Target = target
	}
}
