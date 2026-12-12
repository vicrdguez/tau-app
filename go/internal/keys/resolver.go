package keys

import (
	"slices"
	"strconv"
	"time"
)

type ResultKind uint8

const (
	Unbound ResultKind = iota // caller can hand Keys and Count to the region as one sequence
	Pending
	Command // Run may be dispatched
	Builtin // delegate Keys and Count without implementing Vim here
	Blocked // Run identifies what was offered, but it does not apply in this context
	Cancelled
	Ignored
)

// Run names a command and carries the design keys (e.g. [b even when moved to
// [o), so multi-binding commands can distinguish their variants. Count 0
// means no explicit count; a non-countable command always sees zero.
type Run struct {
	Command CommandID
	Count   uint32
	Keys    []Key
}

type Result struct {
	Kind    ResultKind
	Started bool // pin the last drawn target now, before handling Pending or dispatching Run
	Run     Run
	Keys    []Key  // completed physical sequence, without the count
	Count   uint32 // explicit count for Builtin or Unbound; zero if not given
}

// Resolver holds one region's pending prefix/count. The zero value is ready.
// Press and WhichKey use caller-supplied time; no timer or goroutine runs here.
type Resolver struct {
	m       *Map
	scope   scope
	pending []Key
	count   uint32
	due     time.Time
	shown   bool
}

// Reset abandons a sequence. Call it when the view or focused region changes
// even if its Context and Mode stay the same. A changed map, context or mode
// already resets the sequence on Press.
func (r *Resolver) Reset() { *r = Resolver{} }

// Press resolves a physical key. Only Command may dispatch; Blocked can be
// used to explain why the command is unavailable. In-flight prefixes never
// expire or replay their last key as a new command when they fail.
func (r *Resolver) Press(m *Map, ctx Context, mode Mode, key Key, repeat bool, now time.Time) Result {
	k := scope{ctx, mode}
	if r.m != m || r.scope != k {
		r.Reset()
		r.m, r.scope = m, k
	}
	first := r.count == 0 && len(r.pending) == 0
	if !first && key == esc {
		r.Reset()
		return Result{Kind: Cancelled}
	}
	if len(r.pending) != 0 && !now.Before(r.due) {
		r.shown = true
	}
	if len(r.pending) == 0 && (mode == Normal || mode == Visual) && digit(key) {
		exact, longer := m.lookup(k, []Key{key})
		if r.count != 0 || (key != "0" && exact < 0 && !longer) {
			d := uint64(r.count)*10 + uint64(key[0]-'0')
			r.count = uint32(min(d, uint64(^uint32(0))))
			return Result{Kind: Pending, Started: first}
		}
	}
	r.pending = append(r.pending, key)
	i, longer := m.lookup(k, r.pending)
	if longer {
		r.due = now.Add(m.delay)
		return Result{Kind: Pending, Started: first}
	}
	typed, count := r.pending, r.count
	r.Reset()
	if i < 0 {
		return Result{Kind: Unbound, Keys: typed, Count: count}
	}
	b := m.bindings[i]
	if b.Command == "" {
		return Result{Kind: Builtin, Started: first, Keys: typed, Count: count}
	}
	c := m.entries[m.commands[b.Command]]
	if repeat && !c.Repeatable {
		return Result{Kind: Ignored}
	}
	if !c.Countable {
		count = 0
	}
	handed := typed
	if !slices.Equal(b.Sequence, b.Design) {
		handed = b.Design
	}
	kind := Command
	if !m.Applies(b.Command, ctx) {
		kind = Blocked
	}
	return Result{Kind: kind, Started: first, Keys: typed, Run: Run{b.Command, count, slices.Clone(handed)}}
}

func (m *Map) lookup(k scope, typed []Key) (exact int, longer bool) {
	exact = -1
	for _, i := range m.active[k] {
		b := m.bindings[i]
		if !m.extends(b.Sequence, typed) {
			continue
		}
		if len(b.Sequence) > len(typed) {
			longer = true
		} else if exact < 0 {
			exact = i
		}
	}
	return exact, longer
}

// Shown is the pending keys for the bottom bar (for example, 2␣a).
func (r *Resolver) Shown() string {
	keys := Display(r.pending)
	if r.count != 0 {
		return strconv.FormatUint(uint64(r.count), 10) + keys
	}
	return keys
}

// WhichKey returns display data once a proper prefix pauses for the configured
// delay. After first becoming due, subsequent prefix keys swap the table at once.
func (r *Resolver) WhichKey(now time.Time) *WhichKey {
	if len(r.pending) == 0 || (!r.shown && now.Before(r.due)) {
		return nil
	}
	return r.m.whichKey(r.scope, r.pending)
}

// WhichKeyDeadline is the next display-only wakeup, if any. It never expires a
// binding. The caller can ignore stale wakeups and ask WhichKey for current data.
func (r *Resolver) WhichKeyDeadline() (time.Time, bool) {
	if len(r.pending) == 0 || r.shown || r.m.whichKey(r.scope, r.pending) == nil {
		return time.Time{}, false
	}
	return r.due, true
}
