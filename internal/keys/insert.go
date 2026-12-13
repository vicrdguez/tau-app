package keys

import "time"

// TextSource records where an Insert input came from. Typed must be a fresh,
// unmodified keystroke with no selection replacement or composition active.
// Pass real paste/replacement/IME events through with their source unchanged.
type TextSource uint8

const (
	Other TextSource = iota // non-text key, focus action, or composition start
	Typed
	RepeatedText
	Paste
	Replacement
	IME
)

const jkWindow = 300 * time.Millisecond

// InsertEscape implements typed jk independently of Vim and the editor widget.
// It is used only in modal Insert, not in a picker or the bind float's fields.
// The zero value is ready.
type InsertEscape struct {
	until time.Time
}

type InsertResult struct {
	Before string // insert this held text before doing anything with the current event
	Pass   bool   // deliver the original event unchanged to its normal handler
	Leave  bool   // enter Normal; neither j nor k should be inserted
}

// Feed handles one Insert event. A k at or after the deadline types normally,
// whether or not the caller has delivered the timeout yet.
func (j *InsertEscape) Feed(source TextSource, text string, now time.Time) InsertResult {
	if source == Typed && text == "k" && !j.until.IsZero() && now.Before(j.until) {
		j.until = time.Time{}
		return InsertResult{Leave: true}
	}
	before := j.Flush()
	if source == Typed && text == "j" {
		j.until = now.Add(jkWindow)
		return InsertResult{Before: before}
	}
	return InsertResult{Before: before, Pass: true}
}

// Deadline schedules a Tick without sleeping inside the resolver.
func (j *InsertEscape) Deadline() (time.Time, bool) { return j.until, !j.until.IsZero() }

// Tick returns the held j once when the deadline is reached.
func (j *InsertEscape) Tick(now time.Time) string {
	if now.Before(j.until) {
		return ""
	}
	return j.Flush()
}

// Flush releases the pending j on e.g. a mouse action or a focus change. The
// caller should apply it to the old field before changing its selection/focus.
func (j *InsertEscape) Flush() string {
	if j.until.IsZero() {
		return ""
	}
	j.until = time.Time{}
	return "j"
}
