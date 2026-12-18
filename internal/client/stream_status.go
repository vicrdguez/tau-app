package client

// StreamKind identifies one subscription in the Server view. Open has two
// independent slots: a retained conversation document does not make either
// slot live.
type StreamKind uint8

const (
	StreamInbox StreamKind = iota
	StreamTimeline
	StreamOpen
	StreamActivity
)

type StreamPhase uint8

const (
	StreamWaiting  StreamPhase = iota // waiting for the connection/handshake
	StreamOpening                     // an attempt with no usable frame yet
	StreamLive                        // received a usable frame in this attempt
	StreamRetrying                    // backed off after an unsuccessful attempt
)

type StreamStatus struct {
	Kind            StreamKind
	Slot            Slot
	Project         ProjectID
	Conversation    ConversationID
	Phase           StreamPhase
	RetryAt         Stamp
	RepeatedFailure bool
}

// StreamStatuses projects current engine bookkeeping, not cached documents
// or the overall link. It returns a detached snapshot in subscription order.
func (m *Model) StreamStatuses() []StreamStatus {
	rows := make([]StreamStatus, 0, len(m.streams))
	for _, s := range m.streams {
		row := StreamStatus{Slot: s.key.slot, Project: s.key.project, Conversation: s.key.conv,
			RepeatedFailure: !s.live && s.failedEnds >= 3}
		switch s.key.kind {
		case inboxStream:
			row.Kind = StreamInbox
		case timelineStream:
			row.Kind = StreamTimeline
		case openStream:
			row.Kind = StreamOpen
		case activityStream:
			row.Kind = StreamActivity
		}
		switch {
		case s.live:
			row.Phase = StreamLive
		case s.id != 0:
			row.Phase = StreamOpening
		case m.session.ready && s.failures > 0 && s.due.Present:
			row.Phase, row.RetryAt = StreamRetrying, s.due
		}
		rows = append(rows, row)
	}
	return rows
}

// ProtocolVersion is the version this client accepts on its wire boundary.
func ProtocolVersion() string { return wireProtocol }
