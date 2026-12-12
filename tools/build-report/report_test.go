package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func fixtureReport() ReportInput {
	in := ReportInput{
		FinalRequested: true, FinalChecksPassed: true, GoProfiles: fixtureProfiles,
		Info: ReportInfo{
			Revision: "0123456", Host: "bench-mac", Arch: "arm64", Jobs: 8,
			Toolchains:  map[string]string{"Go": "go1.27.3", "Rust": "rustc 1.100.1"},
			Environment: map[string]string{"GOFLAGS": "-modcacherw", "RUSTC_WRAPPER": "(unset)"},
			CachePolicy: "New build caches for clean builds; shared downloaded sources.",
			Sizes: map[Language]AppSizes{
				Go:   {Binaries: fixtureBinarySizes(Go), Bundle: 24000, Closure: 38000, Fonts: 7000, Icons: 2000},
				Rust: {Binaries: fixtureBinarySizes(Rust), Bundle: 28000, Closure: 42000, Fonts: 7000, Icons: 2000},
			},
			Dependencies: &DependencyCounts{CargoPackages: 151, GoModules: 3, GoStdlibPackages: 72},
			Lines:        []LineCount{{Go, "tau/go/internal/app", 4000, 700}, {Rust, "tau-app/screens", 18000, 6000}},
		},
	}
	for i, elapsed := range []time.Duration{5, 1, 6, 2, 3, 4} {
		for _, kind := range []Case{CleanRelease, CleanDebug, UIEdit, NoOp, Tests, Packaging} {
			for _, lang := range []Language{Go, Rust} {
				s := fixtureSample(lang, kind)
				s.Round, s.Wall = i+1, elapsed*time.Second
				if lang == Rust && kind == CleanDebug {
					s.Wall += 10 * time.Second
				}
				if lang == Rust && kind == CleanRelease {
					s.Wall += 2 * time.Second // different median, overlapping ranges
				}
				if kind == UIEdit {
					s.Edit.Nonce += string(lang) + elapsed.String()
					s.Edit.FoundNonces = []string{s.Edit.Nonce}
				}
				in.Samples = append(in.Samples, s)
			}
		}
	}
	return in
}

func TestAssessUsesOnlyGoodSamplesAndKeepsRawFailures(t *testing.T) {
	in := fixtureReport()
	in.Samples[0].Stderr = dropLine(in.Samples[0].Stderr, "/link ")
	in.Samples[0].Wall = time.Hour
	r := assess(in)
	if !r.Final {
		t.Fatalf("five good samples should suffice: %v", r.PartialReasons)
	}
	if got := r.Timings[0].Go; got != (Timing{Good: 5, Bad: 1, Median: 3 * time.Second, Min: time.Second, Max: 6 * time.Second}) {
		t.Fatalf("Go release stats = %+v", got)
	}
	if got := r.Timings[0].Rust; got.Median != 5500*time.Millisecond {
		t.Fatalf("even-sample Rust median = %s", got.Median)
	}
	raw, err := json.Marshal(r.Samples)
	if err != nil || len(r.Samples) != len(in.Samples) || r.Samples[0].Wall != time.Hour || !strings.Contains(string(raw), "link") {
		t.Fatalf("invalid sample lost: %v", err)
	}
}

func TestAssessPartialAndDuplicateEvidence(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*ReportInput)
		want   string
	}{
		{"interim stays partial with enough samples", func(in *ReportInput) { in.FinalRequested = false }, "interim"},
		{"failed final checks", func(in *ReportInput) { in.FinalChecksPassed = false }, "final checks"},
		{"too few good samples", func(in *ReportInput) {
			in.Samples[0].Stderr, in.Samples[12].Stderr = "", ""
		}, "4 of 5"},
		{"duplicate round does not fill a gap", func(in *ReportInput) {
			in.Samples[0].Stderr = ""
			in.Samples[12].Round = in.Samples[24].Round
		}, "4 of 5"},
		{"empty cases are also partial", func(in *ReportInput) { in.Samples = nil }, "0 of 5"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := fixtureReport()
			tc.mutate(&in)
			r := assess(in)
			if r.Final || !strings.Contains(strings.Join(r.PartialReasons, "\n"), tc.want) || !strings.HasPrefix(render(r), "# Build report — PARTIAL") {
				t.Fatalf("final = %v; partial reasons = %v", r.Final, r.PartialReasons)
			}
		})
	}
}

func TestAssessRejectsNonceAlreadyUsedInAFailedSample(t *testing.T) {
	in := fixtureReport()
	in.Samples[4].ExitCode = 1
	in.Samples[16].Edit = in.Samples[4].Edit
	r := assess(in)
	if r.Final || !strings.Contains(r.Samples[16].Invalid, "reused nonce") || r.Timings[2].Go.Good != 4 {
		t.Fatalf("reused nonce sampled: final=%v, reason=%q, timing=%+v", r.Final, r.Samples[16].Invalid, r.Timings[2].Go)
	}
}

func TestRenderExplainsNumbersAndReferencesEvidence(t *testing.T) {
	in := fixtureReport()
	in.Samples[0].Stderr = dropLine(in.Samples[0].Stderr, "/link ")
	in.Samples[0].Env["GOCACHE"] = "/tmp/good|cache"
	md := render(assess(in))
	for _, part := range []string{
		"# Build report — FINAL", "0123456", "bench-mac", "arm64", "go1.27.3", "rustc 1.100.1", "Jobs: 8",
		"GOFLAGS=-modcacherw", "RUSTC_WRAPPER=(unset)", "shared downloaded sources", "GOCACHE=/tmp/good&#124;cache",
		"samples.json", "inventory.json", "[0]", "link", "-count=1", "du -sk", "path-info -S", ".#bundle-go",
		"| Unstripped release binary | 17000 | 11000 |",
		"| Rust original: debug info removed (`/usr/bin/strip -S`) | 13000 | — |",
		"| Go original: linker-stripped (`-s -w`) | — | 9000 |",
		"| Fair comparison: common macOS strip | 10000 | 8000 |",
		"`/usr/bin/strip -o <output> <input>`", "each unstripped release binary",
		"| .app bundle | 28000 | 24000 |", "| Nix closure | 42000 | 38000 |",
		"| Fonts | 7000 | 7000 |", "| Icons | 2000 | 2000 |",
		"Cargo packages", "151", "external Go modules", "stdlib packages", "72", "tau/go/internal/app", "4000", "tau-app/screens", "6000",
		"diagrams", "server-provided conversation names", "changes", "ranges overlap", "Go faster", "1s–6s", "5 good, 1 bad",
	} {
		if !strings.Contains(md, part) {
			t.Errorf("report missing %q", part)
		}
	}
	if strings.Contains(md, "| Stripped binary |") {
		t.Error("report conflates the original strip methods")
	}
	for _, row := range strings.Split(md, "\n") {
		if strings.HasPrefix(row, "| clean release |") && !strings.Contains(row, "ranges overlap") {
			t.Errorf("overlapping release ranges presented as a win: %s", row)
		}
	}
	in.FinalRequested = false
	sizes := in.Info.Sizes[Go]
	sizes.Binaries.CommonStripped = BinarySize{Error: "strip failed"}
	in.Info.Sizes[Go] = sizes
	md = render(assess(in))
	if strings.Contains(md, "Go faster") || strings.Contains(md, "Rust faster") {
		t.Error("partial report claimed a winner")
	}
	if !strings.Contains(md, "| Fair comparison: common macOS strip | 10000 | — |") {
		t.Error("partial report did not show the missing Go common-strip result")
	}
}
