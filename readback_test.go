package tau_test

import (
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestReadbackFileAdmission(t *testing.T) {
	for _, tc := range []struct {
		pkg, file string
		allowed   bool
	}{
		{appPackage, "readback.go", true},
		{mobilePackage, "readback.go", true},
		{mobilePackage, "answer.go", false},
		{mobilePackage, "decision.go", false},
		{mobilePackage, "readback_android.go", false},
		{clientPackage, "readback.go", false},
		{modulePath + "/mobile/other", "readback.go", false},
	} {
		if got := readbackFileAllowed(tc.pkg, tc.file); got != tc.allowed {
			t.Errorf("%s/%s admitted = %v, want %v", tc.pkg, tc.file, got, tc.allowed)
		}
	}
}

func readbackFileAllowed(path, name string) bool {
	return (path == appPackage || path == mobilePackage) && filepath.Base(name) == "readback.go"
}

func checkReadback(t *testing.T, packages map[string]listedPackage) {
	t.Helper()
	for path, pkg := range packages {
		if !inTree(path, modulePath) || (path != clientPackage && !slices.Contains(pkg.Deps, clientPackage)) {
			continue
		}
		fset := token.NewFileSet()
		var files []*ast.File
		var candidates []*ast.SelectorExpr
		// This is a production caller boundary: client unit tests may call
		// Answer/Stored directly, rather than needing a readback view.
		for _, name := range pkg.CompiledGoFiles {
			filename := name
			if !filepath.IsAbs(filename) {
				filename = filepath.Join(pkg.Dir, name)
			}
			f, err := parser.ParseFile(fset, filename, nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			files = append(files, f)
			if readbackFileAllowed(path, name) {
				continue
			}
			ast.Inspect(f, func(n ast.Node) bool {
				if sel, ok := n.(*ast.SelectorExpr); ok && (sel.Sel.Name == "Answer" || sel.Sel.Name == "Stored") {
					candidates = append(candidates, sel)
				}
				return true
			})
		}
		if len(candidates) == 0 {
			continue
		}

		conf := types.Config{Importer: importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
			if export := packages[path].Export; export != "" {
				return os.Open(export)
			}
			return nil, fmt.Errorf("go list gave no export data for %s", path)
		})}
		info := types.Info{Selections: make(map[*ast.SelectorExpr]*types.Selection)}
		if _, err := conf.Check(path, fset, files, &info); err != nil {
			t.Fatalf("type-check %s for readback callers: %v", path, err)
		}
		for _, sel := range candidates {
			// Check method references as well as calls: taking a method value
			// outside readback.go would otherwise let a caller hide the call.
			if readbackMethod(info.Selections[sel]) {
				t.Errorf("%s: %s may only be used in internal/app/readback.go or mobile/readback.go", fset.Position(sel.Pos()), sel.Sel.Name)
			}
		}
	}
}

func readbackMethod(sel *types.Selection) bool {
	if sel == nil {
		return false
	}
	method, ok := sel.Obj().(*types.Func)
	if !ok || method.Pkg().Path() != clientPackage {
		return false
	}
	recv := types.Unalias(method.Signature().Recv().Type())
	if ptr, ok := recv.(*types.Pointer); ok {
		recv = types.Unalias(ptr.Elem())
	}
	named, ok := recv.(*types.Named)
	if !ok {
		return false
	}
	return (named.Obj().Name() == "Client" && method.Name() == "Answer") ||
		(named.Obj().Name() == "Model" && method.Name() == "Stored")
}
