// Package keys loads the desktop keymap and resolves keys without knowing the UI,
// the editor's text, or the target a command acts on.
package keys

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Key is one canonical desktop key: a printable rune (including Space as " ")
// or a chord/named key in TOML notation. Parse normalizes spellings and modifiers.
type Key string

const (
	space Key = " "
	esc   Key = "<Esc>"
	enter Key = "<CR>"
	label Key = "<label>"
)

// Parse reads keymap.toml notation; for example, <leader>oh and <D-CR>.
func Parse(s string) ([]Key, error) { return parse(s, space) }

func parse(s string, leader Key) ([]Key, error) {
	if s == "" || !utf8.ValidString(s) {
		return nil, fmt.Errorf("invalid key sequence %q", s)
	}
	var keys []Key
	for rest := s; rest != ""; {
		r, n := utf8.DecodeRuneInString(rest)
		if r == '<' {
			end := strings.IndexByte(rest, '>')
			if end > 1 {
				k, ok := angle(rest[1:end], leader)
				if !ok {
					return nil, fmt.Errorf("invalid key %q", rest[:end+1])
				}
				keys = append(keys, k)
				rest = rest[end+1:]
				continue
			}
			// A lone '<' is printable; a named key without '>' is a typo.
			if end < 0 && len(rest) > 1 {
				return nil, fmt.Errorf("unclosed key in %q (write a literal '<' as <lt>)", s)
			}
		}
		if !unicode.IsPrint(r) {
			return nil, fmt.Errorf("non-printing key in %q", s)
		}
		keys = append(keys, Key(rest[:n]))
		rest = rest[n:]
	}
	return keys, nil
}

const modifiers = "CMDS"

func splitChord(s string) (mods uint8, base string, ok bool) {
	for len(s) > 2 && s[1] == '-' {
		i := strings.IndexByte(modifiers, s[0])
		if i < 0 || mods&(1<<i) != 0 {
			return 0, "", false
		}
		mods |= 1 << i
		s = s[2:]
	}
	return mods, s, true
}

func angle(s string, leader Key) (Key, bool) {
	mods, base, ok := splitChord(s)
	if !ok {
		return "", false
	}
	switch base {
	case "leader":
		if mods == 0 {
			return leader, true
		}
		return "", false
	case "Enter":
		base = "CR"
	case "Space", "lt", "gt":
		if mods == 0 {
			return Key(map[string]string{"Space": " ", "lt": "<", "gt": ">"}[base]), true
		}
	case "label":
		if mods != 0 {
			return "", false
		}
	case "CR", "Esc", "Tab", "BS", "Del", "Up", "Down", "Left", "Right", "Home", "End", "PageUp", "PageDown":
	default:
		r, n := utf8.DecodeRuneInString(base)
		if mods == 0 || n != len(base) || !unicode.IsPrint(r) || r == ' ' {
			return "", false
		}
		if r == '<' || r == '>' {
			base = map[rune]string{'<': "lt", '>': "gt"}[r]
		}
	}
	var out strings.Builder
	out.WriteByte('<')
	for i := range len(modifiers) {
		if mods&(1<<i) != 0 {
			out.WriteByte(modifiers[i])
			out.WriteByte('-')
		}
	}
	out.WriteString(base)
	out.WriteByte('>')
	return Key(out.String()), true
}

// Written serializes a sequence for settings.toml.
func Written(seq []Key) string {
	var out strings.Builder
	for _, k := range seq {
		switch k {
		case space:
			out.WriteString("<leader>")
		case "<":
			out.WriteString("<lt>")
		default:
			out.WriteString(string(k))
		}
	}
	return out.String()
}

// Display renders the design's ␣, ⏎, ⌘ and ⌥ notation.
func Display(seq []Key) string { return describe(seq, false) }

// Spoken names the keys for accessibility, e.g. "Space Semicolon".
func Spoken(seq []Key) string { return describe(seq, true) }

func describe(seq []Key, spoken bool) string {
	var out strings.Builder
	prevNamed := false
	for i, key := range seq {
		base := string(key)
		var mods uint8
		if len(base) > 2 && base[0] == '<' && base[len(base)-1] == '>' {
			mods, base, _ = splitChord(base[1 : len(base)-1])
		}
		if base == "lt" {
			base = "<"
		} else if base == "gt" {
			base = ">"
		} else if base == "Space" {
			base = " "
		}
		word := base
		if spoken {
			if name, ok := spokenNames[base]; ok {
				word = name
			} else if utf8.RuneCountInString(base) == 1 {
				r, _ := utf8.DecodeRuneInString(base)
				if unicode.IsUpper(r) {
					mods |= 1 << 3
				}
				if mods != 0 {
					word = strings.ToUpper(base)
				}
			}
		} else {
			switch base {
			case " ":
				word = "␣"
			case "CR":
				word = "⏎"
			case "PageUp":
				word = "PgUp"
			case "PageDown":
				word = "PgDn"
			default:
				if mods&0b0110 != 0 && utf8.RuneCountInString(base) == 1 {
					word = strings.ToUpper(base)
				}
			}
		}
		named := utf8.RuneCountInString(word) > 1
		if i > 0 && (spoken || named || prevNamed) {
			out.WriteByte(' ')
		}
		order := [...]uint8{1, 2, 0, 3}
		names := [...]string{"C-", "⌥", "⌘", "S-"}
		if spoken {
			order = [...]uint8{0, 1, 3, 2}
			names = [...]string{"Control-", "Option-", "Command-", "Shift-"}
		}
		for _, bit := range order {
			if mods&(1<<bit) != 0 {
				out.WriteString(names[bit])
			}
		}
		out.WriteString(word)
		prevNamed = named
	}
	return out.String()
}

var spokenNames = map[string]string{
	" ": "Space", "CR": "Return", "Esc": "Escape", "BS": "Delete", "Del": "Forward Delete",
	"Up": "Up Arrow", "Down": "Down Arrow", "Left": "Left Arrow", "Right": "Right Arrow", "label": "a hint label",
	".": "Period", ",": "Comma", ";": "Semicolon", ":": "Colon", "/": "Slash", "\\": "Backslash", "?": "Question mark",
	"!": "Exclamation mark", "[": "Left bracket", "]": "Right bracket", "(": "Left parenthesis", ")": "Right parenthesis",
	"{": "Left brace", "}": "Right brace", "<": "Less than", ">": "Greater than", "-": "Minus", "+": "Plus", "=": "Equals",
	"_": "Underscore", "'": "Apostrophe", `"`: "Quote", "`": "Backtick", "~": "Tilde", "#": "Number sign", "$": "Dollar",
	"%": "Percent", "^": "Caret", "&": "Ampersand", "*": "Asterisk", "@": "At", "|": "Vertical bar",
}

func digit(k Key) bool { return len(k) == 1 && k[0] >= '0' && k[0] <= '9' }

func chord(k Key) (mods uint8, base string) {
	s := string(k)
	if len(s) > 2 && s[0] == '<' && s[len(s)-1] == '>' {
		mods, base, _ = splitChord(s[1 : len(s)-1])
	} else {
		base = s
	}
	return mods, base
}
