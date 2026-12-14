package client

import (
	"cmp"
	"encoding/json"
	"errors"
	"slices"
)

type decisionRead struct {
	Row        Decision
	Choices    []Choice
	Notes      []Note
	Repeated   bool // present on an answer result
	fromDetail bool // a fresh detail replaces evidence, even if it lacks text
}

type refusalRead struct {
	Refusal  Refusal
	Problems []Problem
	Decision decisionRead // conflicting answer, if supplied
	Open     decisionRead // replacement decision, if supplied
	Project  Project      // conflicting binding, if supplied
}

func decodeInbox(data []byte) ([]Decision, error) {
	o, err := decodeObject(data)
	if err != nil {
		return nil, err
	}
	var rows []Decision
	for project, raw := range o {
		subjects := obj(raw)
		if project == "" || subjects == nil {
			return nil, errors.New("inbox: expected decisions by project and subject")
		}
		for subject, raw := range subjects {
			o := obj(raw)
			d, err := decisionRow(ProjectID(project), o)
			// OpenDecision requires a string title and a signed millisecond timestamp.
			if _, ok := o["title"].(string); err != nil || !ok || !d.RequestedAt.Present {
				continue
			}
			d.Status, d.Subject = "open", SubjectID(subject)
			rows = append(rows, d)
		}
	}
	slices.SortFunc(rows, func(a, b Decision) int {
		if c := cmp.Compare(a.RequestedAt.Millis, b.RequestedAt.Millis); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Ref.Project, b.Ref.Project); c != 0 {
			return c
		}
		return cmp.Compare(a.Ref.ID, b.Ref.ID)
	})
	return rows, nil
}

// decodeDecision decodes an answer result without accepting publication evidence.
func decodeDecision(project ProjectID, data []byte) (decisionRead, error) {
	return decodeDecisionResult(project, data, false)
}

func decodeDecisionDetail(project ProjectID, data []byte) (decisionRead, error) {
	return decodeDecisionResult(project, data, true)
}

func decodeDecisionResult(project ProjectID, data []byte, fromDetail bool) (decisionRead, error) {
	o, err := decodeObject(data)
	if err != nil {
		return decisionRead{}, err
	}
	text, hasText := o["text"].(string)
	r, err := readDecision(project, obj(o["decision"]), text, hasText)
	if err != nil {
		return decisionRead{}, err
	}
	then := obj(o["then"])
	outcome := obj(then["outcome"])
	r.Row.Then.Status, r.Row.Then.Outcome = str(then["status"]), str(outcome["status"])
	r.Row.Then.Error = str(obj(outcome["error"])["message"])
	r.Repeated = yes(o["repeated"])
	r.fromDetail = fromDetail
	if fromDetail {
		r.Row.publication = decodePublication(r.Row, o, data)
	}
	return r, nil
}

func decisionRow(project ProjectID, o object) (Decision, error) {
	id := DecisionID(str(o["id"]))
	conv := ConversationID(unsigned(o["conversation"]))
	if id == "" || conv == 0 {
		return Decision{}, errors.New("expected decision ID and conversation ID")
	}
	return Decision{
		Ref: DecisionRef{project, id}, Conv: ConvRef{project, conv}, Subject: SubjectID(str(o["subject"])),
		Title: str(o["title"]), Status: str(o["status"]), Basis: EntryID(unsigned(o["basis"])),
		RequestedAt: stamp(o["requestedAt"]), AnsweredAt: stamp(o["at"]),
		Choice: ChoiceID(str(o["choice"])), By: DeviceID(str(o["by"])), Continuation: TaskID(unsigned(o["continuation"])),
		Then: ThenTask{Kind: str(obj(o["then"])["task"])}, AnnotationImages: yes(o["annotationImages"]),
	}, nil
}

func readDecision(project ProjectID, o object, text string, hasText bool) (decisionRead, error) {
	d, err := decisionRow(project, o)
	if err != nil {
		return decisionRead{}, err
	}
	d.Text, d.HasText = text, hasText
	if annotations := array(o["annotations"]); d.Status == "answered" && annotations != nil {
		b, _ := json.Marshal(annotations)
		d.recordedNotes = string(b)
	}
	r := decisionRead{Row: d}
	for i, c := range array(o["choices"]) {
		if choice := ChoiceID(str(c)); choice != "" {
			r.Choices = append(r.Choices, Choice{Decision: d.Ref, ID: choice, Index: i})
		}
	}
	for i, raw := range array(o["annotations"]) {
		a := obj(raw)
		body, ok := a["text"].(string)
		if !ok {
			continue
		}
		n := Note{Decision: d.Ref, Index: i, Text: body, Scope: WholeNote}
		if value := a["range"]; value != nil {
			n.Scope = UnmappedNote
			v := obj(value)
			start, okStart := v["start"].(json.Number)
			end, okEnd := v["end"].(json.Number)
			if hasText && okStart && okEnd {
				s, errS := start.Int64()
				e, errE := end.Int64()
				if errS == nil && errE == nil {
					if bs, be, ok := byteRange(text, s, e); ok {
						n.Scope, n.Start, n.End = PassageNote, bs, be
					}
				}
			}
		}
		r.Notes = append(r.Notes, n)
	}
	return r, nil
}

// byteRange converts a UTF-16 range without rounding across a surrogate pair.
func byteRange(text string, start, end int64) (int, int, bool) {
	if start < 0 || end < start || end > int64(len(text)) {
		return 0, 0, false
	}
	var units int64
	first := -1
	for i, r := range text {
		if units == start {
			first = i
		}
		if units == end {
			return first, i, first >= 0
		}
		if units > end {
			return 0, 0, false
		}
		units++
		if r > 0xffff {
			units++
		}
	}
	if units == start {
		first = len(text)
	}
	return first, len(text), first >= 0 && units == end
}

// decodeRefusal reads only the already identified refusal payload; it never
// interprets status codes, ends a stream, or chooses a write outcome.
func decodeRefusal(project ProjectID, data []byte) (refusalRead, error) {
	o, err := decodeObject(data)
	if err != nil {
		return refusalRead{}, err
	}
	code := str(o["code"])
	if code == "" {
		return refusalRead{}, errors.New("refusal has no code")
	}
	r := refusalRead{Refusal: Refusal{Code: code, Message: str(o["message"])}, Problems: readProblems(o["errors"])}
	// Optional context cannot invalidate an otherwise explicit refusal.
	r.Decision, _ = readDecision(project, obj(o["decision"]), "", false)
	r.Open, _ = readDecision(project, obj(o["open"]), "", false)
	r.Project, _ = readProject(obj(o["project"]))
	return r, nil
}

func readProblems(raw any) []Problem {
	var problems []Problem
	for _, v := range array(raw) {
		if o := obj(v); o != nil {
			problems = append(problems, Problem{Path: str(o["path"]), Keyword: str(o["keyword"]), Message: str(o["message"])})
		}
	}
	return problems
}
