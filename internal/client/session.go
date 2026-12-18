package client

import (
	"context"
	"encoding/json"
	"time"

	"tau/internal/local"
)

// Env adapts the UI event loop and the one store the client owns. Commit
// applies its callback synchronously. Post and After enqueue callbacks on the
// main thread, never inline. Now must supply wall time (including sleep).
type Env struct {
	Post   func(func())
	After  func(time.Duration, func()) func()
	Commit func(func(*Model))
	Now    func() time.Time
	Local  local.Server
}

// The driver starts one attempt, returns its cancellation, and delivers events
// on the main thread, after it returns. Calls and handshakes deliver one event;
// streams deliver frames/heartbeats followed by one end. The session tags
// every callback with the request ID, so late deliveries after cancel are safe.
// Demo can use After here and share fetchRead and projectFrame with live.
type effectTransport func(request, func(event)) func()

type Client struct {
	env        Env
	transport  effectTransport
	attempts   map[uint64]requestAttempt
	cancelWake func()
	wake       Stamp
	closed     bool
	writes     writeRuntime
	// Ingress deduplication, not server truth.
	declaredMetrics    map[Query]bool
	declaredHomeModels map[ConvRef]bool
	requestedDecisions map[DecisionRef]bool
}

// Dial and all Client methods are main-thread operations. Only the live
// transport touches the network or reads secrets, on worker goroutines.
func Dial(env Env) *Client {
	c := newSession(env, liveTransport(env))
	if env.Local.URL() != "" {
		// This disposable cache cannot delay the authenticated open.
		go func() {
			labels := loadLabels(env.Local)
			env.Post(func() { c.dispatch(cachedLabels{rows: labels}) })
		}()
	}
	return c
}

func newSession(env Env, driver effectTransport) *Client {
	return openSession(env, driver, nil)
}

func openSession(env Env, driver effectTransport, fixtureOutbox []byte) *Client {
	if env.Now == nil {
		env.Now = time.Now
	}
	c := &Client{env: env, transport: driver, attempts: make(map[uint64]requestAttempt)}
	c.transact(func(m *Model, at Stamp, fx *[]effect) {
		c.loadWrites(m, at, fixtureOutbox, fx)
		*fx = append(*fx, m.apply(fact{at: at, event: command{kind: start}})...)
	})
	return c
}

func (c *Client) dispatch(e event) { c.deliver(0, e) }

// Publish all facts from the transaction before any resulting attempt.
func (c *Client) transact(reduce func(*Model, Stamp, *[]effect)) {
	at := Stamp{Millis: c.env.Now().UnixMilli(), Present: true}
	var effects []effect
	var wake Stamp
	var dropAttachmentReads bool
	c.env.Commit(func(m *Model) {
		reduce(m, at, &effects)
		if m.Link.State == Offline || m.Authorization.Code != "" {
			m.cancelEntryLoads(&effects, func(readTask) bool { return true })
		}
		c.projectWrites(m, at)
		dropAttachmentReads = !m.session.ready || m.session.closed || m.Link.State == Revoked || m.Authorization.Code != ""
		if !m.session.closed && m.Link.State != Revoked {
			wake = earlier(m.nextWake(), c.writes.wake)
		}
	})
	if dropAttachmentReads {
		c.cancelAttachmentReads()
	}
	if c.closed {
		return
	}
	for _, fx := range effects {
		switch {
		case fx.run.id != 0:
			c.runAttempt(fx.run)
		case fx.cancel != 0:
			c.cancel(fx.cancel)
		case fx.labels != nil:
			if c.env.Local.URL() != "" {
				// Flush this disposable cache once at close, not in a read or frame hot path.
				// No worker can race Forget by writing the document after Close returns.
				labels := fx.labels
				if fx.mergeCachedLabels {
					labels = mergeLabels(labels, loadLabels(c.env.Local))
				}
				b, _ := json.Marshal(labelCache{Labels: labels})
				_ = c.env.Local.Write(local.Labels, b)
			}
		}
	}
	c.arm(wake)
}

func (c *Client) arm(at Stamp) {
	if c.wake == at {
		return
	}
	if c.cancelWake != nil {
		c.cancelWake()
		c.cancelWake = nil
	}
	c.wake = at
	if at.Present {
		c.cancelWake = c.env.After(retryDelay(c.env.Now(), at), func() {
			if c.wake != at || c.closed {
				return
			}
			c.wake, c.cancelWake = Stamp{}, nil
			c.dispatch(command{kind: tick})
		})
	}
}

type labelCache struct {
	Labels []Label `json:"labels"`
}

func loadLabels(s local.Server) []Label {
	var cache labelCache
	if b, err := s.Read(local.Labels); err == nil && json.Unmarshal(b, &cache) == nil {
		return cache.Labels
	}
	return nil
}

func liveTransport(env Env) effectTransport {
	// Only the main thread reads/writes this pointer. The handshake worker
	// returns its new immutable wire client in a posted closure.
	var wire *wireTransport
	return func(r request, emit func(event)) func() {
		ctx, cancel := context.WithCancel(context.Background())
		post := func(e event) {
			if ctx.Err() != nil {
				return
			}
			env.Post(func() {
				if ctx.Err() == nil {
					emit(e)
				}
			})
		}
		switch r.op {
		case handshakeOp:
			go func() {
				w, reply := dialWire(ctx, env.Local)
				// Live hosts with both calls can try the new representation.
				// This is not a claim of support; Demo keeps its recorded wire.
				reply.compactEntries = reply.compactOpen
				env.Post(func() {
					if ctx.Err() == nil {
						wire = w
						emit(reply)
					}
				})
			}()
		case streamOp:
			w := wire
			go func() {
				var snapshot streamFrame
				end := w.stream(ctx, r.name(), r.encode(), func(u wireUpdate) error {
					f, err := projectFrame(r, u)
					if err != nil {
						return err
					}
					if r.snapshot {
						snapshot = f
						return errSnapshotComplete
					}
					post(f)
					return nil
				}, func() { post(streamHeartbeat{}) })
				if end.err == errSnapshotComplete {
					post(snapshot)
					return
				}
				post(streamEnd{
					reason: end.reason, refusal: replyRefusal(end.reply),
					message:              failureMessage(end.err, end.reply.err),
					compactRejected:      end.reply.rejectsField("/entryView"),
					initialLimitRejected: end.reply.rejectsField("/initialEntryLimit"),
				})
			}()
		case writeOp, answerCheckOp, getAttachmentOp:
			w := wire
			go func() { post(w.writeRequest(ctx, r)) }()
		case readOp:
			w := wire
			go func() {
				if r.key.kind.isProbe() {
					post(probeRun(ctx, w, r))
					return
				}
				post(fetchRead(r, func(page request) wireReply {
					return w.call(ctx, page.name(), page.encode())
				}))
			}()
		}
		return cancel
	}
}
