package client

func (m *Model) handshaken(v handshakeResult, at Stamp) {
	m.session.handshake = 0
	m.Labels = mergeLabels(m.Labels, v.labels)
	if v.ready {
		m.session.ready, m.session.probeOpen, m.session.compactOpen = true, v.probeOpen, v.compactOpen
		m.session.compactEntries = v.compactEntries
		m.activity.enabled = v.projectActivity && !m.activity.rejected
		m.Capabilities, m.HandshakeAt = v.capabilities, at
		m.session.handshakeFailures = 0
		m.authorized()
		m.removeNotice("handshake", "")
		m.queueCatalogue(at)
		if m.session.focused {
			m.queuePolls(at)
			m.queueMetrics(at)
		}
		if validDecision(m.session.decision) {
			m.queue(readKey{kind: decisionCall, decision: m.session.decision}, at)
		}
		return
	}
	if v.refusal.Code == "unauthorized" {
		m.unauthorized(v.refusal, at)
	} else {
		msg := v.message
		if msg == "" {
			msg = v.refusal.Message
		}
		if msg == "" {
			msg = "The server did not return a handshake."
		}
		m.notice("handshake", "", msg, at)
	}
	if !v.incompatible {
		m.session.handshakeDue = later(at, retryMS(m.session.handshakeFailures))
		m.session.handshakeFailures = min(5, m.session.handshakeFailures+1)
	}
}

func (m *Model) disconnect(at Stamp, fx *[]effect, terminal bool) {
	cancel := func(id uint64) {
		if id != 0 {
			*fx = append(*fx, effect{cancel: id})
		}
	}
	cancel(m.session.handshake)
	m.stopActivityWork(at, fx)
	m.session.ready, m.session.handshake, m.session.handshakeDue = false, 0, Stamp{}
	if m.session.serverChat {
		// Reopen only after rediscovery on the new authenticated session.
		m.show(Stage, ConvRef{}, at, fx)
		m.invalidateRead(readKey{kind: serverChatRead}, fx)
		if terminal {
			m.serverChatPhase(ServerChatDormant, "", Refusal{})
		} else {
			m.refreshServerChat(at, fx)
		}
	}
	if !m.session.downSince.Present {
		m.session.downSince = at
	}
	for i, s := range m.streams {
		cancel(s.id)
		s.id, s.live, s.activity, s.recover = 0, false, Stamp{}, false
		s.failures, s.due = 0, at
		m.streams = withRow(m.streams, i, s)
	}
	m.refreshStreamFlags()
	m.cancelEntryLoads(fx, func(readTask) bool { return true })
	// Automatic reads wait for a matching replacement after reconnect. Explicit
	// Older retains the usual reconnect behavior, unless the session is terminal.
	for _, c := range m.Open {
		if c.older.before != 0 {
			m.cancelOlder(c.Ref, !terminal, fx)
		}
	}
	// Don't replay probes from the old session; use the next complete poll.
	all := func(ConvRef) bool { return true }
	m.dropProbes(failureProbe, fx, all)
	m.resetHomeModels(fx, all)
	for i, r := range m.reads {
		cancel(r.id)
		if r.id != 0 {
			r.id, r.due = 0, at
		}
		m.reads = withRow(m.reads, i, r)
	}
	if terminal {
		m.streams, m.reads = nil, nil
	}
}

func (m *Model) maintainLink(at Stamp, fx *[]effect) {
	if due(m.session.handshakeDue, at) {
		id := m.nextID()
		m.session.handshake, m.session.handshakeDue = id, Stamp{}
		*fx = append(*fx, effect{run: request{id: id, at: at, op: handshakeOp}})
	}
	if m.session.ready {
		// Some ends remove one or more subscriptions. Re-find each expired
		// generation against the current slice before applying its end.
		for _, s := range m.streams {
			if !due(later(s.activity, silenceMS), at) || s.id == 0 {
				continue
			}
			i := indexBy(m.streams, s.id, func(s streamState) uint64 { return s.id })
			if i >= 0 {
				discardAttempt(fx, s.id)
				m.ended(i, streamEnd{}, at, fx)
			}
		}
		for i, s := range m.streams {
			if s.id != 0 || !due(s.due, at) {
				continue
			}
			s.id, s.activity, s.due = m.nextID(), at, Stamp{}
			c, _ := m.conv(s.ref())
			s.after = c.resumeAfter()
			s.compact = s.key.kind == openStream && m.session.useCompact()
			initial := s.key.kind == openStream && m.session.compactOpen && !m.session.liveOnlyRefused &&
				s.after == 0 && (!c.ReceivedAt.Present || c.older.before != 0)
			if s.retryOrdinary || c.older.fallback {
				s.after, initial, s.retryOrdinary = 0, false, false
			}
			s.recent, s.liveOnly = initial && s.compact, initial && !s.compact
			m.streams = withRow(m.streams, i, s)
			*fx = append(*fx, effect{run: request{id: s.id, at: at, op: streamOp, stream: s.key,
				after: s.after, liveOnly: s.liveOnly, compact: s.compact, recent: s.recent}})
		}
	}
	last := m.Link.LastReceived
	switch {
	case m.hasLinkStream():
		since := at
		if m.Link.State == LiveLink {
			since = m.Link.At
		}
		m.session.downSince, m.session.endReason = Stamp{}, ""
		m.Link = Link{State: LiveLink, At: since, LastReceived: last}
	case m.session.downSince.Present && due(later(m.session.downSince, offlineMS), at):
		m.Link = Link{State: Offline, At: m.session.downSince, LastReceived: last, EndReason: m.session.endReason}
	case last.Present || m.session.endReason != "":
		m.Link = Link{State: Retrying, At: m.nextAttempt(), LastReceived: last, EndReason: m.session.endReason}
	default:
		m.Link = Link{State: Connecting}
	}
}

func (s sessionState) useCompact() bool { return s.compactEntries && !s.compactRefused }

func (m *Model) nextAttempt() Stamp {
	at := m.session.handshakeDue
	if m.session.ready {
		for _, s := range m.streams {
			at = earlier(at, s.due)
		}
	}
	return at
}

func (m *Model) nextWake() Stamp {
	at := m.nextAttempt()
	if m.session.downSince.Present && m.Link.State != Offline {
		at = earlier(at, later(m.session.downSince, offlineMS))
	}
	if m.session.ready {
		for _, s := range m.streams {
			if s.id != 0 {
				at = earlier(at, later(s.activity, silenceMS))
			}
		}
		if m.Link.State != Offline {
			at = earlier(at, earlier(m.statusWake(), m.eventSnapshotWake()))
			labelSlot := m.labelSlotAvailable()
			for _, r := range m.reads {
				// Probes are immediate when a slot frees; completion or cancellation
				// will drain the backlog without arming a zero-delay wake.
				if r.id == 0 && !r.key.kind.isProbe() && m.readEnabled(r, labelSlot) {
					at = earlier(at, r.due)
				}
			}
		}
	}
	return at
}

func (m *Model) revoked(at Stamp, fx *[]effect) {
	m.disconnect(at, fx, true)
	m.Link = Link{State: Revoked, LastReceived: m.Link.LastReceived, EndReason: wireEndRevoked}
	m.notice("revoked", "", "This device was revoked on the server. Nothing more is sent. To use it again, run tau device pair <new name> on the server (a revoked name can't be reused), then ␣rp.", at)
}

func (m *Model) unauthorized(r Refusal, at Stamp) {
	m.Authorization = r
	msg := "The server refused this device: " + r.Message
	if r.Message == "This Host or Origin is not allowed." {
		msg += " If you reach the server through a proxy, start it with tau --allow-host <name>"
	}
	m.notice("unauthorized", "", msg, at)
}

func (m *Model) authorized() {
	if m.Authorization.Code != "" {
		m.Authorization = Refusal{}
		m.removeNotice("unauthorized", "")
	}
}

func (m *Model) notice(code string, project ProjectID, msg string, at Stamp) {
	i := -1
	for j, n := range m.Notices {
		if n.Code == code && n.Project == project {
			i = j
			break
		}
	}
	m.Notices = withRow(m.Notices, i, Notice{Code: code, Project: project, Message: msg, At: at})
}
func (m *Model) removeNotice(code string, project ProjectID) {
	m.Notices = filterRows(m.Notices, func(n Notice) bool { return n.Code != code || n.Project != project })
}
