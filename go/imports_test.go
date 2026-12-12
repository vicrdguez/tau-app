package tau_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const (
	goTree         = "tau/go"
	internalTree   = goTree + "/internal"
	appPackage     = internalTree + "/app"
	clientPackage  = internalTree + "/client"
	contentPackage = internalTree + "/content"
	editPackage    = internalTree + "/edit"
	keysPackage    = internalTree + "/keys"
	localPackage   = internalTree + "/local"
	commandPackage = goTree + "/cmd/tau-go"
	reportPackage  = "tau/tools/build-report"
	mygoPackage    = "github.com/egoist/mygo"
	markdownParser = mygoPackage + "/ui/markdown/parser"
	automation     = mygoPackage + "/plugins/automation"
	tomlPackage    = "github.com/BurntSushi/toml"
	sketchPackage  = "tuios.dev/sketch"
)

type listedPackage struct {
	ImportPath, Dir, Export                  string
	Standard                                 bool
	Module                                   *struct{ Main bool }
	GoFiles, CgoFiles, CompiledGoFiles       []string
	TestGoFiles, XTestGoFiles                []string
	Imports, TestImports, XTestImports, Deps []string
}

func TestStructure(t *testing.T) {
	final := os.Getenv("TAU_FINAL") == "1"
	packages := listPackages(t)
	t.Run("imports", func(t *testing.T) { checkImports(t, packages, final) })
	t.Run("readback", func(t *testing.T) { checkReadback(t, packages) })
	t.Run("catalogue", func(t *testing.T) { checkCatalogue(t, packages, final) })
}

func listPackages(t *testing.T) map[string]listedPackage {
	t.Helper()
	// The test cache cannot see what the go list subprocess reads. Track the
	// same source roots in-process, not target/ or the prototype's vendor tree.
	const reportDir = "tools/build-report"
	roots := []string{"."}
	patterns := []string{"./go/...", "./design", markdownParser}
	if _, err := os.Stat("../" + reportDir); err == nil {
		roots = append(roots, "../"+reportDir)
		patterns = append(patterns, "./"+reportDir+"/...")
	} else if !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	for _, root := range roots {
		if err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err == nil && path != root && d.IsDir() &&
				(strings.HasPrefix(d.Name(), ".") || strings.HasPrefix(d.Name(), "_") || d.Name() == "testdata" || d.Name() == "vendor") {
				return filepath.SkipDir // not packages matched by go list's ...
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.ReadDir("../design"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"../go.mod", "../go.sum"} {
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"GOENV", "GOWORK", "GOFLAGS", "GOTOOLCHAIN", "GOOS", "GOARCH", "GOEXPERIMENT", "CGO_ENABLED"} {
		_ = os.Getenv(name) // also record build selection in the test cache
	}

	// Include the pinned parser even before content lands. Export data from the
	// same graph lets the source check distinguish actual client methods.
	args := append([]string{"list", "-deps", "-compiled", "-export", "-json"}, patterns...)
	cmd := exec.CommandContext(t.Context(), filepath.Join(runtime.GOROOT(), "bin", "go"), args...)
	cmd.Dir = ".."
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			t.Fatalf("go list: %v\n%s", err, exit.Stderr)
		}
		t.Fatal(err)
	}

	packages := map[string]listedPackage{}
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var pkg listedPackage
		err := dec.Decode(&pkg)
		if err == io.EOF {
			return packages
		}
		if err != nil {
			t.Fatalf("decode go list: %v", err)
		}
		packages[pkg.ImportPath] = pkg
	}
}

func inTree(path, root string) bool {
	return path == root || strings.HasPrefix(path, root+"/")
}

func checkImports(t *testing.T, packages map[string]listedPackage, final bool) {
	t.Helper()
	if final {
		for _, path := range []string{clientPackage, contentPackage, editPackage, keysPackage, localPackage, appPackage, commandPackage, reportPackage} {
			if len(packages[path].CompiledGoFiles) == 0 {
				t.Errorf("required package has no production Go files: %s", path)
			}
		}
	}

	parser, ok := packages[markdownParser]
	if !ok {
		t.Fatalf("go list did not report the pinned parser: %s", markdownParser)
	}
	for _, dep := range parser.Deps {
		if !packages[dep].Standard {
			t.Errorf("%s depends on non-standard package %s", markdownParser, dep)
		}
	}

	for _, path := range slices.Sorted(maps.Keys(packages)) {
		pkg := packages[path]
		if pkg.Module == nil || !pkg.Module.Main {
			continue
		}
		app, command := path == appPackage, path == commandPackage
		content := inTree(path, contentPackage)
		for _, dep := range slices.Concat(pkg.Imports, pkg.TestImports, pkg.XTestImports) {
			switch {
			case inTree(dep, appPackage) && !command && !(app && dep == path):
				// An external app_test may exercise its own package.
				t.Errorf("%s imports %s; only %s may import app", path, dep, commandPackage)
			case inTree(dep, sketchPackage) && !app:
				t.Errorf("%s imports %s; only app may import sketch", path, dep)
			case dep == automation:
				if !command {
					t.Errorf("%s imports %s; only %s may import the automation plugin", path, dep, commandPackage)
				}
			case inTree(dep, mygoPackage):
				if !app && !(content && dep == markdownParser) && !(command && dep == mygoPackage) {
					t.Errorf("%s imports %s; mygo is reserved for app, cmd's window, and content's parser", path, dep)
				}
			}
		}
		if command && slices.Contains(pkg.Imports, automation) {
			checkAutomation(t, pkg)
		}

		if inTree(path, reportPackage) {
			deps := slices.Concat(pkg.Deps, pkg.TestImports, pkg.XTestImports)
			if bad := slices.IndexFunc(deps, func(dep string) bool { return inTree(dep, goTree) }); bad >= 0 {
				t.Errorf("%s depends on %s; build-report measures the app via commands only", path, deps[bad])
			}
		}

		// The pure packages' allowlist applies to production, not test fixtures
		// such as the shared tau/design embeds.
		var allowed []string
		tomlDeps := []string{tomlPackage, tomlPackage + "/internal"}
		switch {
		case inTree(path, clientPackage):
			allowed = []string{localPackage}
			if !slices.Contains(pkg.Imports, tomlPackage) {
				allowed = append(allowed, tomlDeps...) // through local only
			}
		case inTree(path, localPackage), inTree(path, keysPackage):
			allowed = tomlDeps
		case content:
			allowed = []string{markdownParser}
		case inTree(path, editPackage):
			// Standard library only.
		default:
			continue
		}
		for _, dep := range pkg.Deps {
			if !packages[dep].Standard && !slices.Contains(allowed, dep) {
				t.Errorf("%s depends on %s; not allowed in this pure package", path, dep)
			}
		}
	}
}

func checkAutomation(t *testing.T, pkg listedPackage) {
	t.Helper()
	fset := token.NewFileSet()
	for _, name := range slices.Concat(pkg.GoFiles, pkg.CgoFiles) {
		file, err := parser.ParseFile(fset, filepath.Join(pkg.Dir, name), nil, parser.ImportsOnly|parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		tagged := false
		for _, group := range file.Comments {
			for _, comment := range group.List {
				if comment.End() < file.Package && comment.Text == "//go:build e2e" {
					tagged = true
				}
			}
		}
		for _, imp := range file.Imports {
			dep, _ := strconv.Unquote(imp.Path.Value)
			if dep == automation && !(name == "automation_e2e.go" && tagged) {
				t.Errorf("%s imports %s; %s: only automation_e2e.go with //go:build e2e may import it", pkg.ImportPath, dep, fset.Position(imp.Pos()))
			}
		}
	}
}
