package client

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"tau/internal/local"
)

var errFixtureMissing = errors.New("no matching recording in the demo fixture")

type demoFixture struct {
	root          object
	calls         map[string]json.RawMessage // original envelopes for order-sensitive reads
	answers       map[DecisionRef]wireReply  // per-session readbacks of matching recorded writes
	scenario      DemoScenario
	intervalShift int64
}

func loadDemoFixture(raw []byte, s DemoScenario, now time.Time) (demoFixture, error) {
	root, err := decodeObject(raw)
	if err != nil {
		return demoFixture{}, fmt.Errorf("demo fixture: %w", err)
	}
	var recordedCalls struct{ Calls map[string]json.RawMessage }
	if err := json.Unmarshal(raw, &recordedCalls); err != nil {
		return demoFixture{}, fmt.Errorf("demo fixture calls: %w", err)
	}
	root, err = patchDemo(root, demoOverlay)
	if err != nil {
		return demoFixture{}, err
	}
	if overlay := scenarioOverlay(s); overlay != nil {
		root, err = patchDemo(root, overlay)
		if err != nil {
			return demoFixture{}, err
		}
	}
	recorded := stamp(root["now"])
	if !recorded.Present {
		return demoFixture{}, errors.New("demo fixture has no clock")
	}
	// Round to the server's ten-second grid, with ties toward +infinity.
	delta := now.UnixMilli() - recorded.Millis + 5000
	shift := delta - (delta%10000+10000)%10000
	return demoFixture{root: root, calls: recordedCalls.Calls, answers: make(map[DecisionRef]wireReply), scenario: s, intervalShift: shift}, nil
}

func (f demoFixture) stream(r request) []any {
	label := r.name()
	switch r.stream.kind {
	case openStream:
		label = fixtureOpenLabel(r.stream.project, r.stream.conv)
	case timelineStream:
		label = "timeline " + string(r.stream.project)
	}
	streams := obj(f.root["streams"])
	first, later := f.script(label, r, obj(streams[label]))
	if first == nil && r.stream.kind == openStream {
		if items := f.entries(r.stream.project, r.stream.conv); len(items) > 0 {
			first = map[string]any{"ops": []any{[]any{"r", map[string]any{
				"conversation": map[string]any{"id": r.stream.conv}, "entries": items,
				"docs": map[string]any{"pi.live": map[string]any{}},
			}}}}
		}
	}
	if first == nil {
		return nil
	}
	frames := []any{first}
	ends := obj(streams["ends"])
	switch f.scenario {
	case DemoStopping:
		return append(frames, ends["stopping"])
	case DemoRevoked:
		return append(frames, ends["revoked"])
	}
	for _, v := range later {
		if nested := obj(v)["frame"]; nested != nil {
			v = nested
		}
		frames = append(frames, v)
	}
	return frames
}

func (f demoFixture) read(r request) wireReply {
	calls := obj(f.root["calls"])
	b := r.body()
	name := r.name()
	var envelope any
	switch name {
	case "projects", "extensions", "models", "telemetry":
		envelope = calls[name]
	case "decision":
		ref := DecisionRef{b.Project, b.Decision}
		if reply, ok := f.answers[ref]; ok {
			return reply
		}
		return f.recordedDecision(ref)
	case "options":
		// Like HTTP, pass the recorded reply bytes to the options decoder.
		// A map round-trip alphabetizes the schema's properties.
		if raw := f.calls[name+" "+string(b.Project)]; raw != nil {
			return parseWireReply(raw)
		}
	case "faults":
		envelope = calls[name+" "+string(b.Project)]
	case "conversations":
		key := name + " " + string(b.Project)
		if pages := array(obj(calls[key+" (two pages)"])["pages"]); len(pages) > 0 {
			envelope = fixturePage(pages, b.Cursor)
		} else if b.Cursor == "" {
			envelope = calls[key]
		}
	case "history":
		return f.history(b)
	case "metrics":
		return f.metrics(b)
	}
	return fixtureEnvelope(envelope)
}

func (f demoFixture) recordedDecision(ref DecisionRef) wireReply {
	return fixtureEnvelope(obj(obj(f.root["calls"])["decision"])[string(ref.Project)+"/"+string(ref.ID)])
}

func fixtureEnvelope(envelope any) wireReply {
	if envelope == nil {
		return wireReply{err: errFixtureMissing}
	}
	raw, _ := json.Marshal(envelope)
	return parseWireReply(raw)
}

func fixtureItems(items []any, next string) wireReply {
	result := map[string]any{"items": items}
	if next != "" {
		result["next"] = next
	}
	return fixtureEnvelope(map[string]any{"result": result})
}

func fixturePage(pages []any, cursor string) any {
	for _, p := range pages {
		if str(obj(obj(p)["request"])["cursor"]) == cursor {
			return p
		}
	}
	return nil
}

func fixtureOpenLabel(p ProjectID, id ConversationID) string {
	return fmt.Sprintf("open %s #%d", p, id)
}

func fixtureWindow(record any) object {
	ops := array(obj(obj(record)["first"])["ops"])
	if len(ops) != 1 {
		return nil
	}
	if replace := array(ops[0]); len(replace) == 2 && str(replace[0]) == "r" {
		return obj(replace[1])
	}
	return nil
}

func (f demoFixture) entries(project ProjectID, id ConversationID) []any {
	streams := obj(f.root["streams"])
	window := fixtureWindow(streams[fixtureOpenLabel(project, id)])
	log := fixtureWindow(streams["timeline "+string(project)])
	if unsigned(obj(log["conversation"])["id"]) == uint64(id) {
		window = log
	}
	entries := array(window["entries"])
	local := obj(f.root["local"])
	label, hasLabel := obj(obj(local["firstInput"])[string(project)])[strconv.FormatUint(uint64(id), 10)].(string)
	if !hasLabel || slices.ContainsFunc(entries, func(e any) bool { return str(obj(e)["kind"]) == "pi.user" }) {
		return entries
	}
	firstID := uint64(1)
	if len(entries) > 0 {
		oldest := unsigned(obj(entries[0])["id"])
		if oldest <= 1 {
			return entries
		}
		firstID = oldest - 1
	}
	entry := map[string]any{
		"id": json.Number(strconv.FormatUint(firstID, 10)), "conversationId": id, "kind": "pi.user",
		"model": []any{map[string]any{"role": "user", "content": label}},
	}
	return slices.Concat([]any{entry}, entries)
}

func (f demoFixture) history(b readBody) wireReply {
	if f.scenario == DemoGap && b.Project == "render-core" && b.Conversation == 7 && b.Min == 46 && b.Max == 165 && b.Order == "ascending" {
		example := obj(obj(f.root["examples"])["gap rule"])
		return fixtureEnvelope(fixturePage(array(example["history"]), b.Cursor))
	}
	entries := f.entries(b.Project, b.Conversation)
	if entries == nil {
		return wireReply{err: errFixtureMissing}
	}
	items := make([]any, 0, len(entries))
	for _, entry := range entries {
		id := EntryID(unsigned(obj(entry)["id"]))
		if id >= b.Min && (b.Max == 0 || id <= b.Max) {
			items = append(items, entry)
		}
	}
	if b.Order == "descending" {
		slices.Reverse(items)
	}
	if b.Cursor != "" {
		i, err := strconv.Atoi(b.Cursor)
		if err != nil || i <= 0 || i >= len(items) {
			return wireReply{err: errFixtureMissing}
		}
		items = items[i:]
	}
	var next string
	if b.Limit > 0 && len(items) > b.Limit {
		i, _ := strconv.Atoi(b.Cursor)
		next = strconv.Itoa(i + b.Limit)
		items = items[:b.Limit]
	}
	return fixtureItems(items, next)
}

func (f demoFixture) metrics(b readBody) wireReply {
	calls := obj(f.root["calls"])
	projectKey := "metrics " + string(b.Project)
	entry := obj(calls[projectKey+" "+string(b.Metric)])
	if entry == nil {
		entry = obj(calls[projectKey])
	}
	if entry == nil {
		projects := array(obj(obj(calls["projects"])["result"])["items"])
		for _, p := range projects {
			if str(obj(p)["project"]) == string(b.Project) {
				return fixtureItems([]any{}, "")
			}
		}
		return wireReply{err: errFixtureMissing}
	}
	rows := array(obj(entry["result"])["items"])
	if rows == nil {
		return fixtureEnvelope(entry)
	} // recorded refusal, e.g. scratch
	items := make([]any, 0, len(rows))
	for _, v := range rows {
		row := obj(v)
		at := stamp(row["intervalMs"])
		if !at.Present || str(row["name"]) != string(b.Metric) {
			continue
		}
		at.Millis += f.intervalShift
		if b.StartMin != nil && at.Millis < *b.StartMin {
			continue
		}
		if f.intervalShift != 0 {
			row = maps.Clone(row)
			row["intervalMs"] = at.Millis
		}
		items = append(items, row)
	}
	return fixtureItems(items, "")
}

// fixtureWriteReply matches recorded bodies. It neither mutates the fixture
// nor promises an outcome
// for arbitrary writes. A generated requestId can stand in for a recorded
// one, including its echo in the recorded submission.
func fixtureWriteReply(root object, name string, raw []byte) wireReply {
	want, err := decodeObject(raw)
	if err != nil {
		return wireReply{err: err}
	}
	keyPrefix := name + " "
	calls := obj(root["calls"])
	var correlated any
	for _, key := range slices.Sorted(maps.Keys(calls)) {
		if key != name && !strings.HasPrefix(key, keyPrefix) {
			continue
		}
		record := obj(calls[key])
		body := obj(record["request"])
		if body == nil {
			continue
		}
		if reflect.DeepEqual(body, want) {
			return fixtureEnvelope(record)
		}
		old, id := str(body["requestId"]), str(want["requestId"])
		if correlated != nil || old == "" || id == "" {
			continue
		}
		expected := maps.Clone(body)
		expected["requestId"] = id
		if !reflect.DeepEqual(expected, want) {
			continue
		}
		result := obj(record["result"])
		submission := obj(result["submission"])
		prefix := "client:" + str(root["thisDevice"]) + ":"
		if str(submission["requestId"]) != prefix+old {
			continue
		}
		result, submission = maps.Clone(result), maps.Clone(submission)
		submission["requestId"] = prefix + id
		result["submission"] = submission
		correlated = map[string]any{"result": result}
	}
	return fixtureEnvelope(correlated)
}

func (f demoFixture) write(name string, body []byte) wireReply {
	reply := fixtureWriteReply(f.root, name, body)
	if name != "answer" || reply.kind != wireDone {
		return reply
	}
	request, ok := parseAnswerBody(string(body))
	if !ok {
		return reply
	}
	evidence := decodeAnswerEvidence(request.Project, reply)
	if !evidence.matches(string(body)) {
		return reply
	}

	// Reuse the server's decision verbatim. A decision read also carries the
	// basis text, and may carry task state for this exact continuation. The
	// stock answer records a continuation ID but not a task outcome.
	d := evidence.read.Row
	var result map[string]json.RawMessage
	_ = json.Unmarshal(reply.result, &result)
	delete(result, "repeated")
	delete(result, "publication") // only the recorded detail can supply this
	base := f.recordedDecision(d.Ref)
	if old, err := decodeDecision(d.Ref.Project, base.result); err == nil && old.Row.Ref == d.Ref && old.Row.Basis == d.Basis {
		var detail map[string]json.RawMessage
		_ = json.Unmarshal(base.result, &detail)
		if result["text"] == nil && detail["text"] != nil {
			result["text"] = detail["text"]
		}
		if detail["publication"] != nil && bytes.Equal(result["text"], detail["text"]) {
			result["publication"] = detail["publication"]
		}
		if d.Continuation != 0 && d.Continuation == old.Row.Continuation && result["then"] == nil && detail["then"] != nil {
			result["then"] = detail["then"]
		}
	}
	raw, _ := json.Marshal(result)
	f.answers[d.Ref] = wireReply{kind: wireDone, result: raw}
	return reply
}

// inboxView removes only the answered ID. A later recording can still open
// a different decision for that subject. Leave the recorded ops' document
// untouched so subsequent ops apply to the same base on every replay.
func (f demoFixture) inboxView(root any) any {
	view := root
	for ref := range f.answers {
		project := string(ref.Project)
		for subject, row := range obj(obj(root)[project]) {
			if DecisionID(str(obj(row)["id"])) == ref.ID {
				view, _ = editWireAt(view, wirePath{project, subject}, "d", nil)
			}
		}
	}
	return view
}

// Decode the design's bootstrap examples at the fixture boundary, preserving
// the body bytes inside the native records and their unsigned wire IDs.
func (f demoFixture) outboxSeed(raw json.RawMessage) []byte {
	if raw == nil {
		return nil
	}
	var rows []struct {
		Call   string          `json:"call"`
		State  string          `json:"state"`
		SentAt *int64          `json:"sentAt"`
		Body   json.RawMessage `json:"body"`
		OnlyIn string          `json:"only in"`
	}
	if json.Unmarshal(raw, &rows) != nil || rows == nil {
		return []byte("null") // invalid seed; the outbox owns bootstrap errors
	}
	records := make([]outboxRecord, 0, len(rows))
	for _, r := range rows {
		if r.OnlyIn != "" && f.scenario != DemoOutboxReplay {
			continue // a scene example is not a write from this session
		}
		var req inputBody
		if r.SentAt == nil || json.Unmarshal(r.Body, &req) != nil {
			return []byte("null")
		}
		id := WriteID("w-" + strings.TrimPrefix(string(req.RequestID), "r-"))
		if req.RequestID == "" {
			id = newWriteID(*r.SentAt)
		}
		at := Stamp{*r.SentAt, true}
		record := outboxRecord{ID: id, Kind: r.Call, State: r.State, At: at,
			DoneAt: at, Conversation: req.Conversation, Body: string(r.Body)}
		if r.Call == "input" && r.State == WriteDone && req.Mode == Steer {
			record.Submission = f.steerReceipt(req, r.Body)
		}
		records = append(records, record)
	}
	seed, _ := json.Marshal(records)
	return seed
}

// The done steer and first stream snapshot are two observations of one
// submission. Import the exact ACK; the runtime will check queue membership
// against the open conversation as its stream changes.
func (f demoFixture) steerReceipt(req inputBody, raw json.RawMessage) SubmissionID {
	key := fmt.Sprintf("input steer %s #%d", req.Project, req.Conversation)
	call := obj(obj(f.root["calls"])[key])
	body, err := decodeObject(raw)
	if err != nil || req.RequestID == "" || !reflect.DeepEqual(obj(call["request"]), body) {
		return 0 // never use the request-ID substitution for new Demo writes
	}
	sub := obj(obj(call["result"])["submission"])
	if str(sub["type"]) != "input" || unsigned(sub["conversationId"]) != uint64(req.Conversation) ||
		str(sub["requestId"]) != "client:"+str(f.root["thisDevice"])+":"+string(req.RequestID) {
		return 0
	}
	return SubmissionID(unsigned(sub["id"]))
}

// DemoProfile creates a fresh paired, memory-only profile. Keep both returned
// handles: the app uses the profile for settings and the server for workspace
// documents and Env.Local. Do not seed again when reopening the same profile.
// The returned time is the fixture epoch, not a running clock.
func DemoProfile(fixture []byte) (local.Profile, local.Server, time.Time, error) {
	var f struct {
		Now    *int64
		Local  map[string]json.RawMessage
		Server struct{ URL string }
		Pair   struct {
			Reply struct {
				Result struct{ Device, Token string }
			}
		}
	}
	p := local.Memory()
	var server local.Server
	if err := json.Unmarshal(fixture, &f); err != nil {
		return p, server, time.Time{}, err
	}
	if f.Now == nil {
		return p, server, time.Time{}, errors.New("demo fixture has no clock")
	}
	pair := f.Pair.Reply.Result
	server, err := p.Remember(f.Server.URL, pair.Device, pair.Token)
	if err != nil {
		return p, server, time.Time{}, err
	}
	clock := time.UnixMilli(*f.Now)
	return p, server, clock, seedDemoLocal(p, server, f.Local)
}

func seedDemoLocal(p local.Profile, server local.Server, fields map[string]json.RawMessage) error {
	var config struct{ Theme string }
	if raw := fields["config"]; raw != nil {
		if err := json.Unmarshal(raw, &config); err != nil {
			return err
		}
	}
	if config.Theme != "" {
		if err := p.EditSetting([]string{"theme"}, config.Theme); err != nil {
			return err
		}
	}
	// Demo seeds the shell documents without interpreting their codecs. Keep
	// these writes explicit so only this fixture path has the exception.
	if data := fields["composerDrafts"]; data != nil {
		if err := server.Write(local.ComposerDrafts, data); err != nil {
			return err
		}
	}
	if data := fields["noteDrafts"]; data != nil {
		if err := server.Write(local.Notes, data); err != nil {
			return err
		}
	}
	if data := fields["metrics"]; data != nil {
		if err := server.Write(local.Metrics, data); err != nil {
			return err
		}
	}
	if raw := fields["firstInput"]; raw != nil {
		byProject, err := decodeObject(raw)
		if err != nil {
			return err
		}
		data, _ := json.Marshal(labelCache{Labels: demoLabels(byProject)})
		if err := server.Write(local.Labels, data); err != nil {
			return err
		}
	}
	start := demoLocalFields(fields, "lastProject", "lastWorkflow", "startDraft")
	if raw := start["lastWorkflow"]; raw != nil {
		var workflows map[string]json.RawMessage
		if err := json.Unmarshal(raw, &workflows); err != nil {
			return err
		}
		delete(workflows, "_note")
		start["lastWorkflow"], _ = json.Marshal(workflows)
	}
	workspace := demoLocalFields(fields, "sidebarVisible", "detailsVisible")
	var open struct{ Groups json.RawMessage }
	if raw := fields["openItems"]; raw != nil {
		if err := json.Unmarshal(raw, &open); err != nil {
			return err
		}
		if open.Groups != nil {
			workspace["groups"] = open.Groups
		}
	}
	var places map[string]json.RawMessage
	if raw := fields["places"]; raw != nil {
		if err := json.Unmarshal(raw, &places); err != nil {
			return err
		}
		delete(places, "_note")
	}
	if len(start) != 0 {
		data, _ := json.Marshal(start)
		if err := server.Write(local.Start, data); err != nil {
			return err
		}
	}
	if len(workspace) != 0 {
		data, _ := json.Marshal(workspace)
		if err := server.Write(local.Workspace, data); err != nil {
			return err
		}
	}
	if len(places) != 0 {
		data, _ := json.Marshal(places)
		if err := server.Write(local.Places, data); err != nil {
			return err
		}
	}
	if home := demoLocalFields(fields, "sinceBase", "hiddenFaults", "hiddenFailedRuns"); len(home) != 0 {
		data, _ := json.Marshal(home)
		if err := server.Write(local.Home, data); err != nil {
			return err
		}
	}
	return nil
}

func demoLabels(byProject object) []Label {
	var labels []Label
	for _, project := range slices.Sorted(maps.Keys(byProject)) {
		byID := obj(byProject[project])
		for _, key := range slices.Sorted(maps.Keys(byID)) {
			id, err := strconv.ParseUint(key, 10, 64)
			if err != nil || id == 0 {
				continue
			}
			if text, ok := byID[key].(string); ok {
				line, _, _ := strings.Cut(text, "\n")
				labels = append(labels, Label{Ref: ConvRef{ProjectID(project), ConversationID(id)}, Text: strings.TrimSuffix(line, "\r")})
			}
		}
	}
	return labels
}

func demoLocalFields(fields map[string]json.RawMessage, keys ...string) map[string]json.RawMessage {
	selected := make(map[string]json.RawMessage, len(keys))
	for _, k := range keys {
		if fields[k] != nil {
			selected[k] = fields[k]
		}
	}
	return selected
}
