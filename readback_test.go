package tau_test

import (
	"go/types"
	"path/filepath"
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

func checkReadback(t *testing.T, packages []typedPackage) {
	t.Helper()
	for _, pkg := range packages {
		for expr, sel := range pkg.info.Selections {
			// Check method references as well as calls. Use the compiled file's
			// name, not a filename from a //line directive.
			if (expr.Sel.Name == "Answer" || expr.Sel.Name == "Stored") && readbackMethod(sel) &&
				!readbackFileAllowed(pkg.path, pkg.fset.PositionFor(expr.Pos(), false).Filename) {
				t.Errorf("%s: %s may only be used in internal/app/readback.go or mobile/readback.go", pkg.fset.Position(expr.Pos()), expr.Sel.Name)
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
