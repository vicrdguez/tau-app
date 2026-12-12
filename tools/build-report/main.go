// build-report measures a committed tau-app revision. --lines instead counts
// the current checkout, including local edits, without using build tools.
package main

import (
	"bytes"
	"context"
	"debug/macho"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

func main() {
	lines := flag.Bool("lines", false, "count source lines in the current checkout; do not build")
	final := flag.Bool("final", false, "require final parity checks and complete evidence before publishing under reports/build")
	flag.Parse()
	if flag.NArg() != 0 || (*lines && *final) {
		flag.Usage()
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *lines, *final); err != nil {
		fmt.Fprintln(os.Stderr, "build-report:", err)
		stop()
		os.Exit(1)
	}
}

func run(ctx context.Context, lines, final bool) error {
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	// Even --lines works without git (e.g. a source archive).
	if lines {
		for dir := cwd; ; dir = filepath.Dir(dir) {
			if _, err := os.Stat(filepath.Join(dir, "Cargo.toml")); err == nil {
				if _, err := os.Stat(filepath.Join(dir, "crates", "tau-app", "Cargo.toml")); err == nil {
					loc, err := countLines(dir)
					if err != nil {
						return err
					}
					for _, row := range lineRows(loc) {
						fmt.Printf("%s\t%s\t%d app\t%d test\n", row.Language, row.Unit, row.Code, row.Tests)
					}
					fmt.Printf("Rust: %d reached files\n", loc.RustFiles)
					for _, file := range loc.UnreachedRust {
						fmt.Println("Unreached Rust:", file)
					}
					return nil
				}
			}
			if dir == filepath.Dir(dir) {
				return fmt.Errorf("run inside a tau-app checkout")
			}
		}
	}
	return benchmark(ctx, cwd, final)
}

// Commands are created only here. The timer's -o keeps even very noisy command
// stderr independent of the timer. A process group lets cancellation stop the
// compiler children as well as the command (or timer) that launched them.
func execute(ctx context.Context, dir string, env map[string]string, argv []string) (string, string, error) {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Env = make([]string, 0, len(env))
	for _, key := range sortedKeys(env) {
		cmd.Env = append(cmd.Env, key+"="+env[key])
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

func output(ctx context.Context, dir string, env map[string]string, argv ...string) (string, error) {
	stdout, stderr, err := execute(ctx, dir, env, argv)
	if err != nil {
		return "", fmt.Errorf("%q: %w\n%s", argv, err, strings.TrimSpace(stdout+"\n"+stderr))
	}
	return stdout, nil
}

func (r *runner) timed(s Sample) Sample {
	timer := filepath.Join(r.tmp, "wall.txt")
	args := append([]string{"/usr/bin/time", "-p", "-o", timer}, s.Command...)
	s.Wall = -1
	if err := os.Remove(timer); err != nil && !os.IsNotExist(err) {
		s.ExitCode, s.Stderr = -1, err.Error()
		return s
	}
	var err error
	s.Stdout, s.Stderr, err = execute(r.ctx, s.Dir, envWith(r.env, s.Env), args)
	if err != nil {
		s.ExitCode = -1
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			s.ExitCode = exit.ExitCode()
		} else {
			s.Stderr += err.Error() + "\n"
		}
	}
	if data, err := os.ReadFile(timer); err == nil {
		s.Wall = wallDuration(string(data))
	}
	return s
}

type runner struct {
	ctx                     context.Context
	root, tmp, rev          string
	git, goTool, cargo, nix string
	target, goToolDir       string
	env                     map[string]string
	profiles                GoProfiles
}

type side struct {
	lang     Language
	dir      string
	cargo    cargoGraph
	goGraphs map[Case]goGraph // source selection differs between release and debug
	bundle   nixOutput
}

const cachePolicy = "Detached worktrees at the same commit; no checkout edits. " +
	"cargo fetch --locked and go mod download fill private shared source caches before timing. Native builds and tests run offline, with fresh exclusive Cargo target/Go build caches for release, debug and tests. " +
	"The clean debug build primes the no-op and then the one-line Home UI edit. Go tests use -count=1; Rust excludes a_real_server and Go excludes e2e tags and the report tool from timed tests. " +
	"Alternating language order each round; wall time from /usr/bin/time -p -o (separate from command logs). " +
	"Nix realizes each bundle and all inputs first, then times offline local --rebuild of only the bundle derivation. " + baseline

func benchmark(ctx context.Context, cwd string, final bool) (err error) {
	// /tmp is local and short (macOS test sockets have limited path length).
	tmp, err := os.MkdirTemp("/tmp", "tau-build-report-")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(tmp)) }()
	canonical, err := filepath.EvalSymlinks(tmp)
	if err != nil {
		return err
	}
	jobs := runtime.NumCPU()
	r := runner{ctx: ctx, tmp: canonical, env: buildEnvironment(canonical, jobs), profiles: GoProfiles{
		Release: []string{"-trimpath", "-tags=mygo_noinspector", goStrippedLinkerPrefix + "-X github.com/egoist/mygo.production=1"},
		Debug:   []string{"-gcflags=all=-N -l"},
	}}
	for _, k := range []string{"HOME", "TMPDIR"} {
		if err := os.Mkdir(r.env[k], 0700); err != nil {
			return err
		}
	}
	r.git, err = exec.LookPath("git")
	if err != nil {
		return err
	}
	r.root, err = r.gitText(cwd, "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	rev, err := r.gitText(r.root, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return err
	}
	r.rev = rev
	if final {
		if err := r.checkCheckout(rev); err != nil {
			return err
		}
		if _, err := r.gitText(r.root, "cat-file", "-e", rev+":go/cmd/tau-go"); err != nil {
			return fmt.Errorf("refusing --final: %s has no Go app (go/cmd/tau-go)", rev)
		}
	}
	if runtime.GOOS != "darwin" {
		return fmt.Errorf("bundle measurements require macOS (use --lines for counts on this host)")
	}
	host, err := os.Hostname()
	if err != nil {
		return err
	}
	info := ReportInfo{Revision: rev, Host: host, Arch: runtime.GOOS + "/" + runtime.GOARCH,
		Jobs: jobs, CachePolicy: cachePolicy, Toolchains: map[string]string{}, Sizes: map[Language]AppSizes{}}
	in := ReportInput{FinalRequested: final, GoProfiles: r.profiles}
	work := map[Language]*side{}
	for _, lang := range languages {
		s := &side{lang: lang, dir: filepath.Join(r.tmp, strings.ToLower(string(lang)))}
		if err := r.worktree(s.dir, rev); err != nil {
			return err
		}
		defer func() { err = errors.Join(err, r.removeWorktree(s.dir)) }()
		work[lang] = s
	}
	loc, err := countLines(work[Rust].dir)
	if err != nil {
		return err
	}
	info.Lines, info.UnreachedRustFiles = lineRows(loc), loc.UnreachedRust
	if err := r.tools(&info); err != nil {
		return err
	}
	assets, err := r.realize(work[Rust].dir, "assets", "assets")
	if err != nil {
		return err
	}
	r.env["TAU_ASSETS"] = assets.Outputs["out"]
	info.Environment = r.env

	var issues []string
	record := func(err error) {
		if err != nil {
			issues = append(issues, err.Error())
			fmt.Fprintln(os.Stderr, err)
		}
	}
	goSide, rustSide := work[Go], work[Rust]
	goErr := r.prepareGo(goSide)
	if final {
		if goErr != nil {
			return fmt.Errorf("refusing --final: %w", goErr)
		}
		cache, err := r.newCache(Go, "final-check")
		if err != nil {
			return err
		}
		cache["TAU_FINAL"] = "1"
		fmt.Fprintln(os.Stderr, "build-report: checking final parity before timing")
		if _, err := output(ctx, goSide.dir, envWith(r.env, cache), r.goTool, "test", "-count=1", "./..."); err != nil {
			return fmt.Errorf("refusing --final: TAU_FINAL=1 go test ./... failed: %w", err)
		}
		in.FinalChecksPassed = true
	}
	rustErr := r.prepareRust(rustSide)
	record(goErr)
	record(rustErr)
	if final && len(issues) != 0 {
		return fmt.Errorf("refusing --final: could not prepare both source builds")
	}
	if goErr == nil && rustErr == nil {
		g := goSide.goGraphs[CleanRelease]
		info.Dependencies = &DependencyCounts{rustSide.cargo.dependencies, g.modules, g.stdlib}
	}

	for _, lang := range languages {
		s := work[lang]
		attr := "app"
		if lang == Go {
			if goErr != nil {
				continue
			}
			attr = "bundle-go"
		}
		s.bundle, err = r.realize(s.dir, attr, strings.ToLower(string(lang))+"-bundle")
		if err != nil {
			record(err)
			continue
		}
		info.Sizes[lang], err = r.bundleSizes(s)
		record(err)
	}
	if final && len(issues) != 0 {
		return fmt.Errorf("refusing --final: could not prepare bundle inventory")
	}

	for round := 1; round <= minimumSamples; round++ {
		order := languages
		if round%2 == 0 {
			slices.Reverse(order[:])
		}
		debug := map[Language]Sample{}
		for _, c := range []Case{CleanRelease, CleanDebug, NoOp, UIEdit, Tests, Packaging} {
			for _, lang := range order {
				if err := ctx.Err(); err != nil {
					return err
				}
				s := work[lang]
				if (c == Packaging && s.bundle.DrvPath == "") ||
					(c != Packaging && ((lang == Go && goErr != nil) || (lang == Rust && rustErr != nil))) {
					continue
				}
				fmt.Fprintf(os.Stderr, "build-report: round %d/%d %s %s\n", round, minimumSamples, lang, c)
				sample, err := r.sample(s, c, round, debug[lang])
				if err != nil {
					record(fmt.Errorf("%s %s round %d: %w", lang, c, round, err))
				}
				if len(sample.Command) == 0 {
					continue // setup failed before the timed invocation
				}
				proof, invalid := verdict(sample, r.profiles)
				if invalid != "" {
					fmt.Fprintln(os.Stderr, "  excluded:", invalid)
				}
				if c == CleanDebug && proof != "" && err == nil {
					debug[lang] = sample
				}
				if c == CleanRelease && round == 1 && proof != "" && err == nil {
					sizes := info.Sizes[lang]
					sizes.Binaries, err = r.binarySizes(sample)
					sample.BinarySizes = &sizes.Binaries
					info.Sizes[lang] = sizes
					record(err)
				}
				in.Samples = append(in.Samples, sample)
			}
		}
		// Once proof and sizes are read, these caches are not needed by later rounds.
		if err := os.RemoveAll(filepath.Join(r.tmp, fmt.Sprintf("round-%d", round))); err != nil {
			return err
		}
	}
	in.Info = info
	report := assess(in)
	if len(issues) != 0 {
		report.Final = false
		report.PartialReasons = append(report.PartialReasons, issues...)
	}
	if final {
		if err := r.checkCheckout(rev); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Keep excluded samples for diagnosis without publishing a partial run
	// to reports/build, even when the operator asked for --final.
	var finalErr error
	if final {
		finalErr = finalOutputAllowed(report)
		if finalErr != nil && report.Final {
			report.Final = false
			report.PartialReasons = append(report.PartialReasons, finalErr.Error())
		}
	}
	dir, err := saveReport(r.root, final && finalErr == nil, report)
	if err != nil {
		return errors.Join(finalErr, err)
	}
	fmt.Println(filepath.Join(dir, "report.md"))
	return finalErr
}

func (r *runner) gitText(dir string, args ...string) (string, error) {
	out, err := output(r.ctx, dir, r.env, append([]string{r.git, "-c", "core.hooksPath=/dev/null"}, args...)...)
	return strings.TrimSpace(out), err
}

func (r *runner) checkCheckout(rev string) error {
	status, err := r.gitText(r.root, "status", "--porcelain=v1", "--untracked-files=all", "--ignore-submodules=none")
	if err != nil {
		return err
	}
	if status != "" {
		return fmt.Errorf("refusing --final: checkout has tracked or untracked changes")
	}
	head, err := r.gitText(r.root, "rev-parse", "--verify", "HEAD^{commit}")
	if err == nil && head != rev {
		return fmt.Errorf("refusing --final: HEAD changed from %s to %s", rev, head)
	}
	return err
}

func (r *runner) worktree(dir, rev string) error {
	_, err := r.gitText(r.root, "worktree", "add", "--quiet", "--detach", dir, rev)
	return err
}

func (r *runner) removeWorktree(dir string) error {
	_, err := output(context.WithoutCancel(r.ctx), r.root, r.env, r.git, "worktree", "remove", "--force", dir)
	return err
}

func (r *runner) tools(info *ReportInfo) error {
	// The Nix wrapper may supply an SDK and libiconv. These are path inputs,
	// not arbitrary flags or tool overrides from the invoking shell.
	for _, k := range []string{"SDKROOT", "DEVELOPER_DIR", "LIBRARY_PATH"} {
		if v := os.Getenv(k); strings.HasPrefix(v, "/nix/store/") {
			if st, err := os.Stat(v); err == nil && st.IsDir() {
				r.env[k] = v
			}
		}
	}
	for _, t := range []struct {
		name string
		path *string
		args []string
	}{
		{"git", &r.git, []string{"--version"}}, {"go", &r.goTool, []string{"version"}},
		{"cargo", &r.cargo, []string{"--version"}}, {"nix", &r.nix, []string{"--version"}},
		{"rustc", nil, []string{"-vV"}}, {"sw_vers", nil, nil}, {"clang", nil, []string{"--version"}},
	} {
		path, err := exec.LookPath(t.name)
		if err != nil {
			return err
		}
		if t.path != nil {
			*t.path = path
		}
		if t.name == "rustc" {
			r.env["RUSTC"] = path
		}
		v, err := output(r.ctx, r.tmp, r.env, append([]string{path}, t.args...)...)
		if err != nil {
			return err
		}
		info.Toolchains[t.name] = path + ": " + strings.TrimSpace(v)
		if t.name == "rustc" {
			for line := range strings.SplitSeq(v, "\n") {
				if triple, ok := strings.CutPrefix(line, "host: "); ok {
					r.target = triple
				}
			}
		}
	}
	if r.target == "" {
		return fmt.Errorf("rustc did not report a native host triple")
	}
	v, err := output(r.ctx, r.tmp, r.env, r.goTool, "env", "GOTOOLDIR")
	r.goToolDir = strings.TrimSpace(v)
	return err
}

func (r *runner) prepareRust(s *side) error {
	if _, err := output(r.ctx, s.dir, envWith(r.env, map[string]string{"CARGO_NET_OFFLINE": "false"}), r.cargo, "fetch", "--locked"); err != nil {
		return err
	}
	meta, err := output(r.ctx, s.dir, r.env, r.cargo, "metadata", "--locked", "--offline", "--format-version", "1", "--filter-platform", r.target)
	if err != nil {
		return err
	}
	tree, err := output(r.ctx, s.dir, r.env, r.cargo, "tree", "--locked", "--offline", "--target", r.target,
		"-p", rustApp, "--edges", "normal,build", "--prefix", "indent", "--charset", "ascii", "--no-dedupe")
	if err != nil {
		return err
	}
	s.cargo, err = resolveCargo(meta, tree)
	return err
}

func (r *runner) prepareGo(s *side) error {
	if _, err := os.Stat(filepath.Join(s.dir, "go/cmd/tau-go")); err != nil {
		return fmt.Errorf("Go app not present at this revision: %w", err)
	}
	cache, err := r.newCache(Go, "go-setup")
	if err != nil {
		return err
	}
	env := envWith(r.env, cache)
	prefetch := envWith(env, map[string]string{"GOPROXY": "https://proxy.golang.org", "GOSUMDB": "sum.golang.org"})
	if _, err := output(r.ctx, s.dir, prefetch, r.goTool, "mod", "download"); err != nil {
		return err
	}
	s.goGraphs = make(map[Case]goGraph)
	for _, c := range []Case{CleanRelease, CleanDebug} {
		args := append([]string{r.goTool, "list", "-deps", "-json"}, r.goFlags(c)...)
		data, err := output(r.ctx, s.dir, env, append(args, goApp)...)
		if err != nil {
			return err
		}
		g, err := resolveGo(data, goApp, goUI)
		if err != nil {
			return err
		}
		s.goGraphs[c] = g
	}
	return nil
}

func (r *runner) goFlags(c Case) []string {
	if c == CleanRelease {
		return r.profiles.Release
	}
	return r.profiles.Debug
}

func (r *runner) newCache(lang Language, name string) (map[string]string, error) {
	key := "CARGO_TARGET_DIR"
	if lang == Go {
		key = "GOCACHE"
	}
	dir := filepath.Join(r.tmp, name)
	if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
		return nil, err
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		return nil, err
	}
	return map[string]string{key: dir}, nil
}

func (r *runner) sample(s *side, c Case, round int, primer Sample) (res Sample, err error) {
	res = Sample{Language: s.lang, Case: c, Round: round, Dir: s.dir}
	if c == Packaging {
		res.PackageDrv = s.bundle.DrvPath
		res.Command = r.nixArgs("build", "--offline", "--option", "builders", "", "--rebuild", "--json", "--log-format", "internal-json",
			"--no-link", res.PackageDrv+"^out")
		return r.timed(res), nil
	}
	if c == UIEdit || c == NoOp {
		if len(primer.Command) == 0 {
			return res, fmt.Errorf("no proven clean debug primer")
		}
		res.Env, res.Build = primer.Env, primer.Build
	} else {
		name := filepath.Join(fmt.Sprintf("round-%d", round), string(s.lang)+"-"+outputSlug.ReplaceAllString(string(c), "-"))
		res.Env, err = r.newCache(s.lang, name)
		if err != nil {
			return res, err
		}
	}
	if c == Tests {
		if s.lang == Go {
			res.Command = []string{r.goTool, "test", "-json", "-count=1", "./go/...", "./design"}
		} else {
			res.Command = []string{r.cargo, "test", "--workspace", "--target", r.target, "--locked", "--offline", "--", "--skip", "a_real_server", "--exact"}
		}
		return r.timed(res), nil
	}
	b := &res.Build
	var argv []string
	if s.lang == Go {
		b.Binary, b.AppPackage, b.GoToolDir = filepath.Join(res.Env["GOCACHE"], "tau-go"), goApp, r.goToolDir
		from := CleanDebug
		if c == CleanRelease {
			from = c
		}
		g := s.goGraphs[from]
		b.TargetPackages, b.EditPackages = g.target, g.edit
		argv = append([]string{r.goTool, "build", "-x"}, r.goFlags(c)...)
		argv = append(argv, "-o", b.Binary, goApp)
	} else {
		*b = BuildEvidence{AppPackage: s.cargo.app, CargoTarget: r.target, CargoTargetDir: res.Env["CARGO_TARGET_DIR"],
			TargetPackages: s.cargo.target, HostPackages: s.cargo.host}
		argv = []string{r.cargo, "build", "--locked", "--offline", "-p", rustApp, "--bin", rustApp,
			"--target", r.target, "--message-format=json"}
		profile := "debug"
		if c == CleanRelease {
			profile = "release"
			argv = append(argv, "--release")
		}
		b.Binary = filepath.Join(b.CargoTargetDir, r.target, profile, rustApp)
	}
	var prev []string
	b.BeforeHash, prev, err = binaryFacts(b.Binary, c == UIEdit)
	if err != nil {
		return res, err
	}
	if c == UIEdit {
		if len(prev) > 1 {
			return res, fmt.Errorf("debug primer contains multiple edit nonces")
		}
		if len(prev) == 1 {
			res.Edit.PreviousNonce = prev[0]
		}
		file := "crates/tau-app/src/screens/home.rs"
		if s.lang == Go {
			file = "go/internal/app/home.go"
		}
		path := filepath.Join(s.dir, file)
		src, err := os.ReadFile(path)
		if err != nil {
			return res, err
		}
		edited, nonce, err := changedHomeLiteral(src, s.lang)
		if err != nil {
			return res, err
		}
		res.Edit.Nonce = nonce
		defer func() { err = errors.Join(err, os.WriteFile(path, src, 0644)) }()
		if err := os.WriteFile(path, edited, 0644); err != nil {
			return res, err
		}
	}
	res.Command = argv
	res = r.timed(res)
	res.Build.AfterHash, res.Edit.FoundNonces, err = binaryFacts(res.Build.Binary, c == UIEdit)
	return res, err
}

const (
	stripTool              = "/usr/bin/strip"
	goLinkStripFlags       = "-s -w"
	goStrippedLinkerPrefix = "-ldflags=" + goLinkStripFlags + " "
)

func commonStripCommand(input, output string) []string {
	// With no symbol-selection flags, macOS strip uses its executable default.
	return []string{stripTool, "-o", output, input}
}

func (r *runner) binarySizes(release Sample) (sizes BinarySizes, err error) {
	var failures []error
	measure := func(method, path string, argv []string, generate bool) BinarySize {
		m := BinarySize{Method: method, Output: path, Command: argv}
		if err := r.readBinarySize(release, &m, generate); err != nil {
			m.Error = err.Error()
			failures = append(failures, fmt.Errorf("%s %s: %w", release.Language, method, err))
		}
		return m
	}
	binary := release.Build.Binary
	if release.Language == Rust {
		sizes.Unstripped = measure("Unstripped Rust release", binary, release.Command, false)
	} else {
		sizes.OriginalStripped = measure("Go linker strip ("+goLinkStripFlags+")", binary, release.Command, false)
	}
	if len(failures) != 0 {
		return sizes, errors.Join(failures...)
	}

	// Use a fresh output directory outside the release cache. Never strip in place.
	dir, err := os.MkdirTemp(r.tmp, "binary-sizes-")
	if err != nil {
		return sizes, err
	}
	if release.Language == Rust {
		debugStripped := filepath.Join(dir, "debug-stripped")
		sizes.OriginalStripped = measure("Rust debug-info strip", debugStripped, []string{stripTool, "-S", "-o", debugStripped, binary}, true)
	} else {
		unstripped := filepath.Join(dir, "unstripped")
		argv := slices.Clone(release.Command)
		out := slices.Index(argv, "-o") + 1
		ldflags := slices.IndexFunc(argv, func(arg string) bool { return strings.HasPrefix(arg, goStrippedLinkerPrefix) })
		if ldflags < 0 || out == 0 || out == len(argv) || argv[out] != binary {
			return sizes, fmt.Errorf("cannot derive unstripped Go release command from %q", argv)
		}
		argv[out] = unstripped
		argv[ldflags] = "-ldflags=" + strings.TrimPrefix(argv[ldflags], goStrippedLinkerPrefix)
		sizes.Unstripped = measure("Go release without "+goLinkStripFlags, unstripped, argv, true)
	}
	if sizes.Unstripped.valid() {
		full := filepath.Join(dir, "common-stripped")
		sizes.CommonStripped = measure("Common macOS strip", full, commonStripCommand(sizes.Unstripped.Output, full), true)
	}
	return sizes, errors.Join(failures...)
}

func (r *runner) readBinarySize(release Sample, m *BinarySize, generate bool) error {
	if generate {
		if _, err := output(r.ctx, release.Dir, envWith(r.env, release.Env), m.Command...); err != nil {
			return err
		}
	}
	info, err := os.Lstat(m.Output)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 {
		return fmt.Errorf("expected a nonempty regular binary at %s", m.Output)
	}
	// Some Darwin strip versions accept non-Mach-O input and still exit
	// successfully. Count only native executables, not arbitrary output files.
	f, err := macho.Open(m.Output)
	if err != nil {
		return fmt.Errorf("invalid Mach-O binary at %s: %w", m.Output, err)
	}
	defer f.Close()
	if f.Type != macho.TypeExec {
		return fmt.Errorf("expected a Mach-O executable at %s", m.Output)
	}
	m.Bytes = info.Size()
	return nil
}

type nixOutput struct {
	DrvPath string
	Outputs map[string]string
}

func (r *runner) nixArgs(command string, args ...string) []string {
	return append([]string{r.nix, command, "--extra-experimental-features", "nix-command flakes", "--option", "accept-flake-config", "false"}, args...)
}

func (r *runner) realize(dir, attr, link string) (nixOutput, error) {
	ref := "git+file://" + dir + "?rev=" + r.rev + "#" + attr
	out, err := output(r.ctx, dir, r.env, r.nixArgs("build", "--no-update-lock-file", "--json", "-o", filepath.Join(r.tmp, link), ref)...)
	if err != nil {
		return nixOutput{}, err
	}
	var results []nixOutput
	if err := json.Unmarshal([]byte(out), &results); err != nil || len(results) != 1 ||
		!filepath.IsAbs(results[0].Outputs["out"]) || !strings.HasSuffix(results[0].DrvPath, ".drv") {
		return nixOutput{}, fmt.Errorf("missing Nix store output for %s", attr)
	}
	return results[0], nil
}

func (r *runner) bundleSizes(s *side) (sizes AppSizes, err error) {
	out := s.bundle.Outputs["out"]
	bundle := "tau.app"
	if s.lang == Go {
		bundle = "tau Go.app"
	}
	app := filepath.Join(out, "Applications", bundle)
	du, err := output(r.ctx, s.dir, r.env, "/usr/bin/du", "-sk", app)
	if err != nil {
		return sizes, err
	}
	kb, _, _ := strings.Cut(du, "\t")
	n, err := strconv.ParseInt(strings.TrimSpace(kb), 10, 64)
	if err != nil {
		return sizes, err
	}
	sizes.Bundle = n * 1024
	paths, err := output(r.ctx, s.dir, r.env, r.nixArgs("path-info", "--offline", "-S", "--json", out)...)
	if err != nil {
		return sizes, err
	}
	var closure map[string]struct{ ClosureSize int64 }
	if err := json.Unmarshal([]byte(paths), &closure); err != nil {
		return sizes, err
	}
	sizes.Closure = closure[out].ClosureSize
	if sizes.Closure <= 0 {
		return sizes, fmt.Errorf("missing Nix closure size for %s", out)
	}
	assets := r.env["TAU_ASSETS"]
	sizes.Fonts, err = assetBytes([]string{filepath.Join(assets, "fonts")}, ".ttf", ".otf")
	if err != nil {
		return sizes, err
	}
	sizes.Icons, err = assetBytes([]string{filepath.Join(assets, "icons"), filepath.Join(app, "Contents", "Resources")}, ".svg", ".png", ".icns")
	return sizes, err
}
