package main

import (
	"fmt"
	"html"
	"maps"
	"slices"
	"strings"
	"time"
)

const minimumSamples = 5

// ReportInput carries the run, not a precomputed verdict. FinalChecksPassed is
// the runner's attestation of a clean tree and successful TAU_FINAL=1 go test
// ./... at Info.Revision. Do not publish --final unless assess returns Final
// and the runner collected the size, dependency and line inventories.
// An interim run is always PARTIAL, even with a complete set of timings.
type ReportInput struct {
	FinalRequested, FinalChecksPassed bool
	GoProfiles                        GoProfiles
	Info                              ReportInfo
	Samples                           []Sample
}

// ReportInfo describes the shared machine, toolchains, cache policy and
// inventories. Environment is the shared scrubbed baseline; Sample.Env holds
// per-command overrides (including unsets). Omit secrets from both. The runner
// supplies sorted line-count rows and the measured footprints; a missing size
// is zero, and an absent Dependencies is nil (as opposed to a measured zero).
type ReportInfo struct {
	Revision, Host, Arch string
	Jobs                 int
	Toolchains           map[string]string
	Environment          map[string]string
	CachePolicy          string
	Sizes                map[Language]AppSizes
	Dependencies         *DependencyCounts
	Lines                []LineCount
	UnreachedRustFiles   []string
}

// AppSizes is measured in bytes, including Bundle (du -sk KiB converted to
// bytes). Fonts and Icons count each resolved asset path once, not symlinks.
type AppSizes struct {
	Binaries                      BinarySizes
	Bundle, Closure, Fonts, Icons int64
}

// BinarySizes records the original measurements and the separate same-tool comparison.
type BinarySizes struct {
	Unstripped, OriginalStripped, CommonStripped BinarySize
}

// BinarySize keeps the producing command even when it failed. Output is the
// artifact measured, or the intended output path on failure.
type BinarySize struct {
	Method, Output string
	Command        []string
	Bytes          int64
	Error          string `json:",omitempty"`
}

func (s BinarySize) valid() bool {
	return s.Bytes > 0 && s.Output != "" && s.Error == ""
}

// DependencyCounts uses resolved Cargo package identities and Go module
// identities; the Go standard library is counted separately in packages.
type DependencyCounts struct{ CargoPackages, GoModules, GoStdlibPackages int }

// LineCount is one row from the shared counter (Go package or Rust crate/module).
type LineCount struct {
	Language    Language
	Unit        string
	Code, Tests int
}

type Timing struct {
	Good, Bad        int
	Median, Min, Max time.Duration
}

type CaseTiming struct {
	Case     Case
	Rust, Go Timing
}

// Marshal Report.Samples as the array in samples.json, in its original order.
// Invalid is empty for a good sample; otherwise it explains the exclusion.
type SampleResult struct {
	Sample
	Proof, Invalid string
}

type Report struct {
	Info           ReportInfo
	Final          bool
	PartialReasons []string
	Timings        []CaseTiming
	Samples        []SampleResult
}

func assess(in ReportInput) Report {
	type group struct {
		Language
		Case
	}
	type slot struct {
		group
		round int
	}
	r := Report{Info: in.Info, Samples: make([]SampleResult, 0, len(in.Samples))}
	if !in.FinalRequested {
		r.PartialReasons = append(r.PartialReasons, "interim run; final parity not claimed")
	} else if !in.FinalChecksPassed {
		r.PartialReasons = append(r.PartialReasons, "final checks did not pass")
	}
	good := make(map[group][]time.Duration)
	bad := make(map[group]int)
	seenRounds, seenNonces := map[slot]bool{}, map[string]bool{}
	for _, s := range in.Samples {
		g := group{s.Language, s.Case}
		key := slot{g, s.Round}
		proof, invalid := verdict(s, in.GoProfiles)
		if seenRounds[key] && invalid == "" {
			proof, invalid = "", "duplicate round for this language and case"
		}
		seenRounds[key] = true
		if s.Case == UIEdit && s.Edit.Nonce != "" {
			if seenNonces[s.Edit.Nonce] && invalid == "" {
				proof, invalid = "", "reused nonce from an earlier sample"
			}
			seenNonces[s.Edit.Nonce] = true
		}
		r.Samples = append(r.Samples, SampleResult{s, proof, invalid})
		if invalid == "" {
			good[g] = append(good[g], s.Wall)
		} else {
			bad[g]++
		}
	}
	for _, c := range cases {
		row := CaseTiming{Case: c}
		for _, lang := range languages {
			g := group{lang, c}
			stat := timing(good[g], bad[g])
			if stat.Good < minimumSamples {
				r.PartialReasons = append(r.PartialReasons, fmt.Sprintf("%s %s: %d of %d required good samples", lang, c, stat.Good, minimumSamples))
			}
			if lang == Rust {
				row.Rust = stat
			} else {
				row.Go = stat
			}
		}
		r.Timings = append(r.Timings, row)
	}
	r.Final = len(r.PartialReasons) == 0
	return r
}

// The caller owns the scratch durations slice. Sorting it cannot reorder the
// original samples. Using the difference keeps the midpoint from overflowing.
func timing(durations []time.Duration, bad int) Timing {
	n := len(durations)
	t := Timing{Good: n, Bad: bad}
	if n == 0 {
		return t
	}
	slices.Sort(durations)
	t.Min, t.Max = durations[0], durations[n-1]
	lo, hi := durations[(n-1)/2], durations[n/2]
	t.Median = lo + (hi-lo)/2
	return t
}

func render(r Report) string {
	var b strings.Builder
	label := "PARTIAL"
	if r.Final {
		label = "FINAL"
	}
	fmt.Fprintf(&b, "# Build report — %s\n\n", label)
	for _, reason := range r.PartialReasons {
		fmt.Fprintf(&b, "- %s\n", reason)
	}
	if len(r.PartialReasons) != 0 {
		b.WriteByte('\n')
	}
	info := r.Info
	fmt.Fprintf(&b, "- Revision: %s\n- Host: %s (%s)\n- Jobs: %d\n- Cache policy: %s\n",
		code(info.Revision), code(info.Host), code(info.Arch), info.Jobs, code(info.CachePolicy))
	fmt.Fprintf(&b, "- Toolchains: %s\n- Environment: %s\n", keyValues(info.Toolchains), keyValues(info.Environment))
	b.WriteString("\nGo-only features: diagrams rendered with sketch, server-provided conversation names, and changes (grouped conversations).\n")

	b.WriteString("\n## Wall time\n\nMedian and observed range (min–max) of good samples only. " +
		"Packaging is timed separately. Overlapping ranges do not show a win.\n\n" +
		"| Case | Rust: median (range), samples | Go: median (range), samples | Comparison |\n" +
		"| --- | --- | --- | --- |\n")
	for _, row := range r.Timings {
		comparison := "not compared (partial)"
		if r.Final {
			switch {
			case row.Go.Max < row.Rust.Min:
				comparison = "Go faster in these samples"
			case row.Rust.Max < row.Go.Min:
				comparison = "Rust faster in these samples"
			default:
				comparison = "ranges overlap"
			}
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s |\n", row.Case, formatTiming(row.Rust), formatTiming(row.Go), comparison)
	}

	b.WriteString("\n## Sizes (bytes)\n\n" +
		"The unstripped binaries are the Rust release output and a separate Go release build with only `" + goLinkStripFlags + "` omitted. " +
		"The two original strip methods are not equivalent. Rust removes debug info only; the Go linker removes symbols and DWARF. " +
		"For the fair row, `" + stripTool + " -o <output> <input>` applies the macOS executable default (full strip, retaining symbols needed for dynamic linking) " +
		"to each unstripped release binary from this run, without modifying the originals. " +
		"[Raw inventory](inventory.json) records the size methods and commands.\n\n" +
		"Bundles: Rust `.#app` and Go `.#bundle-go` (`du -sk` converted to bytes). Closures: `nix path-info -S`. " +
		"Fonts and icons are listed separately, not added to the bundle or closure totals. " +
		"A reused or substituted bundle can still supply a size.\n\n" +
		"| Measurement | Rust | Go |\n| --- | ---: | ---: |\n")
	rust, goApp := info.Sizes[Rust], info.Sizes[Go]
	for _, size := range []struct {
		name          string
		rust, goBytes int64
	}{
		{"Unstripped release binary", rust.Binaries.Unstripped.Bytes, goApp.Binaries.Unstripped.Bytes},
		{"Rust original: debug info removed (`" + stripTool + " -S`)", rust.Binaries.OriginalStripped.Bytes, 0},
		{"Go original: linker-stripped (`" + goLinkStripFlags + "`)", 0, goApp.Binaries.OriginalStripped.Bytes},
		{"Fair comparison: common macOS strip", rust.Binaries.CommonStripped.Bytes, goApp.Binaries.CommonStripped.Bytes},
		{".app bundle", rust.Bundle, goApp.Bundle}, {"Nix closure", rust.Closure, goApp.Closure},
		{"Fonts", rust.Fonts, goApp.Fonts}, {"Icons", rust.Icons, goApp.Icons},
	} {
		fmt.Fprintf(&b, "| %s | %s | %s |\n", size.name, sizeBytes(size.rust), sizeBytes(size.goBytes))
	}
	b.WriteString("\n## Dependencies\n\n")
	if d := info.Dependencies; d != nil {
		fmt.Fprintf(&b, "- Rust: %d Cargo packages (name, version, source; normal and build dependencies).\n"+
			"- Go: %d external Go modules (path, version; release tags), plus %d Go stdlib packages.\n",
			d.CargoPackages, d.GoModules, d.GoStdlibPackages)
	} else {
		b.WriteString("Not measured.\n")
	}
	b.WriteString("\n## Lines of code\n\n")
	if len(info.Lines) == 0 {
		b.WriteString("Not measured.\n")
	} else {
		b.WriteString("| Language | Package / crate or module | App | Test |\n| --- | --- | ---: | ---: |\n")
		for _, row := range info.Lines {
			fmt.Fprintf(&b, "| %s | %s | %d | %d |\n", code(string(row.Language)), code(row.Unit), row.Code, row.Tests)
		}
	}
	if len(info.UnreachedRustFiles) != 0 {
		files := make([]string, len(info.UnreachedRustFiles))
		for i, file := range info.UnreachedRustFiles {
			files[i] = code(file)
		}
		fmt.Fprintf(&b, "\nRust files not reached by the counter: %s.\n", strings.Join(files, ", "))
	}

	b.WriteString("\n## Samples and commands\n\n[Raw samples](samples.json) include stdout, stderr, exit status and artifact evidence. " +
		"Release samples used for sizes also record the untimed binary size evidence. " +
		"Indexes below are zero-based. Bad samples are retained but excluded from the timing summary. " +
		"Commands are shown as executable and argv, excluding the timer.\n\n" +
		"| Raw index | Language | Case | Round | Wall | Proof or exclusion | Working directory / overrides / command |\n" +
		"| ---: | --- | --- | ---: | ---: | --- | --- |\n")
	for i, s := range r.Samples {
		proof := s.Proof
		if s.Invalid != "" {
			proof = "BAD: " + s.Invalid
		}
		wall := "—"
		if s.Wall >= 0 {
			wall = s.Wall.String()
		}
		fmt.Fprintf(&b, "| `[%d]` | %s | %s | %d | %s | %s | %s / %s / %s |\n",
			i, code(string(s.Language)), code(string(s.Case)), s.Round, wall, code(proof),
			code(s.Dir), keyValues(s.Env), code(fmt.Sprintf("%q", s.Command)))
	}
	return b.String()
}

func formatTiming(t Timing) string {
	counts := fmt.Sprintf("%d good, %d bad", t.Good, t.Bad)
	if t.Good == 0 {
		return "—; " + counts
	}
	return fmt.Sprintf("%s (%s–%s); %s", t.Median, t.Min, t.Max, counts)
}

func sizeBytes(n int64) string {
	if n == 0 {
		return "—"
	}
	return fmt.Sprint(n)
}

func sortedKeys[V any](m map[string]V) []string {
	return slices.Sorted(maps.Keys(m))
}

func keyValues(m map[string]string) string {
	if len(m) == 0 {
		return "—"
	}
	entries := make([]string, 0, len(m))
	for _, k := range sortedKeys(m) {
		entries = append(entries, code(k+"="+m[k]))
	}
	return strings.Join(entries, ", ")
}

var cellEscape = strings.NewReplacer("\r", " ", "\n", " ", "|", "&#124;")

func code(s string) string {
	return "<code>" + cellEscape.Replace(html.EscapeString(s)) + "</code>"
}
