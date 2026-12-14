package client

import (
	"encoding/json"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// DecisionPublication describes a published document within the original
// Decision.Text. Start and End are UTF-8 byte offsets. Document is an opaque
// project-local identity, not display text. A zero Previous certifies a first
// publication; otherwise Previous and PreviousBasis name its predecessor.
type DecisionPublication struct {
	Document      string
	Number        int64
	Start, End    int
	Previous      DecisionRef
	PreviousBasis EntryID
}

// Value equality matters to snapshot subscribers. The text string shares its
// immutable bytes with the row; keep the binding even if callers copy and
// edit the public fields of their copy of Decision.
type decisionPublication struct {
	value DecisionPublication
	ref   DecisionRef
	basis EntryID
	text  string
}

// Publication returns a copy of the wire evidence only for its exact source.
// The desktop still checks Markdown boundaries and qualifies the predecessor.
func (d Decision) Publication() (DecisionPublication, bool) {
	p := d.publication
	if p.value.Number == 0 || !d.HasText || d.Refusal.Code != "" || d.Ref != p.ref || d.Basis != p.basis || d.Text != p.text {
		return DecisionPublication{}, false
	}
	return p.value, true
}

const maxSafeInteger = 1<<53 - 1

func publicationInteger(v any) (int64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := n.Int64()
	return i, err == nil && i >= 0 && i <= maxSafeInteger
}

func publicationDecisionID(v any) (DecisionID, bool) {
	id, ok := v.(string) // a wireString contains an unpaired surrogate
	hash := strings.LastIndexByte(id, '#')
	if !ok || hash <= 0 || hash == len(id)-1 || strings.ContainsAny(id, "\x00\r\n\u2028\u2029") {
		return "", false
	}
	suffix := id[hash+1:]
	_, err := strconv.ParseUint(suffix, 10, 53)
	return DecisionID(id), err == nil && suffix[0] >= '1' && suffix[0] <= '9'
}

// Only a successful /v1/decision result can certify a publication. Keep the
// ordinary decoder's display behavior, but never use its replacements as
// proof of what was in a text or predecessor ID on the wire.
func decodePublication(d Decision, result object, raw []byte) decisionPublication {
	if !d.HasText || d.Basis == 0 || d.Basis > maxSafeInteger || obj(result["publication"]) == nil || !utf8.Valid(raw) {
		return decisionPublication{}
	}
	if hasWireSurrogateEscape(raw) {
		v, err := decodeWireFrameValue(raw)
		if err != nil {
			return decisionPublication{}
		}
		result = obj(v)
		if text, ok := result["text"].(string); !ok || text != d.Text || str(obj(result["decision"])["id"]) != string(d.Ref.ID) {
			return decisionPublication{}
		}
	}
	p := obj(result["publication"])
	document, _ := wireText(p["document"])
	// Tau uses JavaScript trim for the blank check. Keep the original identity.
	if strings.TrimFunc(document, func(r rune) bool { return r == '\ufeff' || r != '\u0085' && unicode.IsSpace(r) }) == "" {
		return decisionPublication{}
	}
	number, numberOK := publicationInteger(p["number"])
	body := obj(p["body"])
	start, startOK := publicationInteger(body["start"])
	end, endOK := publicationInteger(body["end"])
	if !numberOK || number == 0 || !startOK || !endOK || start >= end {
		return decisionPublication{}
	}
	bs, be, ok := byteRange(d.Text, start, end)
	if !ok {
		return decisionPublication{}
	}
	pub := DecisionPublication{Document: document, Number: number, Start: bs, End: be}
	prev, present := p["previous"]
	if !present {
		return decisionPublication{}
	}
	if prev != nil {
		link := obj(prev)
		id, idOK := publicationDecisionID(link["decision"])
		basis, basisOK := publicationInteger(link["basis"])
		if !idOK || id == d.Ref.ID || !basisOK || basis == 0 {
			return decisionPublication{}
		}
		pub.Previous, pub.PreviousBasis = DecisionRef{d.Ref.Project, id}, EntryID(basis)
	}
	return decisionPublication{value: pub, ref: d.Ref, basis: d.Basis, text: d.Text}
}
