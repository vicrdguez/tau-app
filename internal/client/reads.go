package client

import (
	"encoding/json"
	"errors"
	"slices"
)

type operation uint8

const (
	handshakeOp operation = iota
	streamOp
	readOp
)

type readKind uint8

const (
	projectsRead readKind = iota
	extensionsRead
	modelsRead
	telemetryCall
	conversationsRead
	faultsRead
	optionsCall
	decisionCall
	metricsCall
	gapCall
	olderCall
	labelCall
	failureProbe
	homeModelProbe
)

func (k readKind) isProbe() bool { return k == failureProbe || k == homeModelProbe }

type readKey struct {
	kind     readKind
	project  ProjectID
	conv     ConvRef
	decision DecisionRef
	query    Query
}

type request struct {
	id              uint64 // a generation for a stream, an attempt for a call
	op              operation
	at              Stamp
	key             readKey
	stream          streamKey
	after, min, max EntryID
	liveOnly        bool
	recentFirst     bool // this history request is backed by a real omitted entry
	olderOldest     EntryID
	limit           int
	cursor          string
	write           writeCall
	check           answerCheck
	attachment      attachmentKey
	transfer        *attachmentTransfer
}

func (r request) name() string {
	switch r.op {
	case handshakeOp:
		return ""
	case streamOp:
		switch r.stream.kind {
		case inboxStream:
			return "inbox"
		case timelineStream:
			return "timeline"
		case openStream:
			return "open"
		}
	case readOp:
		switch r.key.kind {
		case projectsRead:
			return "projects"
		case extensionsRead:
			return "extensions"
		case modelsRead:
			return "models"
		case telemetryCall:
			return "telemetry"
		case conversationsRead:
			return "conversations"
		case faultsRead:
			return "faults"
		case optionsCall:
			return "options"
		case decisionCall:
			return "decision"
		case metricsCall:
			return "metrics"
		case gapCall, olderCall, labelCall:
			return "history"
		case failureProbe, homeModelProbe:
			return "open"
		}
	}
	panic("invalid client request")
}

type readBody struct {
	Project           ProjectID      `json:"project,omitempty"`
	Conversation      ConversationID `json:"conversation,omitempty"`
	Decision          DecisionID     `json:"decision,omitempty"`
	After             EntryID        `json:"after,omitempty"`
	InitialEntryLimit *int           `json:"initialEntryLimit,omitempty"`
	Min               EntryID        `json:"minEntryId,omitempty"`
	Max               EntryID        `json:"maxEntryId,omitempty"`
	Order             string         `json:"order,omitempty"`
	Limit             int            `json:"limit,omitempty"`
	Cursor            string         `json:"cursor,omitempty"`
	Metric            MetricName     `json:"name,omitempty"`
	StartMin          *int64         `json:"startMin,omitempty"`
}

func (r request) body() readBody {
	if r.op == streamOp || r.key.kind.isProbe() {
		ref := ConvRef{r.stream.project, r.stream.conv}
		if r.op == readOp {
			ref = r.key.conv
		}
		b := readBody{Project: ref.Project, Conversation: ref.ID}
		if r.liveOnly {
			zero := 0
			b.InitialEntryLimit = &zero
		} else {
			b.After = r.after
		}
		return b
	}
	b := readBody{Project: r.key.project, Cursor: r.cursor}
	switch r.key.kind {
	case conversationsRead:
		b.Limit = 500
	case decisionCall:
		b.Project, b.Decision = r.key.decision.Project, r.key.decision.ID
	case metricsCall:
		q := r.key.query
		start := metricStart(q, r.at)
		b.Project, b.Metric, b.StartMin = q.Project, q.Metric, &start
	case gapCall, olderCall, labelCall:
		b.Project, b.Conversation = r.key.conv.Project, r.key.conv.ID
		b.Min, b.Max = r.min, r.max
		b.Order, b.Limit = "ascending", 100
		if r.key.kind == olderCall {
			b.Order = "descending"
			if r.limit != 0 {
				b.Limit = r.limit
			}
		}
		if r.key.kind == labelCall {
			b.Limit = 10
		}
	}
	return b
}

func (r request) encode() []byte {
	b, _ := json.Marshal(r.body())
	return b
}

type readResult struct {
	eventTag
	value   any // domain values only, as produced by fetchRead
	refusal Refusal
	message string
}

func failedRead(reply wireReply) readResult {
	return readResult{refusal: replyRefusal(reply), message: failureMessage(reply.err)}
}

func decoded[T any](v T, err error) readResult {
	if err != nil {
		return readResult{message: "The server sent an unreadable reply."}
	}
	return readResult{value: v}
}

// fetchRead does not publish pages. Polls and gap sequences return one
// complete decoded value, or the final failure with none of their partial rows.
// The network worker or the scheduled Demo driver supplies the page function.
func fetchRead(r request, call func(request) wireReply) readResult {
	switch r.key.kind {
	case conversationsRead:
		return fetchPages(r, call, func(b []byte) (page[ConvRow], error) { return decodeConversations(r.key.project, b) }, true)
	case faultsRead:
		return fetchPages(r, call, func(b []byte) (page[Fault], error) { return decodeFaults(r.key.project, b) }, false)
	case gapCall, olderCall, labelCall:
		return fetchHistory(r, call)
	}
	reply := call(r)
	if reply.kind != wireDone {
		result := failedRead(reply)
		if r.key.kind == optionsCall && reply.kind == wireRefused {
			result.refusal = optionRefusal(result.refusal, "options", r.key.project, "")
		}
		return result
	}
	switch r.key.kind {
	case projectsRead:
		return decoded(decodeProjects(reply.result))
	case extensionsRead:
		return decoded(decodeExtensions(reply.result))
	case modelsRead:
		return decoded(decodeModels(reply.result))
	case telemetryCall:
		return decoded(decodeTelemetry(reply.result))
	case optionsCall:
		return decoded(decodeOptions(r.key.project, reply.result))
	case decisionCall:
		d, err := decodeDecision(r.key.decision.Project, reply.result)
		if err == nil && d.Row.Ref != r.key.decision {
			err = errors.New("wrong decision")
		}
		return decoded(d, err)
	case metricsCall:
		return decoded(decodeMetrics(r.key.query, reply.result))
	}
	panic("invalid read")
}

func fetchPages[T any](r request, call func(request) wireReply, decode func([]byte) (page[T], error), reverse bool) readResult {
	var rows []T
	p := pager{request: r}
	for {
		reply := call(p.request)
		if p.restart(reply) {
			rows = nil
			continue
		}
		if reply.kind != wireDone {
			return failedRead(reply)
		}
		part, err := decode(reply.result)
		if err != nil {
			return decoded(rows, err)
		}
		rows = append(rows, part.Items...)
		if part.Next == "" {
			if reverse {
				slices.Reverse(rows)
			}
			return readResult{value: rows}
		}
		if !p.next(part.Next) {
			return readResult{message: "The server repeated a page cursor."}
		}
	}
}

type labelResult struct {
	text  string
	found bool
}

func fetchHistory(r request, call func(request) wireReply) readResult {
	p := pager{request: r}
	var out historyRead
	pages := 0
	for {
		reply := call(p.request)
		if p.restart(reply) {
			if r.key.kind == olderCall {
				// The old cursor is gone, but its already loaded entries are not.
				p.request.max = r.olderOldest - 1
			}
			out, pages = historyRead{}, 0
			continue
		}
		if reply.kind != wireDone {
			return failedRead(reply)
		}
		part, err := decodeHistory(r.key.conv.Project, reply.result)
		if err != nil {
			return decoded(part, err)
		}
		for _, e := range part.Entries {
			// A fork can hold inherited entries with their original conversation IDs.
			if r.min != 0 && e.ID < r.min || p.request.max != 0 && e.ID > p.request.max {
				return readResult{message: "The server returned entries outside the history request."}
			}
		}
		switch r.key.kind {
		case olderCall:
			return decodeOlderPage(p.request, part)
		case labelCall:
			pages++
			text, found := firstInput(part.Entries, part.Blocks)
			if found || pages == 5 || part.Next == "" {
				return readResult{value: labelResult{text, found}}
			}
		case gapCall:
			out.Entries = append(out.Entries, part.Entries...)
			out.Blocks = append(out.Blocks, part.Blocks...)
			if part.Next == "" {
				return readResult{value: out}
			}
		}
		if !p.next(part.Next) {
			return readResult{message: "The server repeated a history cursor."}
		}
	}
}

type pager struct {
	request   request
	seen      map[string]bool
	restarted bool
}

func (p *pager) restart(r wireReply) bool {
	if p.request.cursor == "" || p.restarted || r.kind != wireRefused || r.code != "bad_cursor" {
		return false
	}
	p.request.cursor, p.seen, p.restarted = "", nil, true
	return true
}

func (p *pager) next(cursor string) bool {
	if cursor == p.request.cursor || p.seen[cursor] {
		return false
	}
	if p.seen == nil {
		p.seen = make(map[string]bool)
	}
	p.seen[cursor] = true
	p.request.cursor = cursor
	return true
}

type readTask struct {
	key        readKey
	id         uint64
	due, tried Stamp
	watched    bool // metrics only; retain an in-flight reply even when unwatched
	once       bool // independent decision request, kept across canceled attempts
	limit      int  // nonzero only for an automatic Older page
	liveOnly   bool // this probe attempt sent initialEntryLimit
}

func (m *Model) queue(key readKey, at Stamp) {
	i := indexBy(m.reads, key, func(r readTask) readKey { return r.key })
	r := readTask{key: key}
	if i >= 0 {
		r = m.reads[i]
	}
	if r.id == 0 {
		r.due = earlier(r.due, at)
		m.reads = withRow(m.reads, i, r)
	}
}

// Renew a result that may have changed while a read was in flight.
func (m *Model) renewRead(key readKey, at Stamp, fx *[]effect) {
	m.invalidateRead(key, fx)
	m.queue(key, at)
}

func (m *Model) invalidateRead(key readKey, fx *[]effect) (wasOnce bool) {
	i := indexBy(m.reads, key, func(r readTask) readKey { return r.key })
	if i < 0 {
		return false
	}
	r := m.reads[i]
	if r.id != 0 {
		discardAttempt(fx, r.id)
	}
	m.reads = without(m.reads, i)
	return r.once
}

func (m *Model) renewWatchedDecision(ref DecisionRef, at Stamp, fx *[]effect) {
	if ref == m.session.decision {
		m.renewRead(readKey{kind: decisionCall, decision: ref}, at, fx)
	}
}

// Reconciled evidence supersedes pending detail. If it lacks text,
// replace the read only for an existing demand, including a one-shot.
func (m *Model) settleDecisionRead(ref DecisionRef, hasText bool, at Stamp, fx *[]effect) {
	key := readKey{kind: decisionCall, decision: ref}
	wasOnce := m.invalidateRead(key, fx)
	if hasText {
		return
	}
	if wasOnce {
		m.queueDecisionOnce(ref, at)
	} else if ref == m.session.decision {
		m.queue(key, at)
	}
	m.startReads(at, fx)
}

func (m *Model) queueDecisionOnce(ref DecisionRef, at Stamp) {
	key := readKey{kind: decisionCall, decision: ref}
	m.queue(key, at)
	i := indexBy(m.reads, key, func(r readTask) readKey { return r.key })
	r := m.reads[i]
	r.once = true
	m.reads = withRow(m.reads, i, r)
}

func (m *Model) queueCatalogue(at Stamp) {
	for _, k := range []readKind{projectsRead, extensionsRead, modelsRead, telemetryCall} {
		m.queue(readKey{kind: k}, at)
	}
}

func (m *Model) queuePolls(at Stamp) {
	for _, p := range m.Projects {
		m.queue(readKey{kind: conversationsRead, project: p.ID}, at)
		m.queue(readKey{kind: faultsRead, project: p.ID}, at)
	}
}

func (m *Model) watchQueries(queries []Query, set map[Query]bool, at Stamp) {
	for i := len(m.reads) - 1; i >= 0; i-- {
		r := m.reads[i]
		if r.key.kind != metricsCall || set[r.key.query] {
			continue
		}
		if r.id == 0 {
			m.reads = without(m.reads, i)
		} else if r.watched {
			r.watched, r.due = false, Stamp{}
			m.reads = withRow(m.reads, i, r)
		}
	}
	for _, q := range queries {
		k := readKey{kind: metricsCall, query: q}
		i := indexBy(m.reads, k, func(r readTask) readKey { return r.key })
		if i < 0 {
			m.reads = withRow(m.reads, i, readTask{key: k, due: at, watched: true})
		} else if !m.reads[i].watched {
			r := m.reads[i]
			r.watched, r.due = true, at
			m.reads = withRow(m.reads, i, r)
		}
	}
}

func (m *Model) wantLabel(ref ConvRef, at Stamp) {
	if !validConv(ref) || m.hasLabel(ref) || !m.session.ready {
		return
	}
	for _, r := range m.Conversations {
		if r.Ref == ref && r.Name != "" {
			return
		}
	}
	if c, ok := m.conv(ref); ok && c.StreamLive && c.Name != "" {
		return
	}
	k := readKey{kind: labelCall, conv: ref}
	i := indexBy(m.reads, k, func(r readTask) readKey { return r.key })
	if i >= 0 && m.reads[i].tried.Present && !due(later(m.reads[i].tried, labelRetryMS), at) {
		return
	}
	m.queue(k, at)
}

func (m *Model) readResult(i int, v readResult, at Stamp, fx *[]effect) {
	r := m.reads[i]
	key := r.key
	r.id, r.due, r.once = 0, Stamp{}, false
	unauthorized := v.refusal.Code == "unauthorized"
	if unauthorized {
		m.unauthorized(v.refusal, at)
	}
	if key.kind.isProbe() {
		if r.liveOnly && v.refusal.Code == "bad_request" {
			m.session.liveOnlyRefused = true
			r.due = at
			m.reads = withRow(m.reads, i, r)
			return
		}
		m.reads = without(m.reads, i)
		m.probeResult(key, v)
		return // a display-only probe cannot lift a write fence
	}
	if v.value != nil {
		m.authorized()
	}
	if key.kind == olderCall {
		m.reads = without(m.reads, i)
		m.olderResult(r, v, at, fx)
		return
	}
	switch key.kind {
	case conversationsRead:
		r.due = later(at, conversationsMS)
	case faultsRead:
		r.due = later(at, faultsMS)
	case decisionCall:
		if key.decision == m.session.decision {
			r.due = later(at, decisionMS)
		}
	}
	switch data := v.value.(type) {
	case []Project:
		m.projectList(data, at, fx)
	case []Extension:
		m.Extensions, m.ExtensionsAt = data, at
	case []ModelInfo:
		m.Models, m.ModelsAt = data, at
	case telemetryRead:
		m.MetricDefs, m.MetricAttributes, m.MetricValues = data.Metrics, data.Attributes, data.Values
		m.TelemetryAt, m.TelemetryRefusal = at, Refusal{}
	case []ConvRow:
		m.conversationList(key.project, data, at, fx)
	case []Fault:
		m.updateProject(key.project, func(p *Project) { p.Faults, p.FaultsAt = data, at })
	case optionRead:
		m.updateProject(key.project, func(p *Project) {
			p.Options, p.OptionChoices, p.OptionErrors = data.Options, data.Choices, data.Errors
			p.OptionsAt, p.OptionsRefusal = at, Refusal{}
		})
	case decisionRead:
		d := m.decisionDetail(data.withHeldBasis(m))
		if d.Then.Status == "terminal" || d.Status != "answered" {
			r.due = Stamp{}
		}
	case historyRead:
		m.gapHistory(key.conv, data)
	case labelResult:
		if data.found {
			m.saveLabel(key.conv, data.text)
		}
	}

	// Result handlers can change the task list. Re-find this slot before replacing it.
	i = indexBy(m.reads, key, func(r readTask) readKey { return r.key })
	if key.kind == metricsCall {
		ms := m.metricReply(key.query, v, at)
		if !r.watched {
			m.reads = without(m.reads, i)
			return
		}
		if ms > 0 {
			r.due = later(at, ms)
		}
	}
	if v.value == nil {
		switch key.kind {
		case projectsRead:
			if !unauthorized {
				m.ProjectsFailed = true
			}
		case conversationsRead:
			if !unauthorized {
				m.updateProject(key.project, func(p *Project) { p.ConversationsFailed = true })
			}
		case gapCall:
			r.due = later(at, conversationsMS)
		case optionsCall:
			m.updateProject(key.project, func(p *Project) { p.OptionsRefusal = v.refusal })
		case telemetryCall:
			m.TelemetryRefusal = v.refusal
		case decisionCall:
			m.setDecisionRefusal(key.decision, v.refusal)
			if v.refusal.Code != "" {
				r.due = Stamp{}
			}
		}
	}
	if key.kind == labelCall || r.due.Present || key.kind == metricsCall {
		m.reads = withRow(m.reads, i, r)
	} else {
		m.reads = without(m.reads, i)
	}
	if key.kind == gapCall && v.value != nil && m.findGap(key.conv) >= 0 {
		m.queue(key, at)
	}
	if key.kind == faultsRead {
		if rows, ok := v.value.([]Fault); ok && validDecision(m.session.decision) {
			for _, f := range rows {
				if f.Decision == m.session.decision {
					m.queue(readKey{kind: decisionCall, decision: f.Decision}, at)
					break
				}
			}
		}
	}
}

func (m *Model) metricReply(q Query, v readResult, at Stamp) int64 {
	i := indexBy(m.Metrics, q, func(s Series) Query { return s.Query })
	row := Series{Query: q}
	if i >= 0 {
		row = m.Metrics[i]
	}
	ms := int64(0)
	switch data := v.value.(type) {
	case Series:
		row = data
		row.ReceivedAt = at
		ms = metricCadence(q.Range)
	default:
		row.Refusal = v.refusal
		if row.Refusal.Code == "" {
			if !row.NoReplyAt.Present {
				row.NoReplyAt = at
			}
			ms = metricsUnknownMS
		} else {
			row.NoReplyAt = Stamp{}
		}
	}
	m.Metrics = withRow(m.Metrics, i, row)
	return ms
}

func (m *Model) readEnabled(r readTask) bool {
	switch r.key.kind {
	case conversationsRead, faultsRead:
		return m.session.focused && m.projectIndex(r.key.project) >= 0
	case metricsCall:
		return m.session.focused && r.watched
	case decisionCall:
		return r.once || m.session.decision == r.key.decision
	default:
		return true
	}
}

const maxBackgroundProbes = 3

func (m *Model) startReads(at Stamp, fx *[]effect) {
	if !m.session.ready || m.Link.State == Offline || m.Link.State == Revoked {
		return
	}
	free := maxBackgroundProbes
	for _, r := range m.reads {
		if r.id != 0 && r.key.kind.isProbe() {
			free--
		}
	}
	for i, r := range m.reads {
		if r.id != 0 || !due(r.due, at) || !m.readEnabled(r) {
			continue
		}
		if r.key.kind.isProbe() {
			if free == 0 {
				continue
			}
			free--
		}
		req := request{op: readOp, key: r.key, at: at}
		switch r.key.kind {
		case failureProbe, homeModelProbe:
			req.liveOnly = !m.session.liveOnlyRefused
			r.liveOnly = req.liveOnly
		case gapCall:
			g := m.gaps[m.findGap(r.key.conv)]
			req.max = g.before
			if g.after != 0 {
				req.min = g.after + 1
			}
		case olderCall:
			c, _ := m.conv(r.key.conv)
			req.max, req.cursor, req.olderOldest, req.limit = c.older.max, c.older.cursor, c.older.oldest, r.limit
			req.recentFirst = c.older.before != 0 && c.older.oldest == 0
		}
		req.id = m.nextID()
		r.id, r.tried, r.due = req.id, at, Stamp{}
		m.reads = withRow(m.reads, i, r)
		*fx = append(*fx, effect{run: req})
	}
}
