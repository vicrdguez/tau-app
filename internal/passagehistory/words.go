package passagehistory

import (
	"unicode"

	"tau/internal/content"
)

// wordMarks accents one unambiguous changed run. A disjoint edit with shared
// words inside the run, or a rewrite with no shared surrounding words, stays
// a whole-paragraph edit instead of painting a speculative word diff.
func wordMarks(now, old Version) []content.ByteSpan {
	a, b := tokens(now.Markdown()), tokens(old.Markdown())
	i, j, k := 0, len(a), len(b)
	commonWord := false
	for i < j && i < k && a[i].text == b[i].text {
		commonWord = commonWord || a[i].word
		i++
	}
	for i < j && i < k && a[j-1].text == b[k-1].text {
		commonWord = commonWord || a[j-1].word
		j--
		k--
	}
	if !commonWord || i == j {
		return nil
	}
	seen := make(map[string]bool, k-i)
	for _, t := range b[i:k] {
		if t.word {
			seen[t.text] = true
		}
	}
	hasWord := false
	for _, t := range a[i:j] {
		if seen[t.text] {
			return nil
		}
		hasWord = hasWord || t.word
	}
	if !hasWord {
		return nil
	}
	return []content.ByteSpan{{Start: now.Span.Start + a[i].start, End: now.Span.Start + a[j-1].end}}
}

type token struct {
	text       string
	start, end int
	word       bool
}

func tokens(s string) []token {
	var out []token
	start, word, space := 0, false, true
	for i, r := range s {
		next := unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r)
		if word && next {
			continue
		}
		if !space {
			out = append(out, token{s[start:i], start, i, word})
		}
		start, word, space = i, next, unicode.IsSpace(r)
	}
	if !space {
		out = append(out, token{s[start:], start, len(s), word})
	}
	return out
}
