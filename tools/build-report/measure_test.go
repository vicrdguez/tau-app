package main

import (
	"slices"
	"strings"
	"testing"
	"time"
)

var fixtureProfiles = GoProfiles{Debug: []string{"-gcflags=all=-N -l"}}

func fixtureSample(lang Language, kind Case) Sample {
	s := Sample{Language: lang, Case: kind, Round: 1, Wall: time.Second, Dir: "/work", Env: map[string]string{"CGO_ENABLED": "0"}}
	if kind == Packaging {
		s.Command = []string{"nix", "build", "--log-format", "internal-json", "--json", "--no-link", ".#app"}
		if lang == Go {
			s.Command[len(s.Command)-1] = ".#bundle-go"
		}
		s.PackageDrv = "/nix/store/5zf0p34gs15kf6ns0ap18lys1gd2hpw8-report-nix-fixture.46S6t1.drv"
		s.Stdout, s.Stderr = nixBuiltJSON, nixBuiltLog
		return s
	}
	if kind == Tests {
		if lang == Go {
			s.Command, s.Stdout = []string{"go", "test", "-json", "-count=1", "./..."}, goTest
		} else {
			s.Command, s.Stdout = []string{"cargo", "test", "--offline"}, cargoTest
		}
		return s
	}
	b := &s.Build
	b.AfterHash = "new"
	if kind == UIEdit {
		b.BeforeHash = "old"
		s.Edit = EditEvidence{Nonce: "work-nonce-first", PreviousNonce: "work-nonce-baseline", FoundNonces: []string{"work-nonce-first"}}
	} else if kind == NoOp {
		b.BeforeHash = b.AfterHash
	}
	if lang == Go {
		b.AppPackage = "example.com/report"
		b.TargetPackages = []string{b.AppPackage, "example.com/report/app", "runtime"}
		b.EditPackages = []string{"example.com/report/app", b.AppPackage}
		b.GoToolDir = "/toolchain/go/pkg/tool/darwin_arm64"
		b.Binary = "/work/go/out"
		s.Command = []string{"go", "build", "-x"}
		s.Stderr = map[Case]string{CleanRelease: goRelease, CleanDebug: goDebug, UIEdit: goEdit, NoOp: goNoop}[kind]
		if kind == CleanDebug {
			s.Command = append(s.Command, fixtureProfiles.Debug...)
			b.Binary = "/work/go/debug"
		}
		s.Command = append(s.Command, "-o", b.Binary, b.AppPackage)
	} else {
		b.AppPackage = "path+file:///work/rust/tau-app#0.1.0"
		b.TargetPackages = []string{b.AppPackage, "path+file:///work/rust/tau-client#0.1.0"}
		b.HostPackages = []string{"path+file:///work/rust/host-utils#0.1.0"}
		b.CargoTargetDir, b.CargoTarget = "/work/rust/tau-app/target", "aarch64-apple-darwin"
		s.Command = []string{"cargo", "build", "--offline", "--message-format=json", "--target", b.CargoTarget, "-p", "tau-app"}
		profile := "debug"
		if kind != CleanDebug {
			s.Command = append(s.Command, "--release")
			profile = "release"
		}
		b.Binary = b.CargoTargetDir + "/" + b.CargoTarget + "/" + profile + "/tau-app"
		s.Stdout = map[Case]string{CleanRelease: cargoRelease, CleanDebug: cargoDebug, UIEdit: cargoEdit, NoOp: cargoNoop}[kind]
	}
	return s
}

func TestVerdictAcceptsRealWork(t *testing.T) {
	for _, lang := range []Language{Go, Rust} {
		for _, kind := range []Case{CleanRelease, CleanDebug, UIEdit, NoOp, Tests, Packaging} {
			t.Run(string(lang)+"/"+string(kind), func(t *testing.T) {
				if proof, reason := verdict(fixtureSample(lang, kind), fixtureProfiles); reason != "" || proof == "" {
					t.Fatalf("proof = %q, reason = %q", proof, reason)
				}
			})
		}
	}
}

func TestVerdictRejectsInsufficientEvidence(t *testing.T) {
	for _, tc := range []struct {
		name   string
		lang   Language
		kind   Case
		change func(*Sample)
		reason string
	}{
		{"command failed", Go, CleanRelease, func(s *Sample) { s.ExitCode = 2 }, "exit"},
		{"command not measured", Go, CleanRelease, func(s *Sample) { s.Wall = -1 }, "duration"},
		{"not a clean output slot", Go, CleanRelease, func(s *Sample) { s.Build.BeforeHash = "old" }, "clean"},
		{"Go dependency only mentioned in a file name", Go, CleanRelease, func(s *Sample) {
			s.Stderr = dropLine(s.Stderr, " -p runtime ") + "\necho /toolchain/go/pkg/tool/darwin_arm64/compile -p runtime"
		}, "runtime"},
		{"Go link absent", Go, CleanRelease, func(s *Sample) { s.Stderr = dropLine(s.Stderr, "/link ") }, "link"},
		{"unrelated Go link", Go, UIEdit, func(s *Sample) {
			s.Stderr = strings.Replace(s.Stderr, "/link -o $WORK/b001/exe/a.out", "/link -o $WORK/b003/exe/a.out", 1)
		}, "link"},
		{"Go debug mislabeled release", Go, CleanRelease, func(s *Sample) {
			*s = fixtureSample(Go, CleanDebug)
			s.Case = CleanRelease
		}, "profile"},
		{"Go edit compiled an unrelated package", Go, UIEdit, func(s *Sample) {
			s.Stderr = goRelease
		}, "runtime"},
		{"Go edit did not compile the changed package", Go, UIEdit, func(s *Sample) {
			s.Stderr = dropLine(s.Stderr, " -p example.com/report/app ")
		}, "example.com/report/app"},
		{"Go edit reused previous nonce", Go, UIEdit, func(s *Sample) { s.Edit.PreviousNonce = s.Edit.Nonce }, "nonce"},
		{"Go edit still holds previous nonce", Go, UIEdit, func(s *Sample) {
			s.Edit.FoundNonces = append(s.Edit.FoundNonces, s.Edit.PreviousNonce)
		}, "nonce"},
		{"Rust edit never landed", Rust, UIEdit, func(s *Sample) { s.Edit.FoundNonces = nil }, "nonce"},
		{"Rust edit rebuilt a dependency", Rust, UIEdit, func(s *Sample) {
			s.Stdout = cargoRelease
		}, "tau-client"},
		{"Rust missing target dependency", Rust, CleanRelease, func(s *Sample) {
			s.Stdout = dropLine(s.Stdout, "#0.1.0\",\"target\":{\"kind\":[\"lib\"],\"name\":\"tau_client\"")
		}, "tau-client"},
		{"Rust host build of dependency is not a target build", Rust, CleanRelease, func(s *Sample) {
			s.Stdout = strings.ReplaceAll(s.Stdout, "/target/aarch64-apple-darwin/release/build/tau-client", "/target/release/build/tau-client")
		}, "tau-client"},
		{"Rust missing host dependency", Rust, CleanRelease, func(s *Sample) {
			s.Stdout = dropLine(s.Stdout, "\"name\":\"host_utils\"")
		}, "host-utils"},
		{"Rust app build script is not the executable", Rust, CleanRelease, func(s *Sample) {
			s.Stdout = dropLine(s.Stdout, "\"name\":\"tau-app\"")
		}, "executable"},
		{"Rust fresh host tool in clean build", Rust, CleanRelease, func(s *Sample) {
			s.Stdout = strings.Replace(s.Stdout, "\"executable\":null,\"fresh\":false}\n{\"reason\":\"compiler-artifact\",\"package_id\":\"path+file:///work/rust/tau-app", "\"executable\":null,\"fresh\":true}\n{\"reason\":\"compiler-artifact\",\"package_id\":\"path+file:///work/rust/tau-app", 1)
		}, "fresh"},
		{"Rust missing freshness flag", Rust, CleanRelease, func(s *Sample) {
			s.Stdout = strings.Replace(s.Stdout, ",\"fresh\":false", "", 1)
		}, "fresh"},
		{"Rust test executable is not a build executable", Rust, CleanDebug, func(s *Sample) {
			s.Stdout = strings.ReplaceAll(s.Stdout, "\"test\":false", "\"test\":true")
		}, "test"},
		{"Rust debug artifact not release", Rust, CleanRelease, func(s *Sample) {
			s.Stdout = cargoDebug
		}, "profile"},
		{"Rust no-op rebuilt code", Rust, NoOp, func(s *Sample) { s.Stdout = cargoEdit }, "rebuild"},
		{"Go no-op relinked", Go, NoOp, func(s *Sample) {
			for _, line := range strings.Split(goRelease, "\n") {
				if strings.Contains(line, "/link ") {
					s.Stderr += "\n" + line
				}
			}
		}, "link"},
		{"Go no-op missing trace", Go, NoOp, func(s *Sample) { s.Stderr = "" }, "trace"},
		{"Go no-op binary changed", Go, NoOp, func(s *Sample) { s.Build.AfterHash = "different" }, "hash"},
		{"Rust tests failed despite a passing suite", Rust, Tests, func(s *Sample) { s.Stdout += "\n" + cargoFailed }, "failed"},
		{"Rust only ran empty suites", Rust, Tests, func(s *Sample) { s.Stdout = dropLine(s.Stdout, "1 passed") }, "no tests"},
		{"Go test failure in another package", Go, Tests, func(s *Sample) { s.Stdout = goFailed }, "fail"},
		{"Go cached tests replay actual run and pass events", Go, Tests, func(s *Sample) { s.Stdout = goCached }, "cached"},
		{"Go package pass is not a test pass", Go, Tests, func(s *Sample) {
			s.Stdout = dropLine(s.Stdout, "\"Test\":\"TestName\"")
		}, "no tests"},
		{"Go missing test package result", Go, Tests, func(s *Sample) {
			s.Stdout = dropLine(s.Stdout, "\"Elapsed\":0.288")
		}, "incomplete"},
		{"cached Nix output is not a packaging time", Go, Packaging, func(s *Sample) {
			s.Stdout, s.Stderr = nixCachedJSON, nixCachedLog
		}, "packaging build"},
		{"Nix built a prerequisite during packaging", Rust, Packaging, func(s *Sample) {
			s.Stderr += "\n" + strings.ReplaceAll(nixBuiltLog, s.PackageDrv, "/nix/store/input.drv")
		}, "other derivation"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := fixtureSample(tc.lang, tc.kind)
			tc.change(&s)
			if proof, reason := verdict(s, fixtureProfiles); proof != "" || !strings.Contains(reason, tc.reason) {
				t.Fatalf("proof = %q, reason = %q, want reason containing %q", proof, reason, tc.reason)
			}
		})
	}
}

func TestVerdictAcceptsQuotedGoActions(t *testing.T) {
	s := fixtureSample(Go, CleanRelease)
	s.Build.GoToolDir = "/tool chain/pkg/tool/darwin_arm64"
	s.Build.Binary = "/work/Go app/out"
	s.Command = slices.Clone(s.Command)
	s.Command[len(s.Command)-2] = s.Build.Binary
	s.Stderr = strings.NewReplacer(
		"/toolchain/go/pkg/tool/darwin_arm64/compile", `"/tool chain/pkg/tool/darwin_arm64/compile"`,
		"/toolchain/go/pkg/tool/darwin_arm64/link", `"/tool chain/pkg/tool/darwin_arm64/link"`,
		"GOROOT='/toolchain/go'", "GOROOT='/tool chain'",
		"/work/go/out", `"/work/Go app/out"`,
	).Replace(s.Stderr)
	if proof, reason := verdict(s, fixtureProfiles); proof == "" || reason != "" {
		t.Fatalf("proof = %q, reason = %q", proof, reason)
	}
}

func dropLine(log, match string) string {
	lines := strings.Split(log, "\n")
	return strings.Join(slices.DeleteFunc(lines, func(line string) bool { return strings.Contains(line, match) }), "\n")
}

// Excerpts from Go 1.27.3, Cargo 1.100.1 (with --target), and Nix 2.35.3
// on aarch64-darwin. Irrelevant records/fields omitted and fixture paths normalized.
const (
	goRelease = `WORK=/var/folders/6l/kc_jx1z95ydf0lsdfz3cj8cm0000gn/T/go-build703057343
/toolchain/go/pkg/tool/darwin_arm64/compile -o $WORK/b002/_pkg_.a -trimpath "$WORK/b002=>" -p example.com/report/app -lang=go1.27 -complete -buildid 4QvPnQ2Whk-aDygJ2OgP/4QvPnQ2Whk-aDygJ2OgP -goversion go1.27.3 -c=12 -shared -nolocalimports -importcfg $WORK/b002/importcfg -pack ./app/home.go
/toolchain/go/pkg/tool/darwin_arm64/compile -o $WORK/b003/_pkg_.a -trimpath "$WORK/b003=>" -p runtime -lang=go1.27 -std -buildid IZrDyoOoi0DCq24dwazj/IZrDyoOoi0DCq24dwazj -goversion go1.27.3 -symabis $WORK/b003/symabis -c=12 -shared -nolocalimports -importcfg $WORK/b003/importcfg -pack -asmhdr $WORK/b003/go_asm.h /toolchain/go/src/runtime/alg.go
/toolchain/go/pkg/tool/darwin_arm64/compile -o $WORK/b001/_pkg_.a -trimpath "$WORK/b001=>" -p main -lang=go1.27 -complete -buildid lpMhvLI9UXLvLiNyChbq/lpMhvLI9UXLvLiNyChbq -goversion go1.27.3 -c=12 -shared -nolocalimports -importcfg $WORK/b001/importcfg -pack ./main.go
GOROOT='/toolchain/go' /toolchain/go/pkg/tool/darwin_arm64/link -o $WORK/b001/exe/a.out -importcfg $WORK/b001/importcfg.link -buildmode=pie -buildid=q-c1CUTb-d3W1QYyGrNl/lpMhvLI9UXLvLiNyChbq/Dp7ecmsSfCm7qfI6fmpu/q-c1CUTb-d3W1QYyGrNl -extld=clang $WORK/b001/_pkg_.a
mv $WORK/b001/exe/a.out /work/go/out`

	goDebug = `WORK=/var/folders/6l/kc_jx1z95ydf0lsdfz3cj8cm0000gn/T/go-build973433204
/toolchain/go/pkg/tool/darwin_arm64/compile -o $WORK/b002/_pkg_.a -trimpath "$WORK/b002=>" -p example.com/report/app -lang=go1.27 -complete -buildid f9Voz5t8Rj9M3uByC1Ul/f9Voz5t8Rj9M3uByC1Ul -goversion go1.27.3 -c=12 -shared -N -l -nolocalimports -importcfg $WORK/b002/importcfg -pack ./app/home.go
/toolchain/go/pkg/tool/darwin_arm64/compile -o $WORK/b003/_pkg_.a -trimpath "$WORK/b003=>" -p runtime -lang=go1.27 -std -buildid 0k-0UZTLvHIpCMqYDg5q/0k-0UZTLvHIpCMqYDg5q -goversion go1.27.3 -symabis $WORK/b003/symabis -c=12 -shared -N -l -nolocalimports -importcfg $WORK/b003/importcfg -pack -asmhdr $WORK/b003/go_asm.h /toolchain/go/src/runtime/alg.go
/toolchain/go/pkg/tool/darwin_arm64/compile -o $WORK/b001/_pkg_.a -trimpath "$WORK/b001=>" -p main -lang=go1.27 -complete -buildid 4tWmC3hXuw_2MuVhp0mV/4tWmC3hXuw_2MuVhp0mV -goversion go1.27.3 -c=12 -shared -N -l -nolocalimports -importcfg $WORK/b001/importcfg -pack ./main.go
GOROOT='/toolchain/go' /toolchain/go/pkg/tool/darwin_arm64/link -o $WORK/b001/exe/a.out -importcfg $WORK/b001/importcfg.link -buildmode=pie -buildid=qr1rS9gkmjWKYFCeC0BS/4tWmC3hXuw_2MuVhp0mV/IeEohM38fxTpCX3ibDpc/qr1rS9gkmjWKYFCeC0BS -extld=clang $WORK/b001/_pkg_.a
mv $WORK/b001/exe/a.out /work/go/debug`

	goEdit = `WORK=/var/folders/6l/kc_jx1z95ydf0lsdfz3cj8cm0000gn/T/go-build3889803866
/toolchain/go/pkg/tool/darwin_arm64/compile -o $WORK/b002/_pkg_.a -trimpath "$WORK/b002=>" -p example.com/report/app -lang=go1.27 -complete -buildid KIIs_THr3YH3AGQklYOr/KIIs_THr3YH3AGQklYOr -goversion go1.27.3 -c=12 -shared -nolocalimports -importcfg $WORK/b002/importcfg -pack ./app/home.go
/toolchain/go/pkg/tool/darwin_arm64/compile -o $WORK/b001/_pkg_.a -trimpath "$WORK/b001=>" -p main -lang=go1.27 -complete -buildid 2ouUoD230XhQ6kWMLvqP/2ouUoD230XhQ6kWMLvqP -goversion go1.27.3 -c=12 -shared -nolocalimports -importcfg $WORK/b001/importcfg -pack ./main.go
GOROOT='/toolchain/go' /toolchain/go/pkg/tool/darwin_arm64/link -o $WORK/b001/exe/a.out -importcfg $WORK/b001/importcfg.link -buildmode=pie -buildid=CPYpbZ7QZrROoQ6_x7sH/2ouUoD230XhQ6kWMLvqP/JqDZap2T5X86vKgJmE9q/CPYpbZ7QZrROoQ6_x7sH -extld=clang $WORK/b001/_pkg_.a
mv $WORK/b001/exe/a.out /work/go/out`

	goNoop = `WORK=/var/folders/6l/kc_jx1z95ydf0lsdfz3cj8cm0000gn/T/go-build2476876322`

	goTest = `{"Action":"start","Package":"example.com/report"}
{"Action":"output","Package":"example.com/report","Output":"?   \texample.com/report\t[no test files]\n"}
{"Action":"skip","Package":"example.com/report","Elapsed":0}
{"Action":"start","Package":"example.com/report/app"}
{"Action":"run","Package":"example.com/report/app","Test":"TestName"}
{"Action":"pass","Package":"example.com/report/app","Test":"TestName","Elapsed":0}
{"Action":"output","Package":"example.com/report/app","Output":"ok  \texample.com/report/app\t0.288s\n"}
{"Action":"pass","Package":"example.com/report/app","Elapsed":0.288}`

	goFailed = `{"Action":"start","Package":"example.com/report"}
{"Action":"output","Package":"example.com/report","Output":"?   \texample.com/report\t[no test files]\n"}
{"Action":"skip","Package":"example.com/report","Elapsed":0}
{"Action":"start","Package":"example.com/report/app"}
{"Action":"run","Package":"example.com/report/app","Test":"TestName"}
{"Action":"fail","Package":"example.com/report/app","Test":"TestName","Elapsed":0}
{"Action":"output","Package":"example.com/report/app","Output":"FAIL\n","OutputType":"frame"}
{"Action":"output","Package":"example.com/report/app","Output":"FAIL\texample.com/report/app\t0.288s\n","OutputType":"frame"}
{"Action":"fail","Package":"example.com/report/app","Elapsed":0.289}`

	goCached = `{"Action":"start","Package":"example.com/report"}
{"Action":"output","Package":"example.com/report","Output":"?   \texample.com/report\t[no test files]\n"}
{"Action":"skip","Package":"example.com/report","Elapsed":0}
{"Action":"start","Package":"example.com/report/app"}
{"Action":"run","Package":"example.com/report/app","Test":"TestName"}
{"Action":"pass","Package":"example.com/report/app","Test":"TestName","Elapsed":0}
{"Action":"output","Package":"example.com/report/app","Output":"ok  \texample.com/report/app\t(cached)\n"}
{"Action":"pass","Package":"example.com/report/app","Elapsed":0}`

	cargoRelease = `{"reason":"compiler-artifact","package_id":"path+file:///work/rust/tau-client#0.1.0","target":{"kind":["lib"],"name":"tau_client"},"profile":{"opt_level":"3","test":false},"filenames":["/work/rust/tau-app/target/aarch64-apple-darwin/release/build/tau-client/5d59ec15e81ab835/out/libtau_client-5d59ec15e81ab835.rlib","/work/rust/tau-app/target/aarch64-apple-darwin/release/build/tau-client/5d59ec15e81ab835/out/libtau_client-5d59ec15e81ab835.rmeta"],"executable":null,"fresh":false}
{"reason":"compiler-artifact","package_id":"path+file:///work/rust/host-utils#0.1.0","target":{"kind":["lib"],"name":"host_utils"},"profile":{"opt_level":"0","test":false},"filenames":["/work/rust/tau-app/target/release/build/host-utils/4e4aa00dfda94937/out/libhost_utils-4e4aa00dfda94937.rlib","/work/rust/tau-app/target/release/build/host-utils/4e4aa00dfda94937/out/libhost_utils-4e4aa00dfda94937.rmeta"],"executable":null,"fresh":false}
{"reason":"compiler-artifact","package_id":"path+file:///work/rust/tau-app#0.1.0","target":{"kind":["custom-build"],"name":"build-script-build"},"profile":{"opt_level":"0","test":false},"filenames":["/work/rust/tau-app/target/release/build/tau-app/423bd9c520f4ae27/out/build_script_build"],"executable":null,"fresh":false}
{"reason":"build-script-executed","package_id":"path+file:///work/rust/tau-app#0.1.0","linked_libs":[],"linked_paths":[],"cfgs":[],"env":[],"out_dir":"/work/rust/tau-app/target/aarch64-apple-darwin/release/build/tau-app/5706ab0a5b51dd58/out"}
{"reason":"compiler-artifact","package_id":"path+file:///work/rust/tau-app#0.1.0","target":{"kind":["bin"],"name":"tau-app"},"profile":{"opt_level":"3","test":false},"filenames":["/work/rust/tau-app/target/aarch64-apple-darwin/release/tau-app"],"executable":"/work/rust/tau-app/target/aarch64-apple-darwin/release/tau-app","fresh":false}
{"reason":"build-finished","success":true}`

	cargoDebug = `{"reason":"compiler-artifact","package_id":"path+file:///work/rust/tau-client#0.1.0","target":{"kind":["lib"],"name":"tau_client"},"profile":{"opt_level":"0","test":false},"filenames":["/work/rust/tau-app/target/aarch64-apple-darwin/debug/build/tau-client/ec5c275cbc7d8193/out/libtau_client-ec5c275cbc7d8193.rlib","/work/rust/tau-app/target/aarch64-apple-darwin/debug/build/tau-client/ec5c275cbc7d8193/out/libtau_client-ec5c275cbc7d8193.rmeta"],"executable":null,"fresh":false}
{"reason":"compiler-artifact","package_id":"path+file:///work/rust/host-utils#0.1.0","target":{"kind":["lib"],"name":"host_utils"},"profile":{"opt_level":"0","test":false},"filenames":["/work/rust/tau-app/target/debug/build/host-utils/2b85f5e5dc521288/out/libhost_utils-2b85f5e5dc521288.rlib","/work/rust/tau-app/target/debug/build/host-utils/2b85f5e5dc521288/out/libhost_utils-2b85f5e5dc521288.rmeta"],"executable":null,"fresh":false}
{"reason":"compiler-artifact","package_id":"path+file:///work/rust/tau-app#0.1.0","target":{"kind":["custom-build"],"name":"build-script-build"},"profile":{"opt_level":"0","test":false},"filenames":["/work/rust/tau-app/target/debug/build/tau-app/20d9e48cc285727a/out/build_script_build"],"executable":null,"fresh":false}
{"reason":"build-script-executed","package_id":"path+file:///work/rust/tau-app#0.1.0","linked_libs":[],"linked_paths":[],"cfgs":[],"env":[],"out_dir":"/work/rust/tau-app/target/aarch64-apple-darwin/debug/build/tau-app/92579ee11c2f94c3/out"}
{"reason":"compiler-artifact","package_id":"path+file:///work/rust/tau-app#0.1.0","target":{"kind":["bin"],"name":"tau-app"},"profile":{"opt_level":"0","test":false},"filenames":["/work/rust/tau-app/target/aarch64-apple-darwin/debug/tau-app"],"executable":"/work/rust/tau-app/target/aarch64-apple-darwin/debug/tau-app","fresh":false}
{"reason":"build-finished","success":true}`

	cargoEdit = `{"reason":"compiler-artifact","package_id":"path+file:///work/rust/host-utils#0.1.0","target":{"kind":["lib"],"name":"host_utils"},"profile":{"opt_level":"0","test":false},"filenames":["/work/rust/tau-app/target/release/build/host-utils/4e4aa00dfda94937/out/libhost_utils-4e4aa00dfda94937.rlib","/work/rust/tau-app/target/release/build/host-utils/4e4aa00dfda94937/out/libhost_utils-4e4aa00dfda94937.rmeta"],"executable":null,"fresh":true}
{"reason":"compiler-artifact","package_id":"path+file:///work/rust/tau-app#0.1.0","target":{"kind":["custom-build"],"name":"build-script-build"},"profile":{"opt_level":"0","test":false},"filenames":["/work/rust/tau-app/target/release/build/tau-app/423bd9c520f4ae27/out/build_script_build"],"executable":null,"fresh":true}
{"reason":"compiler-artifact","package_id":"path+file:///work/rust/tau-client#0.1.0","target":{"kind":["lib"],"name":"tau_client"},"profile":{"opt_level":"3","test":false},"filenames":["/work/rust/tau-app/target/aarch64-apple-darwin/release/build/tau-client/5d59ec15e81ab835/out/libtau_client-5d59ec15e81ab835.rlib","/work/rust/tau-app/target/aarch64-apple-darwin/release/build/tau-client/5d59ec15e81ab835/out/libtau_client-5d59ec15e81ab835.rmeta"],"executable":null,"fresh":true}
{"reason":"build-script-executed","package_id":"path+file:///work/rust/tau-app#0.1.0","linked_libs":[],"linked_paths":[],"cfgs":[],"env":[],"out_dir":"/work/rust/tau-app/target/aarch64-apple-darwin/release/build/tau-app/5706ab0a5b51dd58/out"}
{"reason":"compiler-artifact","package_id":"path+file:///work/rust/tau-app#0.1.0","target":{"kind":["bin"],"name":"tau-app"},"profile":{"opt_level":"3","test":false},"filenames":["/work/rust/tau-app/target/aarch64-apple-darwin/release/tau-app"],"executable":"/work/rust/tau-app/target/aarch64-apple-darwin/release/tau-app","fresh":false}
{"reason":"build-finished","success":true}`

	cargoNoop = `{"reason":"compiler-artifact","package_id":"path+file:///work/rust/host-utils#0.1.0","target":{"kind":["lib"],"name":"host_utils"},"profile":{"opt_level":"0","test":false},"filenames":["/work/rust/tau-app/target/release/build/host-utils/4e4aa00dfda94937/out/libhost_utils-4e4aa00dfda94937.rlib","/work/rust/tau-app/target/release/build/host-utils/4e4aa00dfda94937/out/libhost_utils-4e4aa00dfda94937.rmeta"],"executable":null,"fresh":true}
{"reason":"compiler-artifact","package_id":"path+file:///work/rust/tau-app#0.1.0","target":{"kind":["custom-build"],"name":"build-script-build"},"profile":{"opt_level":"0","test":false},"filenames":["/work/rust/tau-app/target/release/build/tau-app/423bd9c520f4ae27/out/build_script_build"],"executable":null,"fresh":true}
{"reason":"build-script-executed","package_id":"path+file:///work/rust/tau-app#0.1.0","linked_libs":[],"linked_paths":[],"cfgs":[],"env":[],"out_dir":"/work/rust/tau-app/target/aarch64-apple-darwin/release/build/tau-app/5706ab0a5b51dd58/out"}
{"reason":"compiler-artifact","package_id":"path+file:///work/rust/tau-client#0.1.0","target":{"kind":["lib"],"name":"tau_client"},"profile":{"opt_level":"3","test":false},"filenames":["/work/rust/tau-app/target/aarch64-apple-darwin/release/build/tau-client/5d59ec15e81ab835/out/libtau_client-5d59ec15e81ab835.rlib","/work/rust/tau-app/target/aarch64-apple-darwin/release/build/tau-client/5d59ec15e81ab835/out/libtau_client-5d59ec15e81ab835.rmeta"],"executable":null,"fresh":true}
{"reason":"compiler-artifact","package_id":"path+file:///work/rust/tau-app#0.1.0","target":{"kind":["bin"],"name":"tau-app"},"profile":{"opt_level":"3","test":false},"filenames":["/work/rust/tau-app/target/aarch64-apple-darwin/release/tau-app"],"executable":"/work/rust/tau-app/target/aarch64-apple-darwin/release/tau-app","fresh":true}
{"reason":"build-finished","success":true}`

	cargoTest = `test result: ok. 1 passed; 0 failed; 0 ignored; 0 measured; 0 filtered out; finished in 0.00s
test result: ok. 0 passed; 0 failed; 0 ignored; 0 measured; 0 filtered out; finished in 0.00s`

	cargoFailed = `test result: FAILED. 0 passed; 1 failed; 0 ignored; 0 measured; 0 filtered out; finished in 0.00s`

	nixBuiltJSON = `[{"drvPath":"/nix/store/5zf0p34gs15kf6ns0ap18lys1gd2hpw8-report-nix-fixture.46S6t1.drv","outputs":{"out":"/nix/store/d5qml4kp1vivp3nq1lj7mwphg8b26bf4-report-nix-fixture.46S6t1"}}]`

	nixCachedJSON = `[{"drvPath":"/nix/store/5zf0p34gs15kf6ns0ap18lys1gd2hpw8-report-nix-fixture.46S6t1.drv","outputs":{"out":"/nix/store/d5qml4kp1vivp3nq1lj7mwphg8b26bf4-report-nix-fixture.46S6t1"}}]`

	nixBuiltLog = `@nix {"action":"start","fields":["/nix/store/5zf0p34gs15kf6ns0ap18lys1gd2hpw8-report-nix-fixture.46S6t1.drv","",1,1],"id":415323337523211,"level":3,"parent":415323337523208,"sid":"01a269be-c8ab-7128-8035-49bbee833cb7","text":"building '/nix/store/5zf0p34gs15kf6ns0ap18lys1gd2hpw8-report-nix-fixture.46S6t1.drv'","type":105}
@nix {"action":"stop","id":415323337523211,"sid":"01a269be-c8ab-7128-8035-49bbee833cb7"}`

	nixCachedLog = `@nix {"action":"result","fields":[0,0,0,0],"id":415409236869122,"sid":"01a269be-cdf5-7013-8037-bbcfdf6abd28","type":105}
@nix {"action":"result","fields":[0,0,0,0],"id":415409236869123,"sid":"01a269be-cdf5-7013-8037-bbcfdf6abd28","type":105}`
)
