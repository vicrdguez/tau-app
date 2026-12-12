package tau_test

import (
	"bufio"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

var (
	catalogueID     = regexp.MustCompile(`^[A-Z]+[0-9]+$`)
	automatedCheck  = regexp.MustCompile(`(^|;[[:space:]]*)(Render|Fixture|Unit|Lint)\b`)
	catalogueNameID = regexp.MustCompile(`^[A-Z]+[0-9]+`)
)

// The caller shares a final-mode switch with other structure policy. A missing
// catalogue test is an error in either mode.
func checkCatalogue(t *testing.T, packages map[string]listedPackage, _ bool) {
	t.Helper()
	ids := catalogueIDs(t)
	valid, covered := map[string]bool{}, map[string]bool{}
	for _, id := range ids {
		valid[id] = true
	}
	fset := token.NewFileSet()
	for _, pkg := range packages {
		if !inTree(pkg.ImportPath, goTree) {
			continue
		}
		for _, name := range slices.Concat(pkg.TestGoFiles, pkg.XTestGoFiles) {
			file, err := parser.ParseFile(fset, filepath.Join(pkg.Dir, name), nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok {
					continue
				}
				if ids := catalogueNameIDs(fn.Name.Name, valid); len(ids) != 0 && runnableTest(file, fn) {
					for _, id := range ids {
						covered[id] = true
					}
				}
			}
		}
	}

	var missing []string
	for _, id := range ids {
		if !covered[id] {
			missing = append(missing, id)
		}
	}
	if len(missing) != 0 {
		t.Fatalf("%d non-Trial catalogue IDs lack Go tests: %s", len(missing), strings.Join(missing, " "))
	}
}

// TestFA10Something names FA10, not FA1. Several IDs may be written
// consecutively before the CamelCase or underscore suffix. The suffix is
// never searched: TestFA1_MentionsFA10 proves only FA1.
func catalogueNameIDs(name string, valid map[string]bool) []string {
	rest, ok := strings.CutPrefix(name, "Test")
	if !ok {
		return nil
	}
	var ids []string
	for {
		id := catalogueNameID.FindString(rest)
		if id == "" {
			break
		}
		if !valid[id] {
			return nil
		}
		ids = append(ids, id)
		rest = rest[len(id):]
	}
	if rest != "" && rest[0] != '_' && (rest[0] < 'A' || rest[0] > 'Z') {
		return nil
	}
	return ids
}

func catalogueIDs(t *testing.T) []string {
	t.Helper()
	const path = "../design/failure-catalogue.md"
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	var ids []string
	seen := map[string]bool{}
	scan := bufio.NewScanner(file)
	for line := 1; scan.Scan(); line++ {
		row, tableRow := strings.CutPrefix(strings.TrimSpace(scan.Text()), "|")
		if !tableRow {
			continue
		}
		cells := strings.Split(strings.TrimSuffix(row, "|"), "|")
		id := strings.TrimSpace(cells[0])
		if !catalogueID.MatchString(id) {
			continue // headings, separators and prose
		}
		if len(cells) != 4 {
			t.Fatalf("%s:%d: expected four cells for %s", path, line, id)
		}
		check := strings.TrimSpace(cells[3])
		if seen[id] || check == "" {
			t.Fatalf("%s:%d: duplicate ID or missing check for %s", path, line, id)
		}
		seen[id] = true
		trial := check == "Trial" || strings.HasPrefix(check, "Trial:") || strings.HasPrefix(check, "Trial;")
		if !trial || automatedCheck.MatchString(check) {
			ids = append(ids, id)
		}
	}
	if err := scan.Err(); err != nil {
		t.Fatal(err)
	}
	if len(seen) == 0 {
		t.Fatalf("%s: no catalogue rows found", path)
	}
	return ids
}

func runnableTest(file *ast.File, fn *ast.FuncDecl) bool {
	if fn.Recv != nil || fn.Body == nil || fn.Type.TypeParams != nil || fn.Type.Results.NumFields() != 0 || fn.Type.Params.NumFields() != 1 {
		return false
	}
	ptr, ok := fn.Type.Params.List[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	for _, imp := range file.Imports {
		path, _ := strconv.Unquote(imp.Path.Value)
		if path != "testing" {
			continue
		}
		name := "testing"
		if imp.Name != nil {
			name = imp.Name.Name
		}
		if name == "." {
			id, ok := ptr.X.(*ast.Ident)
			return ok && id.Name == "T"
		}
		if sel, ok := ptr.X.(*ast.SelectorExpr); ok && sel.Sel.Name == "T" {
			id, ok := sel.X.(*ast.Ident)
			return ok && id.Name == name && name != "_"
		}
	}
	return false
}
