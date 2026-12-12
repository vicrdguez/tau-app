package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	goApp    = "tau/go/cmd/tau-go"
	goUI     = "tau/go/internal/app"
	rustApp  = "tau-app"
	baseline = "Rust baseline a2014cc: 37,440 app and 22,794 test lines across 216 reached .rs files. " +
		"The design's prototype gave 37,431 / 22,788; it missed 9 app and 6 test lines inside multiline Rust strings (finding 4)."
)

func envWith(base, overrides map[string]string) map[string]string {
	env := maps.Clone(base)
	maps.Copy(env, overrides)
	return env
}

// Start from nothing, not os.Environ. The private home also keeps credentials,
// compiler configs and caches from being discovered by default.
func buildEnvironment(root string, jobs int) map[string]string {
	var search []string
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if filepath.IsAbs(dir) {
			search = append(search, dir)
		}
	}
	return map[string]string{
		"PATH": strings.Join(search, string(os.PathListSeparator)),
		"HOME": filepath.Join(root, "home"), "TMPDIR": filepath.Join(root, "tmp"),
		"LC_ALL": "C", "TZ": "UTC", "GIT_CONFIG_NOSYSTEM": "1", "GIT_TERMINAL_PROMPT": "0",
		"CARGO_HOME": filepath.Join(root, "cargo"), "CARGO_NET_OFFLINE": "true",
		"CARGO_BUILD_JOBS": strconv.Itoa(jobs), "CARGO_TERM_COLOR": "never",
		"GOENV": "off", "GOWORK": "off", "GOTOOLCHAIN": "local", "CGO_ENABLED": "0",
		"GOPROXY": "off", "GOSUMDB": "off", "GOMODCACHE": filepath.Join(root, "gomod"),
		"GOFLAGS": fmt.Sprintf("-mod=readonly -modcacherw -buildvcs=false -p=%d", jobs),
	}
}

func wallDuration(log string) time.Duration {
	wall := time.Duration(-1)
	for line := range strings.SplitSeq(log, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || f[0] != "real" {
			continue
		}
		if wall >= 0 || len(f) != 2 || strings.HasPrefix(f[1], "-") {
			return -1
		}
		d, err := time.ParseDuration(f[1] + "s")
		if err != nil {
			return -1
		}
		wall = d
	}
	return wall
}

type cargoGraph struct {
	app          string
	target, host []string
	dependencies int
}

// Cargo tree selects normal/build edges with the app's real feature resolution.
// Its ASCII tree distinguishes build edges and proc macros, but prints shortened
// identities. Join that display name back to cargo metadata for artifact IDs.
func resolveCargo(metadata, tree string) (cargoGraph, error) {
	var meta struct {
		Packages []struct {
			ID, Name, Version, Source string
			Manifest                  string `json:"manifest_path"`
		}
	}
	if err := json.Unmarshal([]byte(metadata), &meta); err != nil {
		return cargoGraph{}, err
	}
	ids := map[string][]string{}
	for _, p := range meta.Packages {
		name := p.Name + " v" + p.Version
		switch {
		case p.Source == "":
			name += " (" + filepath.Dir(p.Manifest) + ")"
		case strings.HasPrefix(p.Source, "git+"):
			repo, rev, ok := strings.Cut(strings.TrimPrefix(p.Source, "git+"), "#")
			if !ok || len(rev) < 8 {
				return cargoGraph{}, fmt.Errorf("missing Cargo git commit for %s", name)
			}
			name += " (" + repo + "#" + rev[:8] + ")"
		case p.Source != "registry+https://github.com/rust-lang/crates.io-index":
			name += " (" + p.Source + ")"
		}
		ids[name] = append(ids[name], p.ID)
	}
	var result cargoGraph
	var parents []bool // true for packages built for the host, including their subtrees
	target, host, deps := map[string]bool{}, map[string]bool{}, map[string]bool{}
	buildDepth := -1
	for line := range strings.SplitSeq(strings.TrimSuffix(tree, "\n"), "\n") {
		depth := 0
		for strings.HasPrefix(line, "|   ") || strings.HasPrefix(line, "    ") {
			line = line[4:]
			depth++
		}
		if line == "[build-dependencies]" {
			buildDepth = depth + 1
			continue
		}
		if strings.HasPrefix(line, "|-- ") || strings.HasPrefix(line, "`-- ") {
			line = line[4:]
			depth++
		}
		if depth > len(parents) || (depth == 0 && result.app != "") {
			return cargoGraph{}, fmt.Errorf("unexpected Cargo tree row at depth %d: %s", depth, line)
		}
		if depth < buildDepth {
			buildDepth = -1
		}
		// Cargo puts the proc-macro marker before an optional source suffix.
		name, source, procMacro := strings.Cut(line, " (proc-macro)")
		match := ids[name+source]
		if len(match) != 1 {
			return cargoGraph{}, fmt.Errorf("Cargo identity not unique in metadata: %s", line)
		}
		id := match[0]
		if depth == 0 {
			result.app = id
		} else {
			deps[id] = true
		}
		isHost := procMacro || depth == buildDepth || (depth > 0 && parents[depth-1])
		parents = append(parents[:depth], isHost)
		if isHost {
			host[id] = true
		} else {
			target[id] = true
		}
	}
	result.target, result.host, result.dependencies = sortedKeys(target), sortedKeys(host), len(deps)
	return result, nil
}

type goGraph struct {
	target, edit    []string
	modules, stdlib int
}

func resolveGo(output, main, leaf string) (goGraph, error) {
	var graph goGraph
	modules, stdlib, compiled := map[string]bool{}, map[string]bool{}, map[string]bool{}
	importers := map[string][]string{}
	decoder := json.NewDecoder(strings.NewReader(output))
	for {
		var p struct {
			Name, ImportPath string
			Standard         bool
			GoFiles, Imports []string
			Module           *struct {
				Path, Version string
				Main          bool
			}
		}
		if err := decoder.Decode(&p); err == io.EOF {
			break
		} else if err != nil {
			return goGraph{}, err
		}
		if p.Standard {
			stdlib[p.ImportPath] = true
		} else if m := p.Module; m != nil && !m.Main {
			modules[m.Path+"@"+m.Version] = true
		}
		if len(p.GoFiles) > 0 && p.ImportPath != "unsafe" && p.ImportPath != "builtin" {
			compiled[p.ImportPath] = true
		}
		if p.ImportPath == main && p.Name != "main" {
			return goGraph{}, fmt.Errorf("%s is not a main package", main)
		}
		for _, imported := range p.Imports {
			importers[imported] = append(importers[imported], p.ImportPath)
		}
	}
	if !compiled[main] {
		return goGraph{}, fmt.Errorf("go list did not resolve main package %s", main)
	}
	if compiled[leaf] {
		seen := map[string]bool{leaf: true}
		queue := []string{leaf}
		for len(queue) != 0 {
			for _, importer := range importers[queue[0]] {
				if !seen[importer] {
					queue = append(queue, importer)
					seen[importer] = true
				}
			}
			queue = queue[1:]
		}
		if seen[main] {
			delete(seen, leaf)
			graph.edit = append([]string{leaf}, sortedKeys(seen)...)
		}
	}
	graph.target, graph.modules, graph.stdlib = sortedKeys(compiled), len(modules), len(stdlib)
	return graph, nil
}

// Read sizes through links but count each resolved file only once. The roots
// are the shared runtime asset directories, plus a bundle's own icon resources.
func assetBytes(roots []string, extensions ...string) (int64, error) {
	seen := map[string]bool{}
	var total int64
	var visit func(string) error
	visit = func(name string) error {
		resolved, err := filepath.EvalSymlinks(name)
		if err != nil {
			return err
		}
		if seen[resolved] {
			return nil
		}
		info, err := os.Stat(resolved)
		if err != nil {
			return err
		}
		if info.IsDir() {
			seen[resolved] = true
			entries, err := os.ReadDir(resolved)
			if err != nil {
				return err
			}
			for _, entry := range entries {
				if err := visit(filepath.Join(resolved, entry.Name())); err != nil {
					return err
				}
			}
		} else if info.Mode().IsRegular() && slices.Contains(extensions, strings.ToLower(filepath.Ext(name))) {
			seen[resolved] = true
			total += info.Size()
		}
		return nil
	}
	for _, root := range roots {
		if err := visit(root); err != nil {
			return 0, err
		}
	}
	return total, nil
}

var noncePattern = regexp.MustCompile(`TAU_BUILD_REPORT_[0-9a-f]{32}`)

func binaryFacts(path string, scan bool) (string, []string, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return "", nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	var found []string
	if scan {
		for _, n := range noncePattern.FindAll(data, -1) {
			found = append(found, string(n))
		}
		slices.Sort(found)
		found = slices.Compact(found)
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), found, nil
}

func changedHomeLiteral(src []byte, lang Language) ([]byte, string, error) {
	literals := []string{"No projects yet", "Nothing needs you"}
	if lang == Go {
		literals = []string{"No projects yet · ␣pb binds one"}
	}
	for _, literal := range literals {
		quoted := []byte(strconv.Quote(literal))
		if bytes.Count(src, quoted) != 1 {
			continue
		}
		var random [16]byte
		rand.Read(random[:])
		nonce := fmt.Sprintf("TAU_BUILD_REPORT_%x", random)
		return bytes.Replace(src, quoted, []byte(strconv.Quote(literal+" "+nonce)), 1), nonce, nil
	}
	return nil, "", fmt.Errorf("expected one occurrence of a displayed Home literal (%q)", literals)
}

func lineRows(loc locReport) []LineCount {
	rows := []LineCount{{Rust, "total", loc.Rust.App, loc.Rust.Test}}
	for _, group := range []struct {
		Language
		prefix string
		counts map[string]lineCounts
	}{{Rust, "crate: ", loc.RustCrates}, {Rust, "module: ", loc.RustModules}, {Go, "package: ", loc.GoPackages}} {
		if group.Language == Go {
			rows = append(rows, LineCount{Go, "total", loc.Go.App, loc.Go.Test})
		}
		for _, k := range sortedKeys(group.counts) {
			n := group.counts[k]
			rows = append(rows, LineCount{group.Language, group.prefix + k, n.App, n.Test})
		}
	}
	return rows
}

func finalOutputAllowed(r Report) error {
	if !r.Final {
		return fmt.Errorf("refusing --final: report is PARTIAL (%s)", strings.Join(r.PartialReasons, "; "))
	}
	for _, lang := range languages {
		s := r.Info.Sizes[lang]
		b := s.Binaries
		if !b.Unstripped.valid() || !b.OriginalStripped.valid() || min(s.Bundle, s.Closure, s.Fonts, s.Icons) <= 0 ||
			!slices.ContainsFunc(r.Info.Lines, func(row LineCount) bool { return row.Language == lang && row.Unit == "total" && row.Code > 0 }) {
			return fmt.Errorf("refusing --final: incomplete %s size or line inventory", lang)
		}
		common := b.CommonStripped
		if !common.valid() || common.Output == b.Unstripped.Output || common.Output == b.OriginalStripped.Output ||
			!slices.Equal(common.Command, commonStripCommand(b.Unstripped.Output, common.Output)) {
			return fmt.Errorf("refusing --final: missing or invalid %s common strip evidence", lang)
		}
	}
	if d := r.Info.Dependencies; d == nil || min(d.CargoPackages, d.GoModules, d.GoStdlibPackages) <= 0 {
		return fmt.Errorf("refusing --final: incomplete dependency inventory")
	}
	return nil
}

var outputSlug = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

func saveReport(root string, final bool, r Report) (string, error) {
	var parent string
	if final {
		if err := finalOutputAllowed(r); err != nil {
			return "", err
		}
		parent = filepath.Join(root, "reports", "build")
	} else {
		parent = filepath.Join(root, "target", "build-report")
	}
	if err := os.MkdirAll(parent, 0755); err != nil {
		return "", err
	}
	stage, err := os.MkdirTemp(parent, ".build-report-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)
	if err := writeSamples(filepath.Join(stage, "samples.json"), r.Samples); err != nil {
		return "", err
	}
	inventory, err := json.Marshal(r.Info)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(stage, "inventory.json"), append(inventory, '\n'), 0644); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(stage, "report.md"), []byte(render(r)), 0644); err != nil {
		return "", err
	}
	name := r.Info.Revision + "-" + outputSlug.ReplaceAllString(r.Info.Host, "_")
	if !final {
		name += "-" + strings.TrimPrefix(filepath.Base(stage), ".build-report-")
	}
	dir := filepath.Join(parent, name)
	return dir, os.Rename(stage, dir)
}

func writeSamples(path string, samples []SampleResult) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, fs.FileMode(0644))
	if err != nil {
		return err
	}
	// Stream the entries; compiler traces need not be copied into one giant JSON buffer.
	_, err = file.WriteString("[\n")
	for i, sample := range samples {
		if err == nil && i > 0 {
			_, err = file.WriteString(",\n")
		}
		if err == nil {
			err = json.NewEncoder(file).Encode(sample)
		}
	}
	if err == nil {
		_, err = file.WriteString("]\n")
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	return closeErr
}
