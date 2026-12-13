package client

const (
	writeDoneAge = 60_000
	writeAutoAge = 10 * 60_000
)

var writeBackoff = [...]int64{1000, 2000, 4000, 8000, 16000, 30000}

type resendPolicy uint8

const (
	neverResend resendPolicy = iota
	resendSubmission
	resendThisLaunch
	resendIdempotent
)

// This is the write resend table. Answer, create and stop never reach either
// retry path. A human's answer readback uses a different entry point.
func resendFor(call string) (resendPolicy, bool) {
	switch call {
	case "input", "continue":
		return resendSubmission, true
	case "setModel", "setOptions":
		return resendThisLaunch, true
	case "bind", "addExtensions", "removeExtensions", "putAttachment":
		return resendIdempotent, true
	case "answer", "create", "stop":
		return neverResend, true
	default:
		return neverResend, false
	}
}

type retryDisposition uint8

const (
	noRetry retryDisposition = iota
	autoRetry
	manualRetry // old, restored, exhausted, or deliberately retried once
	setAgain    // a restored setting must be selected anew
)

func (o *writeOutbox) retryState(p Pending, now int64) retryDisposition {
	policy, _ := resendFor(p.Kind)
	if policy == neverResend || p.State != WriteUnknown && p.State != WriteWaiting {
		return noRetry
	}
	meta := o.meta[p.ID]
	if meta.restored && policy == resendThisLaunch {
		return setAgain
	}
	if meta.restored || meta.autoOff || meta.resends >= len(writeBackoff) || aged(now, p.At, writeAutoAge+1) {
		return manualRetry
	}
	return autoRetry
}

func (o *writeOutbox) retry(m *Model, id WriteID, now int64, connected bool) ([]writeEffect, error) {
	p, ok := pendingByID(m, id)
	if !ok || !canDispatch(m, connected) {
		return nil, nil
	}
	state := o.retryState(p, now)
	if state != autoRetry && state != manualRetry {
		return nil, nil
	}
	meta := o.meta[id]
	meta.autoOff = true
	return o.begin(m, p, meta, true)
}

// resume runs on a connection, a scheduled wake, and after restore to age
// completed rows. The outbox is consulted again at every wake, so duplicate
// timer delivery never dispatches the same attempt twice.
func (o *writeOutbox) resume(m *Model, now int64, connected bool) ([]writeEffect, error) {
	var effects []writeEffect
	var expired []WriteID
	var next Stamp
	wakeAt := func(at int64) {
		if !next.Present || next.Millis > at {
			next = Stamp{at, true}
		}
	}
	for _, p := range m.Outbox {
		meta := o.meta[p.ID]
		if p.State == WriteDone {
			if p.holdsStartDraft() {
				continue
			}
			if aged(now, meta.doneAt, writeDoneAge) {
				expired = append(expired, p.ID)
			} else if meta.doneAt.Present {
				wakeAt(meta.doneAt.Millis + writeDoneAge)
			}
			continue
		}
		if !canDispatch(m, connected) || o.retryState(p, now) != autoRetry {
			continue
		}
		if meta.due.Present && meta.due.Millis > now {
			wakeAt(meta.due.Millis)
			continue
		}
		// A waiting input's send on connection counts as the first
		// automatic try, even though it has never been sent before.
		meta.resends++
		es, err := o.begin(m, p, meta, true)
		if err != nil {
			return effects, err
		}
		effects = append(effects, es...)
	}
	if next.Present {
		effects = append(effects, writeWake{next.Millis})
	}
	return effects, o.removeWrites(m, expired)
}

func (o *writeOutbox) scheduleRetry(p Pending, meta *writeMeta, now int64, connected bool) []writeEffect {
	if o.retryState(p, now) != autoRetry || !connected && meta.resends == 0 {
		return nil
	}
	meta.due = Stamp{now + writeBackoff[meta.resends], true}
	return []writeEffect{writeWake{meta.due.Millis}}
}

func aged(now int64, at Stamp, span uint64) bool {
	return at.Present && now >= at.Millis && uint64(now)-uint64(at.Millis) >= span
}
