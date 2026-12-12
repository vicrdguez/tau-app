package main

import (
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func fixtureBinarySizes(lang Language) BinarySizes {
	if lang == Rust {
		return BinarySizes{
			Unstripped:       BinarySize{Bytes: 17000, Output: "/tmp/rust/release", Method: "Unstripped Rust release", Command: []string{"cargo", "build", "--release"}},
			OriginalStripped: BinarySize{Bytes: 13000, Output: "/tmp/rust/debug-stripped", Method: "Rust debug-info strip", Command: []string{"/usr/bin/strip", "-S", "-o", "/tmp/rust/debug-stripped", "/tmp/rust/release"}},
			CommonStripped:   BinarySize{Bytes: 10000, Output: "/tmp/rust/full", Method: "Common macOS strip", Command: []string{"/usr/bin/strip", "-o", "/tmp/rust/full", "/tmp/rust/release"}},
		}
	}
	return BinarySizes{
		Unstripped:       BinarySize{Bytes: 11000, Output: "/tmp/go/unstripped", Method: "Go release without -s -w", Command: []string{"go", "build", "-ldflags=-X main.production=1", "-o", "/tmp/go/unstripped", "fixture"}},
		OriginalStripped: BinarySize{Bytes: 9000, Output: "/tmp/go/release", Method: "Go linker strip (-s -w)", Command: []string{"go", "build", "-ldflags=-s -w -X main.production=1", "-o", "/tmp/go/release", "fixture"}},
		CommonStripped:   BinarySize{Bytes: 8000, Output: "/tmp/go/full", Method: "Common macOS strip", Command: []string{"/usr/bin/strip", "-o", "/tmp/go/full", "/tmp/go/unstripped"}},
	}
}

func TestFinalRefusesPartialOrMissingInventory(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Report)
	}{
		{"partial", func(r *Report) { r.Final = false }},
		{"missing inventory", func(r *Report) { r.Info = ReportInfo{} }},
		{"missing Rust common strip", func(r *Report) {
			s := r.Info.Sizes[Rust]
			s.Binaries.CommonStripped = BinarySize{}
			r.Info.Sizes[Rust] = s
		}},
		{"failed Go common strip", func(r *Report) {
			s := r.Info.Sizes[Go]
			s.Binaries.CommonStripped.Error = "strip failed"
			r.Info.Sizes[Go] = s
		}},
		{"invalid Rust common size", func(r *Report) {
			s := r.Info.Sizes[Rust]
			s.Binaries.CommonStripped.Bytes = -1
			r.Info.Sizes[Rust] = s
		}},
		{"common strip without command", func(r *Report) {
			s := r.Info.Sizes[Go]
			s.Binaries.CommonStripped.Command = nil
			r.Info.Sizes[Go] = s
		}},
		{"common strip on wrong Go input", func(r *Report) {
			s := r.Info.Sizes[Go]
			s.Binaries.CommonStripped.Command[3] = s.Binaries.OriginalStripped.Output
			r.Info.Sizes[Go] = s
		}},
		{"complete", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := fixtureReport().Info
			info.Lines = []LineCount{{Rust, "total", 1, 0}, {Go, "total", 1, 0}}
			report := Report{Final: true, Info: info}
			if tc.change != nil {
				tc.change(&report)
			}
			if err := finalOutputAllowed(report); (err == nil) != (tc.change == nil) {
				t.Fatalf("final publication eligibility: %v", err)
			}
		})
	}
}

func TestSaveReportKeepsRawSizeEvidence(t *testing.T) {
	in := fixtureReport()
	s := in.Samples[0] // Go clean release
	goSizes := in.Info.Sizes[Go].Binaries
	s.BinarySizes = &goSizes
	in.Samples = []Sample{s}
	root := t.TempDir()
	dir, err := saveReport(root, false, assess(in))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		file string
		want []string
	}{
		{"inventory.json", []string{`"Rust debug-info strip"`, `"Go linker strip (-s -w)"`, `"Go release without -s -w"`, `"Common macOS strip"`, `"Bytes":10000`, `"Bytes":8000`}},
		{"samples.json", []string{`"BinarySizes"`, `"Bytes":8000`, `["/usr/bin/strip","-o","/tmp/go/full","/tmp/go/unstripped"]`, `"-ldflags=-s -w -X main.production=1"`, `"-ldflags=-X main.production=1"`}},
	} {
		data, err := os.ReadFile(filepath.Join(dir, tc.file))
		if err != nil || !json.Valid(data) {
			t.Fatalf("%s: missing or invalid JSON: %v", tc.file, err)
		}
		for _, want := range tc.want {
			if !strings.Contains(string(data), want) {
				t.Errorf("%s missing %s", tc.file, want)
			}
		}
	}
}

func TestBinarySizesRejectsInvalidArtifacts(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("requires macOS strip")
	}
	for _, tc := range []struct {
		name, body string
		lang       Language
	}{
		{"empty release", "", Rust},
		{"non-executable release", "not a Mach-O", Rust},
		{"successful build with no output", "", Go},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			binary := filepath.Join(dir, "release")
			original := []byte(tc.body)
			if tc.lang == Go {
				path, err := os.Executable()
				if err != nil {
					t.Fatal(err)
				}
				original, err = os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(binary, original, 0600); err != nil {
				t.Fatal(err)
			}
			r := runner{ctx: t.Context(), tmp: dir, env: buildEnvironment(dir, 1)}
			s := Sample{Language: tc.lang, Dir: dir, Build: BuildEvidence{Binary: binary},
				Command: []string{"/usr/bin/true", "build", "-ldflags=-s -w -X main.production=1", "-o", binary, "."}}
			sizes, err := r.binarySizes(s)
			if err == nil || sizes.CommonStripped.Bytes != 0 {
				t.Fatalf("invalid artifact supplied a common-strip size: %v", err)
			}
			if tc.lang == Rust && sizes.Unstripped.Error == "" {
				t.Fatal("missing raw evidence of invalid release artifact")
			}
			if tc.lang == Go && (sizes.OriginalStripped.Bytes <= 0 || sizes.Unstripped.Error == "") {
				t.Fatal("missing raw evidence that the alternate build produced no output")
			}
			body, err := os.ReadFile(binary)
			if err != nil || !slices.Equal(body, original) {
				t.Fatal("invalid original was modified")
			}
		})
	}
}

// Opt in with TAU_BUILD_REPORT_FIXTURES=1 and go, cargo, rustc on PATH.
// Builds only tiny isolated executables; never times or builds tau-app.
func TestBinarySizesDarwinBuilders(t *testing.T) {
	if runtime.GOOS != "darwin" || os.Getenv("TAU_BUILD_REPORT_FIXTURES") != "1" {
		t.Skip("opt-in Darwin builder fixture")
	}
	for _, lang := range []Language{Rust, Go} {
		t.Run(string(lang), func(t *testing.T) {
			dir := t.TempDir()
			r := runner{ctx: t.Context(), tmp: dir, env: buildEnvironment(dir, 2)}
			for _, key := range []string{"HOME", "TMPDIR"} {
				if err := os.Mkdir(r.env[key], 0700); err != nil {
					t.Fatal(err)
				}
			}
			write := func(file, data string) {
				t.Helper()
				path := filepath.Join(dir, file)
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			build := func(argv ...string) {
				t.Helper()
				if _, err := output(r.ctx, dir, r.env, argv...); err != nil {
					t.Fatal(err)
				}
			}
			hash := func(path string) string {
				t.Helper()
				v, _, err := binaryFacts(path, false)
				if err != nil || v == "" {
					t.Fatalf("missing artifact %s: %v", path, err)
				}
				return v
			}
			binary := filepath.Join(dir, "release")
			unstripped, originalStripped := binary, binary
			var argv []string
			if lang == Rust {
				write("Cargo.toml", "[package]\nname = 'strip-fixture'\nversion = '0.1.0'\nedition = '2021'\n[profile.release]\ndebug = true\n")
				write("src/main.rs", `fn main() { println!("rust fixture"); }`)
				binary = filepath.Join(dir, "target", "release", "strip-fixture")
				unstripped = binary
				argv = []string{"cargo", "build", "--offline", "--release"}
				build(argv...)
			} else {
				write("go.mod", "module fixture\n\ngo 1.25.0\n")
				write("main.go", "package main\nvar production = \"debug\"\nfunc main() { println(production) }\n")
				r.env["GOCACHE"] = filepath.Join(dir, "cache")
				goTool, err := exec.LookPath("go")
				if err != nil {
					t.Fatal(err)
				}
				argv = []string{goTool, "build", "-trimpath", "-tags=mygo_noinspector", "-ldflags=-s -w -X main.production=1", "-o", binary, "."}
				build(argv...)
				unstripped, originalStripped = filepath.Join(dir, "expected-unstripped"), binary
				build(goTool, "build", "-trimpath", "-tags=mygo_noinspector", "-ldflags=-X main.production=1", "-o", unstripped, ".")
			}
			before := hash(binary)
			s := Sample{Language: lang, Dir: dir, Command: argv, Build: BuildEvidence{Binary: binary, AfterHash: before}}
			sizes, err := r.binarySizes(s)
			if err != nil {
				t.Fatal(err)
			}
			// Apple strip ad-hoc signs Mach-O outputs; the output basename
			// affects that signature. Use the same basename in another directory.
			ref := filepath.Join(dir, "references")
			if err := os.Mkdir(ref, 0700); err != nil {
				t.Fatal(err)
			}
			if lang == Rust {
				originalStripped = filepath.Join(ref, filepath.Base(sizes.OriginalStripped.Output))
				build("/usr/bin/strip", "-S", "-o", originalStripped, binary)
			}
			expected := filepath.Join(ref, filepath.Base(sizes.CommonStripped.Output))
			build("/usr/bin/strip", "-o", expected, unstripped)
			for _, tc := range []struct {
				got  BinarySize
				want string
			}{{sizes.Unstripped, unstripped}, {sizes.OriginalStripped, originalStripped}, {sizes.CommonStripped, expected}} {
				info, err := os.Stat(tc.want)
				if err != nil || tc.got.Bytes != info.Size() || hash(tc.got.Output) != hash(tc.want) {
					t.Fatalf("wrong output for %s: %v", tc.got.Method, err)
				}
			}
			common := sizes.CommonStripped
			if !slices.Equal(common.Command, []string{"/usr/bin/strip", "-o", common.Output, sizes.Unstripped.Output}) ||
				common.Output == binary || common.Output == sizes.Unstripped.Output || common.Output == sizes.OriginalStripped.Output {
				t.Fatal("common strip did not use the unstripped release with a distinct output")
			}
			if hash(binary) != before {
				t.Fatal("original release hash changed")
			}
		})
	}
}

func TestMeasurementEnvironmentDoesNotForwardSecretsOrCompilerOverrides(t *testing.T) {
	root := t.TempDir()
	for _, k := range []string{"HOME", "TAU_TOKEN", "TAU_FINAL", "AWS_SECRET_ACCESS_KEY", "GITHUB_TOKEN", "HTTP_PROXY", "GOPROXY", "GOCACHEPROG", "GOTOOLCHAIN", "RUSTC_WRAPPER", "RUSTFLAGS", "NIX_CONFIG", "GIT_CONFIG_COUNT"} {
		t.Setenv(k, "do-not-forward-me")
	}
	t.Setenv("PATH", root+":relative-entry:/usr/bin")
	env := buildEnvironment(root, 4)
	for k, v := range env {
		if strings.Contains(v, "do-not-forward-me") || strings.Contains(v, "relative-entry") {
			t.Fatalf("unsafe inherited %s=%q", k, v)
		}
	}
	for k, want := range map[string]string{"HOME": filepath.Join(root, "home"), "GOTOOLCHAIN": "local", "GOENV": "off", "CGO_ENABLED": "0", "GOPROXY": "off", "CARGO_NET_OFFLINE": "true"} {
		if env[k] != want {
			t.Errorf("%s = %q, want %q", k, env[k], want)
		}
	}
}

func TestPortableTimerUsesOnlyItsOwnRealLine(t *testing.T) {
	for input, want := range map[string]time.Duration{
		"real 0.00\nuser 0.00\nsys 0.00\n": 0,
		"real 1.23\nuser 4.56\nsys 0.10\n": 1230 * time.Millisecond,
		"real  2.010\n":                    2010 * time.Millisecond,
		"user 0.22\n":                      -1,
		"real -1\n":                        -1,
		"real .123\nreal .456\n":           -1,
	} {
		if got := wallDuration(input); got != want {
			t.Errorf("wallDuration(%q) = %v, want %v", input, got, want)
		}
	}
}

func TestCargoTreeSeparatesHostWorkAndPreservesIDs(t *testing.T) {
	metadata := `{"packages":[
		{"id":"path+file:///src/app#tau-app@0.1.0","name":"tau-app","version":"0.1.0","manifest_path":"/src/app/Cargo.toml"},
		{"id":"registry+https://github.com/rust-lang/crates.io-index#shared@1.0.0","name":"shared","version":"1.0.0","source":"registry+https://github.com/rust-lang/crates.io-index"},
		{"id":"git+https://example.com/foo?rev=abcdef01#shared@1.0.0","name":"shared","version":"1.0.0","source":"git+https://example.com/foo?rev=abcdef01#abcdef0123456789"},
		{"id":"macro-id","name":"macro","version":"0.1.0","source":"registry+https://github.com/rust-lang/crates.io-index"},
		{"id":"build-id","name":"helper","version":"0.2.0","source":"registry+https://github.com/rust-lang/crates.io-index"}
	]}`
	tree := "tau-app v0.1.0 (/src/app)\n" +
		"|-- shared v1.0.0\n" +
		"|-- shared v1.0.0 (https://example.com/foo?rev=abcdef01#abcdef01)\n" +
		"`-- macro v0.1.0 (proc-macro)\n" +
		"    `-- shared v1.0.0\n" +
		"[build-dependencies]\n" +
		"`-- helper v0.2.0\n"
	graph, err := resolveCargo(metadata, tree)
	if err != nil {
		t.Fatal(err)
	}
	registry := "registry+https://github.com/rust-lang/crates.io-index#shared@1.0.0"
	app := "path+file:///src/app#tau-app@0.1.0"
	if graph.app != app || graph.dependencies != 4 ||
		!slices.Equal(graph.target, []string{"git+https://example.com/foo?rev=abcdef01#shared@1.0.0", app, registry}) ||
		!slices.Equal(graph.host, []string{"build-id", "macro-id", registry}) {
		t.Fatalf("resolved graph = %+v", graph)
	}
}

func TestGoGraphCountsModulesAndFindsTransitiveUIImporters(t *testing.T) {
	graph, err := resolveGo(`
		{"ImportPath":"unsafe","Standard":true,"GoFiles":["unsafe.go"]}
		{"ImportPath":"os","Standard":true,"GoFiles":["file.go"]}
		{"ImportPath":"example.org/core","GoFiles":["x.go"],"Module":{"Path":"example.org/core","Version":"v1.0.0"}}
		{"ImportPath":"example.org/core/widget","GoFiles":["x.go"],"Module":{"Path":"example.org/core","Version":"v1.0.0"}}
		{"ImportPath":"tau/go/internal/app","GoFiles":["home.go"],"Imports":["os","example.org/core/widget"]}
		{"ImportPath":"tau/go/internal/launch","GoFiles":["launch.go"],"Imports":["tau/go/internal/app"]}
		{"ImportPath":"tau/go/cmd/tau-go","Name":"main","GoFiles":["main.go"],"Imports":["tau/go/internal/launch"]}
	`, "tau/go/cmd/tau-go", "tau/go/internal/app")
	if err != nil {
		t.Fatal(err)
	}
	if graph.modules != 1 || graph.stdlib != 2 || slices.Contains(graph.target, "unsafe") || len(graph.target) != 6 ||
		!slices.Equal(graph.edit, []string{"tau/go/internal/app", "tau/go/cmd/tau-go", "tau/go/internal/launch"}) {
		t.Fatalf("resolved graph = %+v", graph)
	}
}

func TestHomeUIEdit(t *testing.T) {
	src, err := os.ReadFile("../../go/internal/app/home.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		lang  Language
		src   string
		label string // empty when selection must fail
	}{
		{"Go Home source", Go, string(src), "No projects yet · ␣pb binds one"},
		{"Go label absent", Go, `const note = "No projects yet"`, ""},
		{"Go label ambiguous", Go, string(src) + "\n" + string(src), ""},
		{"Rust Home fixture", Rust, `list::line(t, "No projects yet", t.c.fg.alt)`, "No projects yet"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			edited, nonce, err := changedHomeLiteral([]byte(tc.src), tc.lang)
			if tc.label == "" {
				if err == nil || edited != nil || nonce != "" {
					t.Fatal("expected no edit without a unique full label")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !noncePattern.MatchString(nonce) || !strings.Contains(string(edited), `"`+tc.label+" "+nonce+`"`) ||
				strings.Replace(string(edited), " "+nonce, "", 1) != tc.src {
				t.Fatalf("expected only a nonce appended to the displayed Home label %q", tc.label)
			}
		})
	}
}

func TestAssetsUseResolvedBytesOnce(t *testing.T) {
	root := t.TempDir()
	font := filepath.Join(root, "font.ttf")
	for file, data := range map[string]string{font: "five!", filepath.Join(root, "license.txt"): "not a font"} {
		if err := os.WriteFile(file, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(font, filepath.Join(root, "alias.ttf")); err != nil {
		t.Fatal(err)
	}
	got, err := assetBytes([]string{root, root}, ".ttf")
	if err != nil || got != 5 {
		t.Fatalf("fonts = %d, %v; want 5 bytes", got, err)
	}
}

func TestCaseEnvironmentsKeepSetupOverridesOutOfOtherSamples(t *testing.T) {
	base := map[string]string{"GOPROXY": "off"}
	got := envWith(base, map[string]string{"GOPROXY": "https://proxy.golang.org", "TAU_FINAL": "1"})
	if !maps.Equal(base, map[string]string{"GOPROXY": "off"}) || !maps.Equal(got, map[string]string{"GOPROXY": "https://proxy.golang.org", "TAU_FINAL": "1"}) {
		t.Fatalf("setup overrides changed the baseline: base=%v overrides=%v", base, got)
	}
}
