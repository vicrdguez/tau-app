package app

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui/markdown/parser"

	"tau/internal/client"
	"tau/internal/content"
)

var verbs = [...]struct{ Working, Done string }{
	{"Sautéing…", "Sautéed"},
	{"Cooking…", "Cooked"},
	{"Ionizing…", "Ionized"},
	{"Zigzagging…", "Zigzagged"},
	{"Razzle-dazzling…", "Razzle-dazzled"},
	{"Photosynthesizing…", "Photosynthesized"},
	{"Nucleating…", "Nucleated"},
	{"Brewing…", "Brewed"},
	{"Combobulating…", "Combobulated"},
	{"Boogieing…", "Boogied"},
	{"Befuddling…", "Befuddled"},
	{"Alchemizing…", "Alchemized"},
	{"Conjuring…", "Conjured"},
	{"Baking…", "Baked"},
	{"Simmering…", "Simmered"},
	{"Blanching…", "Blanched"},
}

const workingBeatMs = 4000

func workingVerb(task uint64, motion bool, now int64) string {
	if motion {
		beat := now / workingBeatMs
		if now%workingBeatMs < 0 {
			beat--
		}
		task += uint64(beat)
	}
	return verbs[task%uint64(len(verbs))].Working
}

func summaryCopy(head uint64, ms int64) string {
	return verbs[head%uint64(len(verbs))].Done + " for " + span(ms)
}

func span(ms int64) string {
	if ms < 10000 {
		return fmt.Sprintf("%d.%d s", ms/1000, ms%1000/100)
	}
	s := ms / 1000
	switch {
	case s < 60:
		return fmt.Sprintf("%d s", s)
	case s < 3600:
		return fmt.Sprintf("%d m", s/60)
	case s < 86400:
		return fmt.Sprintf("%d h %d m", s/3600, s%3600/60)
	case s < 604800:
		return fmt.Sprintf("%d d %d h", s/86400, s%86400/3600)
	default:
		return fmt.Sprintf("%d d", s/86400)
	}
}

func deferredEntryCopy(e client.Entry) (status, action string) {
	var size string
	switch {
	case e.StoredBytes >= 1<<30:
		size = fmt.Sprintf("%.2f GiB", float64(e.StoredBytes)/(1<<30))
	case e.StoredBytes >= 1<<20:
		size = fmt.Sprintf("%.2f MiB", float64(e.StoredBytes)/(1<<20))
	case e.StoredBytes >= 1<<10:
		size = fmt.Sprintf("%.2f KiB", float64(e.StoredBytes)/(1<<10))
	default:
		size = fmt.Sprintf("%d B", e.StoredBytes)
	}
	switch {
	case e.Loading:
		return "Loading entry… · " + size, "Load (Enter)"
	case e.LoadError != "":
		return "Could not load entry · " + size + " · " + content.Plain(e.LoadError), "Retry (Enter)"
	default:
		return "Entry not loaded · " + size, "Load (Enter)"
	}
}

func toolArgument(b client.Block) (preview, input string) {
	if b.Name == "codemode" && b.Argument == "code" || b.Name == "bash" && b.Argument == "command" {
		for line := range strings.SplitSeq(b.ArgumentText, "\n") {
			if strings.TrimSpace(line) != "" {
				return line, b.ArgumentText
			}
		}
		return "", b.ArgumentText
	}
	// Arguments is the tool's formatted display value, not a protocol
	// envelope. Pull out only the common preview fields; keep the full
	// display value for disclosure whenever the preview would omit fields.
	var fields map[string]json.RawMessage
	_ = json.Unmarshal([]byte(b.Arguments), &fields)
	for _, name := range []string{"command", "query", "path", "text"} {
		var value string
		raw := fields[name]
		if b.Argument == name {
			value = b.ArgumentText
		} else if len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, &value) != nil {
			continue
		}
		first, _, _ := strings.Cut(value, "\n")
		if name == "query" {
			first = "\"" + first + "\""
		}
		if len(fields) > 1 {
			return first, b.Arguments
		}
		if strings.Contains(strings.TrimSuffix(value, "\n"), "\n") || utf8.RuneCountInString(first) > 48 {
			return first, value
		}
		return first, ""
	}
	if b.Arguments == "null" {
		return "", ""
	}
	preview = strings.Join(strings.Fields(b.Arguments), " ")
	if len(fields) > 0 || utf8.RuneCountInString(preview) > 48 {
		input = b.Arguments
	}
	return preview, input
}

func lastOutputLines(text string) string {
	text = strings.TrimSuffix(text, "\n")
	end := len(text)
	for range 6 {
		end = strings.LastIndexByte(text[:end], '\n')
		if end < 0 {
			return text
		}
	}
	return text[end+1:]
}

func workingPhase(c client.Conv) string {
	if len(c.Tools) > 0 {
		phase := "running " + c.Tools[0].Name
		if len(c.Tools) > 1 {
			phase += fmt.Sprintf(" · +%d more", len(c.Tools)-1)
		}
		return phase
	}
	if n := len(c.Tail); n != 0 {
		b := c.Tail[n-1]
		switch b.Kind {
		case client.ThinkingBlock:
			return "thinking"
		case client.TextBlock:
			return "writing"
		case client.ToolCallBlock:
			return "calling " + b.Name
		}
	}
	if c.Live.Generation > 1 {
		return fmt.Sprintf("retrying · attempt %d", c.Live.Generation)
	}
	return "waiting for the model"
}

// Thinking labels reuse the parser's blocks to skip fenced code. Whole bold
// lines and headings take precedence over first sentences of paragraphs.
func readerThinkingSteps(text string) []string {
	d := parser.Parse(text)
	var heads, body []string
	for i := range d.Children(0) {
		b := d.Block(i)
		src := text[b.Start:b.End]
		if b.Kind == parser.Heading && strings.HasPrefix(src, "#") {
			title := strings.TrimSpace(strings.TrimLeft(src, "#"))
			if noHashes := strings.TrimRight(title, "#"); strings.HasSuffix(noHashes, " ") {
				title = strings.TrimSpace(noHashes)
			}
			if title != "" {
				heads = append(heads, title)
			}
		}
		if b.Kind != parser.Paragraph {
			continue
		}
		for line := range strings.SplitSeq(src, "\n") {
			line = strings.TrimSpace(line)
			for _, mark := range []string{"**", "__"} {
				if len(line) > 4 && strings.HasPrefix(line, mark) && strings.HasSuffix(line, mark) {
					if title := strings.TrimSpace(line[2 : len(line)-2]); title != "" && !strings.Contains(title, mark) {
						heads = append(heads, title)
					}
				}
			}
		}
		p := strings.Join(strings.Fields(src), " ")
		for j, c := range p {
			if c == '.' || c == '!' || c == '?' {
				if next, _ := utf8.DecodeRuneInString(p[j+1:]); unicode.IsSpace(next) {
					p = p[:j+1]
					break
				}
			}
		}
		if p != "" {
			body = append(body, p)
		}
	}
	if len(heads) > 0 {
		return heads
	}
	return body
}
