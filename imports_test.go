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
	modulePath     = "tau"
	internalTree   = modulePath + "/internal"
	appPackage     = internalTree + "/app"
	clientPackage  = internalTree + "/client"
	contentPackage = internalTree + "/content"
	editPackage    = internalTree + "/edit"
	keysPackage    = internalTree + "/keys"
	localPackage   = internalTree + "/local"
	commandPackage = modulePath + "/cmd/tau"
	mobilePackage  = modulePath + "/mobile"
	mygoPackage    = "github.com/egoist/mygo"
	markdownView   = mygoPackage + "/ui/markdown"
	markdownParser = markdownView + "/parser"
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
	packages := listPackages(t)
	var production []typedPackage
	loadProduction := func(t *testing.T) []typedPackage {
		t.Helper()
		if production == nil {
			production = typeCheckProduction(t, packages)
		}
		return production
	}
	t.Run("imports", func(t *testing.T) { checkImports(t, packages) })
	t.Run("readback", func(t *testing.T) { checkReadback(t, loadProduction(t)) })
	t.Run("session", func(t *testing.T) { checkSessionModel(t, loadProduction(t)) })
	t.Run("documents", func(t *testing.T) { checkDocumentWriters(t, loadProduction(t)) })
	t.Run("catalogue", func(t *testing.T) { checkCatalogue(t, packages) })
}

func listPackages(t *testing.T) map[string]listedPackage {
	t.Helper()
	// Track package directories for the test cache, including new source files
	// that the go list subprocess alone would see.
	if err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err == nil && path != "." && d.IsDir() &&
			(strings.HasPrefix(d.Name(), ".") || strings.HasPrefix(d.Name(), "_") || d.Name() == "testdata" || d.Name() == "vendor") {
			return filepath.SkipDir
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"go.mod", "go.sum"} {
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"GOENV", "GOWORK", "GOFLAGS", "GOTOOLCHAIN", "GOOS", "GOARCH", "GOEXPERIMENT", "CGO_ENABLED"} {
		_ = os.Getenv(name) // also record build selection in the test cache
	}

	cmd := exec.CommandContext(t.Context(), filepath.Join(runtime.GOROOT(), "bin", "go"),
		"list", "-deps", "-compiled", "-export", "-json", "./...", markdownParser)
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

func checkImports(t *testing.T, packages map[string]listedPackage) {
	t.Helper()
	checkFeatureImports(t, packages)
	for _, path := range []string{clientPackage, contentPackage, editPackage, keysPackage, localPackage, appPackage, commandPackage, mobilePackage} {
		if len(packages[path].CompiledGoFiles) == 0 {
			t.Errorf("required package has no production Go files: %s", path)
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
				phoneUI := path == mobilePackage && (dep == mygoPackage || dep == mygoPackage+"/ui" || dep == mygoPackage+"/style" ||
					dep == markdownView || dep == markdownParser)
				if !app && !phoneUI && !(content && dep == markdownParser) && !(command && dep == mygoPackage) {
					t.Errorf("%s imports %s; mygo is reserved for app, cmd's window, content's parser, and mobile's root/ui/style and Markdown view/parser", path, dep)
				}
			}
		}
		if command && slices.Contains(pkg.Imports, automation) {
			checkAutomation(t, pkg)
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

// Feature packages allow only these production edges and the explicitly
// permitted non-standard closure behind them. Test fixtures are not edges.
func checkFeatureImports(t *testing.T, packages map[string]listedPackage) {
	t.Helper()
	const (
		conversations = internalTree + "/conversations"
		metrics       = internalTree + "/metrics"
		unix          = "golang.org/x/sys/unix"
	)
	model := []string{clientPackage, contentPackage}
	modelClosure := []string{clientPackage, contentPackage, localPackage, tomlPackage, tomlPackage + "/internal", markdownParser}
	for _, rule := range []struct {
		path            string
		direct, closure []string
	}{
		{conversations, model, modelClosure},
		{internalTree + "/passagehistory", model, modelClosure},
		{metrics, model, modelClosure},
		{internalTree + "/projectopts", model, modelClosure},
		{internalTree + "/attachfiles", []string{contentPackage, unix}, []string{contentPackage, unix, markdownParser}},
		{internalTree + "/workspace", []string{clientPackage, conversations, metrics}, slices.Concat(modelClosure, []string{conversations, metrics})},
	} {
		if len(packages[rule.path].CompiledGoFiles) == 0 {
			t.Errorf("required package has no production Go files: %s", rule.path)
		}
		for _, path := range slices.Sorted(maps.Keys(packages)) {
			if !inTree(path, rule.path) {
				continue
			}
			for _, dep := range packages[path].Imports {
				if !packages[dep].Standard && !slices.Contains(rule.direct, dep) {
					t.Errorf("%s directly imports %s; not allowed in this feature package", path, dep)
				}
			}
			for _, dep := range packages[path].Deps {
				if !packages[dep].Standard && !slices.Contains(rule.closure, dep) {
					t.Errorf("%s depends on %s; not allowed in this feature package", path, dep)
				}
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
