package client

import (
	"encoding/base64"
	"errors"
)

type openRead struct {
	Conv   Conv
	Before EntryID // server window boundary, not a detected gap
}

type historyRead struct {
	Entries []Entry
	Blocks  []Block
	Next    string
}

// decodeOpen also decodes timeline documents. The ref comes from the document,
// including the log conversation's ID for a subsequent history call.
func decodeOpen(project ProjectID, data []byte) (openRead, error) {
	return decodeOpenWindow(project, data, false)
}

func decodeOpenWindow(project ProjectID, data []byte, compact bool) (openRead, error) {
	o, err := decodeObject(data)
	if err != nil {
		return openRead{}, err
	}
	id := ConversationID(unsigned(obj(o["conversation"])["id"]))
	if id == 0 {
		return openRead{}, errors.New("window has no conversation ID")
	}
	entries := array(o["entries"])
	if entries == nil {
		return openRead{}, errors.New("window has no entries array")
	}
	h, err := readEntries(project, entries, compact, false)
	if err != nil {
		return openRead{}, err
	}
	before := EntryID(unsigned(o["before"]))
	if compact && len(h.Entries) != 0 && before >= h.Entries[0].ID {
		return openRead{}, errors.New("invalid compact window boundary")
	}
	c := Conv{Ref: ConvRef{project, id}, Name: str(o["name"]), Entries: h.Entries, Blocks: h.Blocks}
	readDocs(obj(o["docs"]), &c)
	return openRead{Conv: c, Before: before}, nil
}

func decodeHistory(project ProjectID, data []byte) (historyRead, error) {
	return decodeHistoryPage(project, data, false, false)
}

func decodeHistoryPage(project ProjectID, data []byte, compact, descending bool) (historyRead, error) {
	items, next, err := readItems(data)
	if err != nil {
		return historyRead{}, err
	}
	v, err := readEntries(project, items, compact, descending)
	v.Next = next
	return v, err
}

var errCompactSlot = errors.New("invalid compact entry slot")

// Keep v1's tolerance for malformed plain rows. In compact mode every slot
// must be accounted for before the window can prove a contiguous checkpoint.
func readEntries(project ProjectID, items []any, compact, descending bool) (historyRead, error) {
	r := historyRead{Entries: make([]Entry, 0, len(items))}
	var previous EntryID
	for _, item := range items {
		o := obj(item)
		deferred := false
		if compact {
			switch str(o["type"]) {
			case "full":
				o = obj(o["entry"])
			case "deferred":
				deferred = true
			default:
				return historyRead{}, errCompactSlot
			}
		}
		id := EntryID(unsigned(o["id"]))
		idOfConv := ConversationID(unsigned(o["conversationId"]))
		kind := str(o["kind"])
		if id == 0 || idOfConv == 0 || (kind == "" && !deferred) {
			if compact {
				return historyRead{}, errCompactSlot
			}
			continue
		}
		if compact && previous != 0 && (id == previous || (id < previous) != descending) {
			return historyRead{}, errCompactSlot
		}
		previous = id
		if deferred {
			size := unsigned(o["storedBytes"])
			if size == 0 {
				return historyRead{}, errCompactSlot
			}
			r.Entries = append(r.Entries, Entry{ID: id, Conv: ConvRef{project, idOfConv}, Kind: Deferred, StoredBytes: size})
			continue
		}
		var msg object
		if m := array(o["model"]); len(m) > 0 {
			msg = obj(m[0])
		}
		e := Entry{ID: id, Conv: ConvRef{project, idOfConv}, ByTask: TaskID(unsigned(o["byTaskId"])), At: stamp(msg["timestamp"])}
		content := msg["content"]
		if data, ok := o["data"]; ok {
			e.Data = displayJSON(data)
		}
		switch kind {
		case "pi.user":
			e.Kind = Input
		case "pi.assistant":
			e.Kind = Agent
			e.Provider, e.Model = str(msg["provider"]), str(msg["model"])
			e.Error = str(msg["errorMessage"])
			switch str(msg["stopReason"]) {
			case "stop", "length":
				e.Finished = true
			}
			e.Spent = unsigned(msg["durationMs"])
		case "pi.tool-result":
			e.Kind = Result
			e.Call, e.Tool = CallID(str(msg["toolCallId"])), str(msg["toolName"])
			e.IsError = yes(msg["isError"])
		case "pi.system":
			e.Kind, e.RecordKind = Chrome, kind
			r.Blocks = appendToolChanges(r.Blocks, id, msg)
			content = nil
		case "pi.reset", "pi.compaction":
			e.Kind, e.RecordKind = Chrome, kind
		default:
			e.Kind, e.RecordKind = Record, kind
			data := obj(o["data"])
			if at := stamp(data["at"]); at.Present {
				e.At = at
			}
			if target := ConversationID(unsigned(data["conversation"])); target != 0 {
				e.Related = ConvRef{project, target}
			}
			if decision := DecisionID(str(data["decision"])); decision != "" {
				e.Decision = DecisionRef{project, decision}
			}
			content = nil
			if text, ok := data["text"].(string); ok {
				content = text
			}
		}
		r.Entries = append(r.Entries, e)
		r.Blocks = appendContent(r.Blocks, id, e.Kind == Agent, content)
	}
	return r, nil
}

func appendContent(dst []Block, entry EntryID, agent bool, content any) []Block {
	if text, ok := content.(string); ok && !agent {
		return append(dst, Block{Entry: entry, Kind: TextBlock, Text: text})
	}
	for i, raw := range array(content) {
		b := obj(raw)
		row := Block{Entry: entry, Index: i}
		switch str(b["type"]) {
		case "text":
			row.Kind, row.Text = TextBlock, str(b["text"])
		case "thinking":
			if !agent {
				continue
			}
			row.Kind, row.Text = ThinkingBlock, str(b["thinking"])
		case "image":
			row.Kind, row.MIME = ImageBlock, str(b["mimeType"])
			if data, err := base64.StdEncoding.DecodeString(str(b["data"])); err == nil {
				row.ImageBytes = string(data)
			}
		case "toolCall":
			call := CallID(str(b["id"]))
			if !agent || call == "" {
				continue
			}
			row.Kind, row.Call, row.Name = ToolCallBlock, call, str(b["name"])
			if args, ok := b["arguments"]; ok {
				row.Arguments = displayJSON(args)
				if fields := obj(args); len(fields) == 1 {
					for key, value := range fields {
						if text, ok := value.(string); ok {
							row.Argument, row.ArgumentText = key, text
						}
					}
				}
			}
		default:
			continue
		}
		dst = append(dst, row)
	}
	return dst
}

func appendToolChanges(dst []Block, id EntryID, msg object) []Block {
	index := 0
	for _, group := range []struct {
		key  string
		kind BlockKind
	}{{"toolsAdded", ToolAddedBlock}, {"toolsRemoved", ToolRemovedBlock}} {
		for _, raw := range array(msg[group.key]) {
			if name := str(obj(raw)["name"]); name != "" {
				dst = append(dst, Block{Entry: id, Index: index, Kind: group.kind, Name: name})
				index++
			}
		}
	}
	return dst
}

func readDocs(docs object, c *Conv) {
	live := obj(docs["pi.live"])
	c.Live.State = Idle
	if run := obj(live["run"]); run != nil {
		c.Live.State = Running
		c.Live.Task = TaskID(unsigned(run["taskId"]))
		c.Live.First = EntryID(unsigned(run["first"]))
		c.Live.Turns = unsigned(run["turns"])
		// turns counts completed tool rounds, not model requests. A final
		// answer can already be committed at yield or during afterRun.
		c.awaitingFirstReply = c.Live.Turns == 0 && obj(run["yield"]) == nil && obj(run["afterRun"]) == nil
	} else if fail := obj(live["runFailure"]); fail != nil {
		c.Live.State = Failed
		c.Live.Task = TaskID(unsigned(fail["taskId"]))
		c.Live.First = EntryID(unsigned(fail["first"]))
		c.Live.Reason, c.Live.Detail = str(fail["reason"]), str(fail["detail"])
		if c.Live.Reason == "aborted" {
			c.Live.State = Stopped
		}
	}
	gen := obj(live["generation"])
	c.Live.Generation = unsigned(gen["attempt"])
	if msg := obj(gen["message"]); msg != nil {
		c.Live.Writing = true
		c.Live.TailAt = stamp(msg["timestamp"])
		c.Tail = appendContent(nil, 0, true, msg["content"])
	}
	for _, raw := range array(live["tools"]) {
		t := obj(raw)
		if call := CallID(str(t["callId"])); call != "" {
			c.Tools = append(c.Tools, Tool{Call: call, Task: TaskID(unsigned(t["taskId"])), Name: str(t["name"]), Status: str(t["status"]), Output: str(t["output"])})
		}
	}
	for _, raw := range array(obj(docs["pi.inbox"])["items"]) {
		q := obj(raw)
		if id := SubmissionID(unsigned(q["id"])); id != 0 {
			c.Queue = append(c.Queue, QueueItem{ID: id, Mode: str(q["mode"]), Text: firstText(q["content"])})
		}
	}
	a := obj(docs["pi.agent"])
	model := obj(a["model"])
	if provider, id := str(model["provider"]), str(model["modelId"]); provider != "" && id != "" {
		c.Agent.Model = ModelID(provider + "/" + id)
	}
	c.Agent.Thinking, c.Agent.Workdir = str(a["thinkingLevel"]), str(a["cwd"])
	c.Settings, c.Agent.Extensions = appendSelection(c.Settings, a["extensions"], false)
	c.Settings, c.Agent.Tools = appendSelection(c.Settings, a["tools"], true)
}

func firstText(content any) string {
	if text, ok := content.(string); ok {
		return text
	}
	for _, raw := range array(content) {
		b := obj(raw)
		if str(b["type"]) == "text" {
			return str(b["text"])
		}
	}
	return ""
}

func appendSelection(dst []SelectionRow, value any, tool bool) ([]SelectionRow, SelectionMode) {
	add := func(items []any, kind SelectionKind) {
		for _, item := range items {
			if name := str(item); name != "" {
				dst = append(dst, SelectionRow{Name: name, Kind: kind, IsTool: tool})
			}
		}
	}
	if only := array(value); only != nil {
		add(only, Selected)
		return dst, SelectionOnly
	}
	if change := obj(value); change != nil {
		add(array(change["add"]), Added)
		add(array(change["remove"]), Removed)
		return dst, SelectionChange
	}
	return dst, ProjectDefault
}
