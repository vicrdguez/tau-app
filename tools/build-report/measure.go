package main

import (
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type Language string

const (
	Go   Language = "Go"
	Rust Language = "Rust"
)

type Case string

const (
	CleanRelease Case = "clean release"
	CleanDebug   Case = "clean debug"
	UIEdit       Case = "one-line UI edit"
	NoOp         Case = "no-op rebuild"
	Tests        Case = "test build and run"
	Packaging    Case = "packaging"
)

var cases = [...]Case{CleanRelease, CleanDebug, UIEdit, NoOp, Tests, Packaging}
var languages = [...]Language{Rust, Go}

// Sample is one timed invocation, not its setup. The runner supplies the exact
// executable and argv (without the timer), working directory, scrubbed environment
// overrides, and complete, separate stdout/stderr. Wall is from the timer; use a
// negative duration when unavailable (a very short command can round to 0).
// A failed launch/signal must have a nonzero ExitCode. Assign one sample per
// language/case/round, with rounds starting at 1. Keep samples in execution order.
//
// The runner owns isolation, prefetching, cache creation/priming, targets, and
// artifact reads. Setup commands aren't evidence for the timed command. Pin the
// normal native tools (no wrappers, dry runs or cgo), and use canonical absolute
// artifact paths. Sample, including the logs, is retained in samples.json.
type Sample struct {
	Language Language
	Case     Case
	Round    int
	Wall     time.Duration
	Command  []string
	Dir      string
	Env      map[string]string
	ExitCode int
	Stdout   string
	Stderr   string

	Build BuildEvidence // build cases only
	Edit  EditEvidence  // UIEdit only
	// Untimed evidence from the release sample used for size inventory.
	BinarySizes *BinarySizes `json:",omitempty"`
	// Expected bundle derivation (Rust .#app, Go .#bundle-go). Realize all its
	// inputs beforehand: nix build --json --log-format internal-json must time
	// only a local build of this derivation, not compilation or substitution.
	// On this Nix, --rebuild reruns an already realized bundle's builder.
	PackageDrv string
}

// BuildEvidence identifies the same output slot before and after the command.
// Hashes are SHA-256 of the actual bytes; an absent binary has an empty hash.
// Clean samples must start with no binary. For clean cases resolve packages
// independently of the build trace, with the same target, profile and features:
// TargetPackages includes AppPackage and every dependency that produces target
// code (Go: import paths with Go compiler work, not pseudo-packages like unsafe;
// Rust: complete Cargo package_id strings). HostPackages adds Cargo host-only
// dependencies/proc macros, not build scripts of packages already accounted for.
// A package used in both roles can also be required in both sets.
//
// Rust: cargo build --message-format=json --target <CargoTarget>, with the
// default debug profile or --release; the explicit native triple separates host
// tools in CargoTargetDir/<profile> from target outputs under the triple.
// Go: supply go env GOTOOLDIR; EditPackages is the edited import path first,
// followed by the allowed importers up to the executable. Resolve this allowlist
// from the source graph, not from -x output.
type BuildEvidence struct {
	Binary, BeforeHash, AfterHash string
	AppPackage                    string
	TargetPackages, HostPackages  []string
	CargoTargetDir, CargoTarget   string
	GoToolDir                     string
	EditPackages                  []string
}

// EditEvidence is from the literal inserted into the leaf and a scan of the
// produced binary for those literals. PreviousNonce is empty only if the
// baseline had none. Nonces must be unique even across failed attempts.
type EditEvidence struct {
	Nonce, PreviousNonce string
	FoundNonces          []string
}

// GoProfiles records distinct ordered flag lists chosen by the runner. Use
// go build -x <profile flags> -o <absolute binary> <main import path>.
// Go has no named Cargo-style profiles; the two sets of flags are the definition
// of release and debug here. Edit and no-op use either, matching their primer.
type GoProfiles struct {
	Release, Debug []string
}

// verdict checks one sample. assess additionally checks reuse across a run.
func verdict(s Sample, profiles GoProfiles) (proof, reason string) {
	if !slices.Contains(languages[:], s.Language) || !slices.Contains(cases[:], s.Case) || s.Round < 1 {
		return "", "invalid language, case or round"
	}
	if s.ExitCode != 0 {
		return "", fmt.Sprintf("command exit status %d", s.ExitCode)
	}
	if s.Wall < 0 {
		return "", "missing or invalid wall duration"
	}
	switch s.Case {
	case Tests:
		return testProof(s)
	case Packaging:
		return packagingProof(s)
	}
	b := s.Build
	if !path.IsAbs(b.Binary) || b.AfterHash == "" || b.AppPackage == "" {
		return "", "missing output path, binary hash or app package"
	}
	switch s.Case {
	case CleanRelease, CleanDebug:
		if b.BeforeHash != "" {
			return "", "binary already present in clean output slot"
		}
		if !slices.Contains(b.TargetPackages, b.AppPackage) {
			return "", "resolved target packages omit the app package"
		}
	case NoOp:
		if b.BeforeHash != b.AfterHash {
			return "", "no-op binary hash changed or baseline is missing"
		}
	case UIEdit:
		e := s.Edit
		if e.Nonce == "" || e.Nonce == e.PreviousNonce || !slices.Contains(e.FoundNonces, e.Nonce) ||
			(e.PreviousNonce != "" && slices.Contains(e.FoundNonces, e.PreviousNonce)) {
			return "", "binary is missing the new nonce or retains/reuses the previous nonce"
		}
		if b.BeforeHash == "" || b.BeforeHash == b.AfterHash {
			return "", "edited binary hash did not change or baseline is missing"
		}
	}
	if s.Language == Go {
		return goBuildProof(s, profiles)
	}
	return cargoBuildProof(s)
}

func commandIs(s Sample, tool, subcommand string) bool {
	return len(s.Command) >= 2 && path.Base(s.Command[0]) == tool && s.Command[1] == subcommand
}

func goBuildProof(s Sample, profiles GoProfiles) (string, string) {
	b := s.Build
	if !commandIs(s, "go", "build") || !path.IsAbs(b.GoToolDir) {
		return "", "expected go build with a Go tool directory"
	}
	matches := func(flags []string) bool {
		want := append([]string{"-x"}, flags...)
		want = append(want, "-o", b.Binary, b.AppPackage)
		return slices.Equal(s.Command[2:], want)
	}
	release, debug := matches(profiles.Release), matches(profiles.Debug)
	if release == debug || (s.Case == CleanRelease && !release) || (s.Case == CleanDebug && !debug) {
		return "", "go build does not match the expected release/debug profile flags"
	}

	compiler, linker := path.Join(b.GoToolDir, "compile"), path.Join(b.GoToolDir, "link")
	compiled, linkOutputs := map[string]bool{}, map[string]bool{}
	work, installedLink := false, false
	for line := range strings.SplitSeq(s.Stderr, "\n") {
		line = strings.TrimRight(line, "\r")
		if dir, ok := strings.CutPrefix(line, "WORK="); ok {
			work = path.IsAbs(dir)
		} else if args, ok := goToolArgs(line, compiler); ok {
			pkg, ok := traceFlag(args, "-p")
			if !ok || pkg == "" {
				return "", "compile action has no package"
			}
			if pkg == "main" { // one main package per invocation; gc's -p for it is main
				pkg = b.AppPackage
			}
			compiled[pkg] = true
		} else if args, ok := goToolArgs(line, linker); ok {
			out, ok := traceFlag(args, "-o")
			if !ok || out == "" {
				return "", "link action has no output"
			}
			linkOutputs[out] = true
		} else if op, rest, ok := strings.Cut(line, " "); ok && (op == "mv" || op == "cp") {
			// Go prints the install command with %s (not shell-quoted).
			if src, dst, ok := strings.Cut(rest, " "); ok && linkOutputs[src] && (dst == b.Binary || dst == strconv.Quote(b.Binary)) {
				installedLink = true
			}
		}
	}
	if !work {
		return "", "missing go build -x trace"
	}
	if s.Case == NoOp {
		if len(compiled)+len(linkOutputs) != 0 {
			return "", "no-op ran compile or link actions"
		}
		return "No compile or link; binary hash unchanged", ""
	}
	if !installedLink {
		return "", "no link output installed as the app binary"
	}
	if s.Case == UIEdit {
		if len(b.EditPackages) == 0 || !compiled[b.EditPackages[0]] {
			return "", fmt.Sprintf("missing compile action for edited package (allowed: %v)", b.EditPackages)
		}
		for _, pkg := range sortedKeys(compiled) {
			if !slices.Contains(b.EditPackages, pkg) {
				return "", "edit unexpectedly compiled " + pkg
			}
		}
		return fmt.Sprintf("%d UI/importer packages compiled; app linked with new nonce", len(compiled)), ""
	}
	for _, pkg := range b.TargetPackages {
		if !compiled[pkg] {
			return "", "missing compile action for " + pkg
		}
	}
	return fmt.Sprintf("%d packages compiled; app linked", len(compiled)), ""
}

// cmd/go quotes tool argv with strconv.Quote where needed; the linker can
// additionally print a GOROOT='...' prefix. Match the executable, not a tool
// name somewhere in an argument, a comment, or an importcfg line.
func goToolArgs(line, tool string) (string, bool) {
	if rest, ok := strings.CutPrefix(line, "GOROOT='"); ok {
		_, line, _ = strings.Cut(rest, "' ")
	}
	if rest, ok := strings.CutPrefix(line, tool+" "); ok {
		return rest, true
	}
	return strings.CutPrefix(line, strconv.Quote(tool)+" ")
}

var traceWord = regexp.MustCompile(`"(?:\\.|[^"\\])*"|[^\t ]+`)

func traceFlag(args, flag string) (string, bool) {
	words := traceWord.FindAllString(args, -1)
	if i := slices.Index(words, flag); i >= 0 && i+1 < len(words) {
		v := words[i+1]
		if strings.HasPrefix(v, `"`) {
			decoded, err := strconv.Unquote(v)
			return decoded, err == nil
		}
		return v, true
	}
	return "", false
}

func cargoBuildProof(s Sample) (string, string) {
	b := s.Build
	targetArg := slices.Index(s.Command, "--target")
	if !commandIs(s, "cargo", "build") || !path.IsAbs(b.CargoTargetDir) || b.CargoTarget == "" ||
		!slices.Contains(s.Command, "--message-format=json") ||
		targetArg < 2 || targetArg+1 == len(s.Command) || s.Command[targetArg+1] != b.CargoTarget {
		return "", "expected cargo build with JSON artifacts and an explicit native target"
	}
	profile := "debug"
	if slices.Contains(s.Command, "--release") {
		profile = "release"
	}
	if (s.Case == CleanRelease && profile != "release") || (s.Case == CleanDebug && profile != "debug") {
		return "", "cargo build does not match the expected release/debug profile"
	}
	targetDir := path.Join(b.CargoTargetDir, b.CargoTarget, profile) + "/"
	hostDir := path.Join(b.CargoTargetDir, profile) + "/"
	target, host := map[string]bool{}, map[string]bool{}
	app, finished := false, false
	for line := range strings.SplitSeq(s.Stdout, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "{") {
			continue
		}
		var event struct {
			Reason, Executable string
			PackageID          string `json:"package_id"`
			Filenames          []string
			Fresh, Success     *bool
			Target             struct{ Kind []string }
			Profile            struct{ Test *bool }
		}
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			return "", "invalid Cargo JSON: " + err.Error()
		}
		// Cargo emits build-script-executed even for cached script output.
		// Only compiler-artifact says whether the script itself was rebuilt.
		switch event.Reason {
		case "build-finished":
			finished = event.Success != nil && *event.Success
		case "compiler-artifact":
			if event.Fresh == nil {
				return "", "Cargo artifact missing freshness for " + event.PackageID
			}
			if event.Profile.Test == nil || *event.Profile.Test {
				return "", "Cargo artifact has missing profile or is a test harness"
			}
			if event.PackageID == "" || len(event.Filenames) == 0 || len(event.Target.Kind) == 0 {
				return "", "Cargo artifact is missing its package, target kind or filenames"
			}
			isTarget := strings.HasPrefix(event.Filenames[0], targetDir)
			if !isTarget && !strings.HasPrefix(event.Filenames[0], hostDir) {
				return "", "unexpected Cargo target directory or profile for " + event.PackageID
			}
			isScript := slices.Contains(event.Target.Kind, "custom-build")
			isTarget = isTarget && !isScript && !slices.Contains(event.Target.Kind, "proc-macro")
			if isTarget && event.PackageID == b.AppPackage && event.Executable == b.Binary && slices.Contains(event.Target.Kind, "bin") {
				app = app || (*event.Fresh == (s.Case == NoOp))
			}
			if *event.Fresh {
				if s.Case == CleanRelease || s.Case == CleanDebug {
					return "", "fresh (cached) Cargo artifact in clean build: " + event.PackageID
				}
				continue
			}
			if s.Case == NoOp || (s.Case == UIEdit && event.PackageID != b.AppPackage) {
				return "", "unexpected Cargo rebuild of " + event.PackageID
			}
			if isTarget {
				target[event.PackageID] = true
			} else if !isScript {
				host[event.PackageID] = true
			}
		}
	}
	if !finished {
		return "", "missing successful Cargo build-finished record"
	}
	if !app {
		return "", "missing app executable artifact with required freshness"
	}
	switch s.Case {
	case NoOp:
		return "No compiler artifact rebuilt; binary hash unchanged", ""
	case UIEdit:
		return "Only the app package rebuilt; executable has new nonce", ""
	}
	for _, pkg := range b.TargetPackages {
		if !target[pkg] {
			return "", "missing Cargo target build of " + pkg
		}
	}
	for _, pkg := range b.HostPackages {
		if !host[pkg] {
			return "", "missing Cargo host build of " + pkg
		}
	}
	return fmt.Sprintf("%d target and %d host packages compiled; app executable built", len(target), len(host)), ""
}

var libtestSummary = regexp.MustCompile(`^test result: (ok|FAILED)\. ([0-9]+) passed; ([0-9]+) failed;`)

func testProof(s Sample) (string, string) {
	passed := 0
	if s.Language == Rust {
		if !commandIs(s, "cargo", "test") {
			return "", "expected cargo test"
		}
		for line := range strings.SplitSeq(s.Stdout, "\n") {
			if !strings.HasPrefix(line, "test result:") {
				continue
			}
			m := libtestSummary.FindStringSubmatch(line)
			if m == nil {
				return "", "unrecognized Rust test result"
			}
			if m[1] != "ok" || m[3] != "0" {
				return "", "Rust tests failed"
			}
			n, err := strconv.Atoi(m[2])
			if err != nil {
				return "", "invalid Rust test count"
			}
			passed += n
		}
	} else {
		if !commandIs(s, "go", "test") || !slices.Contains(s.Command, "-json") || !slices.Contains(s.Command, "-count=1") {
			return "", "expected go test -json -count=1"
		}
		// A cached test replays run/pass events too. The package result's
		// output event is where cmd/go reports (cached).
		pending := map[string]int{}
		for line := range strings.SplitSeq(s.Stdout, "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			var event struct{ Action, Package, Test, Output string }
			if err := json.Unmarshal([]byte(line), &event); err != nil || event.Action == "" {
				return "", "invalid go test JSON event"
			}
			switch event.Action {
			case "fail", "build-fail":
				return "", "Go tests failed: " + event.Package
			case "start":
				pending[event.Package] = 0
			case "pass":
				if event.Test == "" {
					passed += pending[event.Package]
					delete(pending, event.Package)
				} else if n, started := pending[event.Package]; started {
					pending[event.Package] = n + 1
				}
			case "skip":
				if event.Test == "" {
					delete(pending, event.Package)
				}
			case "output":
				if event.Test == "" && slices.Equal(strings.Fields(event.Output), []string{"ok", event.Package, "(cached)"}) {
					return "", "cached Go test results: " + event.Package
				}
			}
		}
		if len(pending) != 0 {
			return "", "incomplete Go package test results"
		}
	}
	if passed == 0 {
		return "", "no tests passed"
	}
	return fmt.Sprintf("%d tests passed, 0 failed", passed), ""
}

func packagingProof(s Sample) (string, string) {
	if !commandIs(s, "nix", "build") || !strings.HasSuffix(s.PackageDrv, ".drv") {
		return "", "expected nix build and the bundle derivation path"
	}
	var outputs []struct {
		DrvPath string
		Outputs map[string]string
	}
	if err := json.Unmarshal([]byte(s.Stdout), &outputs); err != nil || len(outputs) != 1 ||
		outputs[0].DrvPath != s.PackageDrv || outputs[0].Outputs["out"] == "" {
		return "", "missing Nix JSON output for the bundle derivation"
	}
	const (
		actCopyPath = 100 // Nix internal-json activity types
		actBuild    = 105 // result type 105 is progress, not a build
	)
	started := map[uint64]bool{}
	built := false
	for line := range strings.SplitSeq(s.Stderr, "\n") {
		raw, ok := strings.CutPrefix(line, "@nix ")
		if !ok {
			continue
		}
		var event struct {
			Action string
			ID     uint64
			Type   int
			Fields []json.RawMessage
		}
		if err := json.Unmarshal([]byte(raw), &event); err != nil {
			return "", "invalid Nix internal-json event"
		}
		if event.Action == "start" && event.Type == actCopyPath {
			return "", "packaging included a store path transfer"
		}
		if event.Action == "start" && event.Type == actBuild {
			var drv, machine string
			if len(event.Fields) < 2 || json.Unmarshal(event.Fields[0], &drv) != nil || json.Unmarshal(event.Fields[1], &machine) != nil {
				return "", "missing Nix build activity fields"
			}
			if drv != s.PackageDrv {
				return "", "packaging also built another derivation: " + drv
			}
			if machine != "" {
				return "", "packaging ran on a remote builder: " + machine
			}
			started[event.ID] = true
		} else if event.Action == "stop" && started[event.ID] {
			built = true
		}
	}
	if !built {
		return "", "no completed local packaging build (output may be reused or substituted)"
	}
	return "Bundle derivation built locally; no other derivation built", ""
}
