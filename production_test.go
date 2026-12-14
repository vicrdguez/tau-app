package tau_test

import (
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

type typedPackage struct {
	path  string
	fset  *token.FileSet
	files []*ast.File
	info  types.Info
}

// Share the production syntax and type information across structure guards.
// Fixtures in _test.go deliberately don't acquire production restrictions.
func typeCheckProduction(t *testing.T, packages map[string]listedPackage) []typedPackage {
	t.Helper()
	fset := token.NewFileSet()
	conf := types.Config{
		Sizes: types.SizesFor("gc", runtime.GOARCH),
		Importer: importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
			if export := packages[path].Export; export != "" {
				return os.Open(export)
			}
			return nil, fmt.Errorf("go list gave no export data for %s", path)
		}),
	}
	var production []typedPackage
	for _, path := range slices.Sorted(maps.Keys(packages)) {
		pkg := packages[path]
		if !inTree(path, modulePath) || len(pkg.CompiledGoFiles) == 0 {
			continue
		}
		p := typedPackage{path: path, fset: fset, info: types.Info{
			Types:      make(map[ast.Expr]types.TypeAndValue),
			Defs:       make(map[*ast.Ident]types.Object),
			Uses:       make(map[*ast.Ident]types.Object),
			Selections: make(map[*ast.SelectorExpr]*types.Selection),
		}}
		for _, name := range pkg.CompiledGoFiles {
			if !filepath.IsAbs(name) {
				name = filepath.Join(pkg.Dir, name)
			}
			f, err := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			p.files = append(p.files, f)
		}
		if _, err := conf.Check(path, fset, p.files, &p.info); err != nil {
			t.Fatalf("type-check %s for structure guards: %v", path, err)
		}
		production = append(production, p)
	}
	return production
}

func dereference(typ types.Type) types.Type {
	if ptr, ok := types.Unalias(typ).(*types.Pointer); ok {
		return ptr.Elem()
	}
	return typ
}

func isNamed(typ types.Type, path, name string) bool {
	named, ok := types.Unalias(typ).(*types.Named)
	return ok && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == path && named.Obj().Name() == name
}
