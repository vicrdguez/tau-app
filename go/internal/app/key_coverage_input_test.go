package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"tau/go/internal/keys"
)

// Drive physical events through Tester (not App.onKey or Handler calls).
func coveragePress(t *testing.T, tt *ui.Tester, spelling string) {
	t.Helper()
	seq, err := keys.Parse(spelling)
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range seq {
		mods, key := coverageChord(t, token)
		if active, noIME := tt.TextInputActive(); active && noIME && len(token) == 1 && mods&^ui.Shift == 0 {
			// Normal/Visual modal editors take printable input from the
			// native text event, not the bare key-down used by a list.
			editorTypeKey(tt, mods, key, string(token), false)
		} else {
			tt.Key(mods, key)
		}
	}
}

func coverageChord(t *testing.T, token keys.Key) (ui.Modifiers, ui.Key) {
	t.Helper()
	s := string(token)
	var mods ui.Modifiers
	if len(s) > 1 && strings.HasPrefix(s, "<") && strings.HasSuffix(s, ">") {
		s = s[1 : len(s)-1]
		for len(s) > 2 && s[1] == '-' {
			switch s[0] {
			case 'C':
				mods |= ui.Ctrl
			case 'M':
				mods |= ui.Alt
			case 'D':
				mods |= ui.Cmd
			case 'S':
				mods |= ui.Shift
			default:
				t.Fatalf("unsupported modifier in %s", token)
			}
			s = s[2:]
		}
	}
	if len(s) == 1 {
		c := s[0]
		switch {
		case 'a' <= c && c <= 'z':
			return mods, ui.KeyA + ui.Key(c-'a')
		case 'A' <= c && c <= 'Z':
			return mods | ui.Shift, ui.KeyA + ui.Key(c-'A')
		case '0' <= c && c <= '9':
			return mods, ui.Key0 + ui.Key(c-'0')
		}
		if i := strings.IndexByte(")!@#$%^&*(", c); i != -1 {
			return mods | ui.Shift, ui.Key0 + ui.Key(i)
		}
		for _, p := range []struct {
			key   ui.Key
			chars string
		}{
			{ui.KeyMinus, "-_"}, {ui.KeyEqual, "=+"}, {ui.KeyComma, ",<"}, {ui.KeyPeriod, ".>"},
			{ui.KeySlash, "/?"}, {ui.KeySemicolon, ";:"}, {ui.KeyQuote, "'\""}, {ui.KeyBracketLeft, "[{"},
			{ui.KeyBracketRight, "]}"}, {ui.KeyBackslash, "\\|"}, {ui.KeyBackquote, "`~"},
		} {
			if i := strings.IndexByte(p.chars, c); i != -1 {
				if i == 1 {
					mods |= ui.Shift
				}
				return mods, p.key
			}
		}
	}
	switch s {
	case " ", "Space":
		return mods, ui.KeySpace
	case "CR":
		return mods, ui.KeyEnter
	case "Esc":
		return mods, ui.KeyEscape
	case "Tab":
		return mods, ui.KeyTab
	case "BS":
		return mods, ui.KeyBackspace
	case "Del":
		return mods, ui.KeyDelete
	case "Up":
		return mods, ui.KeyUp
	case "Down":
		return mods, ui.KeyDown
	case "Left":
		return mods, ui.KeyLeft
	case "Right":
		return mods, ui.KeyRight
	}
	t.Fatalf("no native key event for %s", token)
	return 0, 0
}
