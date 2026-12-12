package main

import (
	"errors"
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/scanner"
	"go/token"
	"io/fs"
	"os"
	"path"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type lineCounts struct{ App, Test int }

func (c lineCounts) add(d lineCounts) lineCounts {
	return lineCounts{c.App + d.App, c.Test + d.Test}
}

type locReport struct {
	Rust, Go      lineCounts
	RustCrates    map[string]lineCounts // crate directory name
	RustModules   map[string]lineCounts // crate[/top-level module], or crate/{bin,tests,benches,examples}
	GoPackages    map[string]lineCounts // slash-separated package directories relative to root
	RustFiles     int                   // reached files, including empty modules
	UnreachedRust []string              // sorted paths relative to root; not counted
}

// countLines counts sources in a checkout without building either app. An
// absent language tree is OK (e.g. when counting the pre-Go Rust baseline).
func countLines(root string) (locReport, error) {
	var r locReport
	src := os.DirFS(root)
	if info, err := fs.Stat(src, "."); err != nil {
		return r, err
	} else if !info.IsDir() {
		return r, fmt.Errorf("%s is not a directory", root)
	}
	r.RustCrates = map[string]lineCounts{}
	r.RustModules = map[string]lineCounts{}
	r.GoPackages = map[string]lineCounts{}
	if err := r.countRust(src); err != nil {
		return locReport{}, err
	}
	if err := r.countGo(src); err != nil {
		return locReport{}, err
	}
	return r, nil
}

func walkSources(src fs.FS, dir string, skip func(string) bool, file func(string) error) error {
	return fs.WalkDir(src, dir, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			if name == dir && errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			if skip(d.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		return file(name)
	})
}

func (r *locReport) countGo(src fs.FS) error {
	count := func(name string) error {
		if !strings.HasSuffix(name, ".go") {
			return nil
		}
		data, err := fs.ReadFile(src, name)
		if err != nil {
			return err
		}
		c, generated, err := goLines(name, data)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if !generated {
			r.Go = r.Go.add(c)
			dir := path.Dir(name)
			r.GoPackages[dir] = r.GoPackages[dir].add(c)
		}
		return nil
	}
	if err := walkSources(src, "go", func(dir string) bool { return dir == "testdata" || dir == "vendor" }, count); err != nil {
		return err
	}
	const embed = "design/embed.go"
	if _, err := fs.Stat(src, embed); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	return count(embed)
}

func goLines(name string, data []byte) (lineCounts, bool, error) {
	var s scanner.Scanner
	var scanErr error
	f := token.NewFileSet().AddFile(name, -1, len(data))
	s.Init(f, data, func(p token.Position, msg string) {
		if scanErr == nil {
			scanErr = fmt.Errorf("line %d: %s", f.PositionFor(f.Pos(p.Offset), false).Line, msg)
		}
	}, scanner.ScanComments)
	var comments ast.CommentGroup
	pos, tok, lit := s.Scan()
	for tok == token.COMMENT {
		comments.List = append(comments.List, &ast.Comment{Slash: pos, Text: lit})
		pos, tok, lit = s.Scan()
	}
	// Only the header is needed by the standard generated-file detector.
	if ast.IsGenerated(&ast.File{Package: pos, Comments: []*ast.CommentGroup{&comments}}) {
		return lineCounts{}, true, nil
	}
	e, err := goConstraint(f, comments.List, data)
	if err != nil {
		return lineCounts{}, false, err
	}
	isTest := strings.HasSuffix(name, "_test.go") || requiresE2E(e)
	lines, last := 0, 0
	for ; tok != token.EOF; pos, tok, lit = s.Scan() {
		if tok == token.COMMENT || tok == token.SEMICOLON && lit == "\n" {
			continue
		}
		start := f.PositionFor(pos, false).Line // ignore //line directives
		end := start + strings.Count(lit, "\n")
		lines += end - max(last, start-1)
		last = end
	}
	if isTest {
		return lineCounts{Test: lines}, false, scanErr
	}
	return lineCounts{App: lines}, false, scanErr
}

func goConstraint(f *token.File, comments []*ast.Comment, data []byte) (constraint.Expr, error) {
	var modern string
	for _, c := range comments {
		if !constraint.IsGoBuild(c.Text) {
			continue
		}
		offset := f.Offset(c.Pos())
		start := f.Offset(f.LineStart(f.PositionFor(c.Pos(), false).Line))
		if strings.TrimSpace(strings.TrimPrefix(string(data[start:offset]), "\ufeff")) != "" {
			continue // not a directive on its own physical line
		}
		if modern != "" {
			return nil, errors.New("multiple //go:build constraints")
		}
		modern = c.Text
	}
	if modern != "" {
		return constraint.Parse(modern) // takes precedence over legacy directives
	}

	// Legacy lines must precede the last blank line in the initial run of
	// blank lines and line comments. A block comment ends that run.
	text := strings.TrimPrefix(string(data), "\ufeff")
	legacyEnd, offset := 0, len(data)-len(text)
	for line := range strings.SplitAfterSeq(text, "\n") {
		offset += len(line)
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			legacyEnd = offset
		} else if !strings.HasPrefix(trimmed, "//") {
			break
		}
	}
	var legacy constraint.Expr
	for _, c := range comments {
		if f.Offset(c.Pos()) >= legacyEnd || !constraint.IsPlusBuild(c.Text) {
			continue
		}
		e, err := constraint.Parse(c.Text)
		if err != nil {
			return nil, err
		}
		if legacy == nil {
			legacy = e
		} else {
			legacy = &constraint.AndExpr{X: legacy, Y: e}
		}
	}
	return legacy, nil
}

func requiresE2E(e constraint.Expr) bool {
	if e == nil {
		return false
	}
	mentionsE2E := false
	e.Eval(func(tag string) bool {
		mentionsE2E = mentionsE2E || tag == "e2e"
		return false
	})
	return mentionsE2E && !constraintPossible(e, map[string]bool{"e2e": false}) &&
		constraintPossible(e, map[string]bool{"e2e": true})
}

// Try other tags both ways so classification is independent of the host and
// repeated occurrences of a tag agree, including under negation.
func constraintPossible(e constraint.Expr, tags map[string]bool) bool {
	var unset string
	if e.Eval(func(tag string) bool {
		value, known := tags[tag]
		if !known && unset == "" {
			unset = tag
		}
		return value
	}) {
		return true // all currently unset tags set to false satisfy the expression
	}
	if unset == "" {
		return false
	}
	tags[unset] = true
	ok := constraintPossible(e, tags)
	if !ok {
		tags[unset] = false
		ok = constraintPossible(e, tags)
	}
	delete(tags, unset)
	return ok
}

type rustFile struct {
	name, crate, group string
	moduleDir          string // implicit mod paths; #[path] starts at the file's directory
	test               bool
}

func (r *locReport) countRust(src fs.FS) error {
	var inventory []string
	var app, tests []rustFile
	enqueue := func(f rustFile) {
		if f.test {
			tests = append(tests, f)
		} else {
			app = append(app, f)
		}
	}
	if err := walkSources(src, "crates", func(dir string) bool { return dir == "target" }, func(name string) error {
		if !strings.HasSuffix(name, ".rs") {
			return nil
		}
		inventory = append(inventory, name)
		parts := strings.Split(name, "/")
		if len(parts) < 4 {
			return nil
		}
		f := rustFile{name: name, crate: parts[1], moduleDir: path.Dir(name)}
		switch parts[2] {
		case "src":
			switch {
			case len(parts) == 4 && (parts[3] == "lib.rs" || parts[3] == "main.rs"):
			case parts[3] == "bin" && rustTarget(parts[4:]):
				f.group = "bin"
			default:
				return nil
			}
		case "tests", "benches", "examples":
			if !rustTarget(parts[3:]) {
				return nil
			}
			f.group, f.test = parts[2], true
		default:
			return nil
		}
		enqueue(f)
		return nil
	}); err != nil {
		return err
	}

	seen := map[string]bool{}
	for len(app) > 0 || len(tests) > 0 {
		// Take app edges before test edges: shared source is only counted once,
		// and is app code if it is reachable without a test edge.
		var f rustFile
		if len(app) > 0 {
			f, app = app[0], app[1:]
		} else {
			f, tests = tests[0], tests[1:]
		}
		if seen[f.name] {
			continue
		}
		seen[f.name] = true
		data, err := fs.ReadFile(src, f.name)
		if err != nil {
			return err
		}
		c, err := rustLines(src, f, string(data), enqueue)
		if err != nil {
			return fmt.Errorf("%s: %w", f.name, err)
		}
		r.Rust = r.Rust.add(c)
		r.RustCrates[f.crate] = r.RustCrates[f.crate].add(c)
		group := path.Join(f.crate, f.group)
		r.RustModules[group] = r.RustModules[group].add(c)
	}
	r.RustFiles = len(seen)
	for _, name := range inventory {
		if !seen[name] {
			r.UnreachedRust = append(r.UnreachedRust, name)
		}
	}
	return nil
}

// Cargo's automatic targets in bin/, tests/, benches/ and examples/ are
// single files or directories with their own main.rs, not support modules.
func rustTarget(parts []string) bool {
	return len(parts) == 1 || len(parts) == 2 && parts[1] == "main.rs"
}

type rustToken struct {
	text          string
	line, endLine int
	afterGroup    int // index after the matching delimiter, zero for other tokens
}

// lexRust keeps physical line spans and pairs delimiters, without exposing
// punctuation inside comments or literals to the module/item walker.
func lexRust(src string) ([]rustToken, error) {
	var tokens []rustToken
	var groups []int
	line := 1
	for i := 0; i < len(src); {
		rest := src[i:]
		r, width := utf8.DecodeRuneInString(rest)
		if unicode.IsSpace(r) || i == 0 && r == '\ufeff' {
			if r == '\n' {
				line++
			}
			i += width
			continue
		}
		if strings.HasPrefix(rest, "//") {
			i += endOfRustLine(rest)
			continue
		}
		if strings.HasPrefix(rest, "/*") {
			end, err := rustCommentEnd(rest)
			if err != nil {
				return nil, fmt.Errorf("line %d: %w", line, err)
			}
			line += strings.Count(rest[:end], "\n")
			i += end
			continue
		}
		n, err := rustTokenLen(rest, r, width)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", line, err)
		}
		text := rest[:n]
		endLine := line + strings.Count(text, "\n")
		switch text {
		case "(", "[", "{":
			groups = append(groups, len(tokens))
		case ")", "]", "}":
			if len(groups) == 0 || strings.Index("([{", tokens[groups[len(groups)-1]].text) != strings.Index(")]}", text) {
				return nil, fmt.Errorf("line %d: unpaired %s", line, text)
			}
			tokens[groups[len(groups)-1]].afterGroup = len(tokens) + 1
			groups = groups[:len(groups)-1]
		}
		tokens = append(tokens, rustToken{text: text, line: line, endLine: endLine})
		line, i = endLine, i+n
	}
	if len(groups) != 0 {
		t := tokens[groups[len(groups)-1]]
		return nil, fmt.Errorf("line %d: unclosed %s", t.line, t.text)
	}
	return tokens, nil
}

func endOfRustLine(s string) int {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return i
	}
	return len(s)
}

func rustCommentEnd(s string) (int, error) {
	for i, depth := 2, 1; i < len(s); {
		switch {
		case strings.HasPrefix(s[i:], "/*"):
			depth++
			i += 2
		case strings.HasPrefix(s[i:], "*/"):
			depth--
			i += 2
			if depth == 0 {
				return i, nil
			}
		default:
			i++
		}
	}
	return 0, errors.New("unterminated block comment")
}

func rustRawString(s string) (start int, close string) {
	if strings.HasPrefix(s, "br") || strings.HasPrefix(s, "cr") {
		start++
	}
	if s[start] == 'r' {
		i := start + 1
		for i < len(s) && s[i] == '#' {
			i++
		}
		if i < len(s) && s[i] == '"' {
			return i + 1, `"` + s[start+1:i]
		}
	}
	return 0, ""
}

func rustTokenLen(s string, r rune, width int) (int, error) {
	if start, close := rustRawString(s); start > 0 {
		if end := strings.Index(s[start:], close); end >= 0 {
			return start + end + len(close), nil
		}
		return 0, errors.New("unterminated raw string")
	}
	if r == '"' {
		for i := 1; i < len(s); i++ {
			switch s[i] {
			case '\\':
				i++
			case '"':
				return i + 1, nil
			}
		}
		return 0, errors.New("unterminated string")
	}
	if r == '\'' {
		// A character has exactly one scalar or escape before the closing
		// apostrophe. Otherwise this is a lifetime or label, not a string.
		_, size := utf8.DecodeRuneInString(s[1:])
		i := 1 + size
		if len(s) > 2 && s[1] == '\\' {
			i = 3
			switch s[2] {
			case 'x':
				i = 5
			case 'u':
				if len(s) > 3 && s[3] == '{' {
					if close := strings.IndexByte(s[4:], '}'); close >= 0 {
						i = 5 + close
					}
				}
			}
		}
		if i < len(s) && s[i] == '\'' {
			return i + 1, nil
		}
		return 1, nil
	}
	if r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) {
		if strings.HasPrefix(s, "r#") {
			width++
		}
		for width < len(s) {
			r, size := utf8.DecodeRuneInString(s[width:])
			if r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r) {
				break
			}
			width += size
		}
	} else if strings.HasPrefix(s, "->") {
		width = 2
	}
	return width, nil
}

type rustScope struct {
	file    rustFile
	pathDir string
}

func rustLines(src fs.FS, f rustFile, data string, enqueue func(rustFile)) (lineCounts, error) {
	tokens, err := lexRust(data)
	if err != nil {
		return lineCounts{}, err
	}
	w := rustItems{src: src, tokens: tokens, test: make([]bool, strings.Count(data, "\n")+2), enqueue: enqueue}
	if err := w.walk(0, len(tokens), rustScope{file: f, pathDir: path.Dir(f.name)}); err != nil {
		return lineCounts{}, err
	}
	var c lineCounts
	last := 0
	for _, t := range tokens {
		for line := max(last+1, t.line); line <= t.endLine; line++ {
			if w.test[line] {
				c.Test++
			} else {
				c.App++
			}
		}
		last = t.endLine
	}
	return c, nil
}

type rustItems struct {
	src     fs.FS
	tokens  []rustToken
	test    []bool
	enqueue func(rustFile)
}

func (w *rustItems) text(i int) string {
	if i >= len(w.tokens) {
		return ""
	}
	return w.tokens[i].text
}

func (w *rustItems) markTest(lo, hi int) {
	if lo < hi {
		for i := w.tokens[lo].line; i <= w.tokens[hi-1].endLine; i++ {
			w.test[i] = true // mixed app/test physical lines count once, as test
		}
	}
}

func (w *rustItems) testAttr(bracket int) bool {
	return w.text(bracket+1) == "cfg" && w.text(bracket+2) == "(" && w.text(bracket+3) == "test" &&
		(w.text(bracket+4) == ")" && w.text(bracket+5) == "]" ||
			w.text(bracket+4) == "," && w.text(bracket+5) == ")" && w.text(bracket+6) == "]")
}

func (w *rustItems) walk(lo, hi int, scope rustScope) error {
	i := lo
	for w.text(i) == "#" && w.text(i+1) == "!" && w.text(i+2) == "[" {
		scope.file.test = scope.file.test || w.testAttr(i+2)
		i = w.tokens[i+2].afterGroup
	}
	if scope.file.test {
		w.markTest(lo, hi)
	}
	for i < hi {
		start := i
		test := scope.file.test
		var override string
		for w.text(i) == "#" && w.text(i+1) == "[" {
			next := w.tokens[i+1].afterGroup
			test = test || w.testAttr(i+1)
			if next == i+6 && w.text(i+2) == "path" && w.text(i+3) == "=" {
				raw := w.text(i + 4)
				if begin, close := rustRawString(raw); begin > 0 {
					override = raw[begin : len(raw)-len(close)]
				} else {
					var err error
					override, err = strconv.Unquote(raw)
					if err != nil {
						return fmt.Errorf("line %d: invalid module path %s", w.tokens[i].line, raw)
					}
				}
			}
			i = next
		}
		head := w.afterVisibility(i)
		if w.text(head) == "unsafe" {
			head++
		}
		if w.text(head) == "mod" && (w.text(head+2) == ";" || w.text(head+2) == "{") {
			name := strings.TrimPrefix(w.text(head+1), "r#")
			child := scope.file
			child.test = test
			if child.group == "" {
				child.group = name
			}
			i = head + 3
			if w.text(head+2) == ";" {
				if err := w.external(&child, scope, name, override); err != nil {
					return fmt.Errorf("line %d: %w", w.tokens[head].line, err)
				}
				w.enqueue(child)
			} else {
				i = w.tokens[head+2].afterGroup
				child.moduleDir = path.Join(scope.file.moduleDir, name)
				if override != "" {
					child.moduleDir = path.Join(scope.file.moduleDir, override)
				}
				if err := w.walk(head+3, i-1, rustScope{child, child.moduleDir}); err != nil {
					return err
				}
			}
			if test {
				w.markTest(start, i)
			}
			continue
		}
		if test && !scope.file.test {
			end := w.itemEnd(head, hi)
			w.markTest(start, end)
			inner := scope
			inner.file.test = true
			if err := w.walk(i, end, inner); err != nil {
				return err
			}
			i = end
			continue
		}
		if i == hi {
			break
		}
		if next := w.macroEnd(i); next > i {
			i = next
		} else if end := w.tokens[i].afterGroup; end != 0 {
			if err := w.walk(i+1, end-1, scope); err != nil {
				return err
			}
			i = end
		} else {
			i++
		}
	}
	return nil
}

func (w *rustItems) external(child *rustFile, scope rustScope, name, override string) error {
	child.moduleDir = path.Join(scope.file.moduleDir, name)
	if override != "" {
		child.name = path.Join(scope.pathDir, override)
		child.moduleDir = path.Dir(child.name)
		return nil
	}
	flat, nested := child.moduleDir+".rs", path.Join(child.moduleDir, "mod.rs")
	for _, candidate := range []string{flat, nested} {
		if info, err := fs.Stat(w.src, candidate); errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		} else if info.IsDir() {
			continue
		}
		if child.name == flat {
			return fmt.Errorf("ambiguous module %s (%s and %s)", name, flat, nested)
		}
		child.name = candidate
	}
	if child.name != flat && child.name != nested {
		return fmt.Errorf("module %s not found (%s or %s)", name, flat, nested)
	}
	return nil
}

func (w *rustItems) afterVisibility(i int) int {
	if w.text(i) == "pub" {
		i++
		if w.text(i) == "(" {
			i = w.tokens[i].afterGroup
		}
	}
	return i
}

func (w *rustItems) macroEnd(i int) int {
	if w.text(i+1) != "!" {
		return 0
	}
	arg := i + 2
	if w.text(i) == "macro_rules" {
		arg++
	}
	if arg < len(w.tokens) {
		return w.tokens[arg].afterGroup
	}
	return 0
}

func (w *rustItems) itemEnd(start, hi int) int {
	// use/const/static/type can contain a brace group without a body;
	// they terminate at a semicolon instead. Skip delimited signatures
	// (including const-generic arguments) before looking for a body.
	semi := false
	switch w.text(start) {
	case "use", "static", "type", "let":
		semi = true
	case "const":
		switch w.text(start + 1) {
		case "fn", "unsafe", "async", "extern":
		default:
			semi = true
		}
	}
	angles := 0
	for i := start; i < hi; i++ {
		t := w.tokens[i]
		if t.afterGroup != 0 {
			if !semi && angles == 0 && t.text == "{" {
				return t.afterGroup
			}
			i = t.afterGroup - 1
			continue
		}
		switch t.text {
		case ";":
			return i + 1
		case "<":
			angles++
		case ">":
			angles = max(0, angles-1)
		}
	}
	return hi
}
