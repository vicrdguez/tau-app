package client

import (
	"bytes"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Only strings with unpaired surrogates need wireString. It holds UTF-8
// plus a three-byte encoding of each lone UTF-16 surrogate (WTF-8).
// Pairs are stored as a single scalar. Display strings never contain WTF-8.
type wireString string

func wireText(v any) (string, bool) {
	switch s := v.(type) {
	case string:
		return s, true
	case wireString:
		return string(s), true
	}
	return "", false
}

func wireTextValue(s string) any {
	if utf8.ValidString(s) {
		return s
	}
	return wireString(s)
}

func (s wireString) display() string {
	var out strings.Builder
	out.Grow(len(s))
	for rest := string(s); len(rest) > 0; {
		r, n := utf8.DecodeRuneInString(rest)
		if n == 1 && r == utf8.RuneError {
			out.WriteRune(utf8.RuneError)
			n = 3 // one lone surrogate, not three replacement characters
		} else {
			out.WriteString(rest[:n])
		}
		rest = rest[n:]
	}
	return out.String()
}

func (s wireString) MarshalJSON() ([]byte, error) { return json.Marshal(s.display()) }

// Protocol names and paths keep the standard JSON decoder's string behavior.
func wireDisplayText(v any) (string, bool) {
	if s, ok := v.(wireString); ok {
		return s.display(), true
	}
	s, ok := v.(string)
	return s, ok
}

func appendWireText(text, suffix string) any {
	// Only the two units at the join can form a new pair.
	if len(text) >= 3 && len(suffix) >= 3 {
		i := len(text) - 3
		hi, lo := surrogateAt(text[i:]), surrogateAt(suffix)
		if hi >= 0xd800 && hi <= 0xdbff && lo >= 0xdc00 && lo <= 0xdfff {
			return wireTextValue(text[:i] + string(utf16.DecodeRune(hi, lo)) + suffix[3:])
		}
	}
	// The caller found at least one lone surrogate, and the join did not consume it.
	return wireString(text + suffix)
}

func surrogateAt(s string) rune {
	if s[0] != 0xed || s[1] < 0xa0 || s[1] > 0xbf || s[2]&0xc0 != 0x80 {
		return 0
	}
	return 0xd000 | rune(s[1]&0x3f)<<6 | rune(s[2]&0x3f)
}

// Read the same JSON grammar as the regular decoder, but use the raw token
// spelling to recover lone escapes before the decoder can erase them. Only
// frames containing a candidate surrogate escape use this path.
func readWireValue(d *json.Decoder, raw []byte) (any, error) {
	start := d.InputOffset()
	token, err := d.Token()
	if err != nil {
		return nil, err
	}
	switch v := token.(type) {
	case string:
		if strings.ContainsRune(v, utf8.RuneError) {
			quoted := raw[start:d.InputOffset()]
			if i := bytes.IndexByte(quoted, '"'); i >= 0 {
				return preserveWireSurrogates(string(quoted[i:]), v), nil
			}
		}
		return v, nil
	case json.Delim:
		switch v {
		case '{':
			obj := make(map[string]any)
			for d.More() {
				key, err := d.Token() // object names keep ordinary JSON semantics
				if err != nil {
					return nil, err
				}
				child, err := readWireValue(d, raw)
				if err != nil {
					return nil, err
				}
				obj[key.(string)] = child
			}
			_, err := d.Token()
			return obj, err
		case '[':
			list := []any{}
			for d.More() {
				child, err := readWireValue(d, raw)
				if err != nil {
					return nil, err
				}
				list = append(list, child)
			}
			_, err := d.Token()
			return list, err
		default:
			return nil, errWireFrame
		}
	}
	return token, nil
}

func hasWireSurrogateEscape(raw []byte) bool {
	return bytes.Contains(raw, []byte(`\ud`)) || bytes.Contains(raw, []byte(`\uD`))
}

func decodeWireFrameValue(raw []byte) (any, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber() // keep IDs and op offsets exact
	var value any
	var err error
	if hasWireSurrogateEscape(raw) {
		// Validate nesting depth and grammar before walking individual tokens.
		if !json.Valid(raw) {
			return nil, errWireFrame
		}
		value, err = readWireValue(d, raw)
	} else {
		err = d.Decode(&value)
	}
	if err != nil || d.Decode(new(any)) != io.EOF {
		return nil, errWireFrame
	}
	return value, nil
}

// quoted is an already validated JSON string. Decode ordinary stretches via
// json.Unmarshal, and copy only unpaired surrogate escapes into WTF-8.
func preserveWireSurrogates(quoted, decoded string) any {
	body := quoted[1 : len(quoted)-1]
	var out strings.Builder
	start := 0
	writeSpan := func(end int) {
		if start != end {
			var span string
			_ = json.Unmarshal([]byte(`"`+body[start:end]+`"`), &span)
			out.WriteString(span)
		}
	}
	for i := 0; i < len(body); {
		if body[i] != '\\' {
			i++
			continue
		}
		r := surrogateEscape(body[i:])
		if r == 0 {
			i += 2 // including an escaped backslash; never read its 'u' as an escape
			continue
		}
		if r <= 0xdbff && surrogateEscape(body[i+6:]) >= 0xdc00 {
			i += 12
			continue
		}
		writeSpan(i)
		out.WriteByte(byte(0xe0 | r>>12))
		out.WriteByte(byte(0x80 | (r>>6)&0x3f))
		out.WriteByte(byte(0x80 | r&0x3f))
		i += 6
		start = i
	}
	if start == 0 {
		return decoded
	}
	writeSpan(len(body))
	return wireString(out.String())
}

func surrogateEscape(s string) rune {
	if len(s) < 6 || s[0] != '\\' || s[1] != 'u' || s[2] != 'd' && s[2] != 'D' {
		return 0
	}
	n, err := strconv.ParseUint(s[2:6], 16, 16)
	if err != nil || n < 0xd800 || n > 0xdfff {
		return 0
	}
	return rune(n)
}
