package tau_test

import (
	"go/ast"
	"go/constant"
	"go/types"
	"path/filepath"
	"testing"
)

// Storage validates the bytes; these rules limit who may acquire or exercise
// the authority to replace them. Names below identify declarations, not the
// spelling or import alias at the use site.
var documentWriters = map[string][]documentSite{
	"composerDraftsDocument": {{appPackage, "composer.go", "ConversationDrafts", "replace"}, {mobilePackage, "work_drafts.go", "app", "keepComposer"}},
	"notesDocument":          {{appPackage, "notes.go", "decisionDrafts", "save"}, {mobilePackage, "notes.go", "decisionDrafts", "write"}},
	"startDocument":          {{appPackage, "start.go", "startPage", "save"}, {mobilePackage, "work_drafts.go", "app", "keepStart"}},
	"metricsDocument":        {{appPackage, "metrics.go", "metricsPage", "persist"}},
	"projectOptionsDocument": {{appPackage, "options_drafts.go", "ProjectDetail", "persistDrafts"}},
	"workspaceDocument":      {{appPackage, "workspace_state.go", "WorkspaceState", "saveWorkspace"}},
	"jumpsDocument":          {{appPackage, "workspace_state.go", "WorkspaceState", "saveJumps"}},
	"placesDocument":         {{appPackage, "places.go", "ListPlaces", "update"}},
	"homeDocument":           {{appPackage, "home.go", "ListPlaces", "updateHome"}},
}

type documentSite struct{ pkg, file, receiver, function string }

var (
	desktopDocuments = documentSite{appPackage, "workspace_mount.go", "", "workspaceMount"}
	phoneDocuments   = documentSite{mobilePackage, "app.go", "", "mountApp"}
	demoSeed         = documentSite{clientPackage, "fixture.go", "", "seedDemoLocal"}
	demoProfile      = documentSite{clientPackage, "fixture.go", "", "DemoProfile"}
)

func checkDocumentWriters(t *testing.T, packages []typedPackage) {
	t.Helper()
	for _, pkg := range packages {
		if pkg.path == localPackage {
			continue // the document implementation delegates to private storage
		}
		for _, file := range pkg.files {
			name := filepath.Base(pkg.fset.PositionFor(file.Pos(), false).Filename)
			ast.PreorderStack(file, nil, func(node ast.Node, stack []ast.Node) bool {
				switch expr := node.(type) {
				case *ast.SelectorExpr:
					if problem := documentSelectorProblem(pkg, expr, name, stack); problem != "" {
						t.Errorf("%s: %s", pkg.fset.Position(expr.Pos()), problem)
					}
				case *ast.Ident:
					if f, ok := pkg.info.Uses[expr].(*types.Func); ok && f.Pkg() != nil && f.Pkg().Path() == clientPackage && f.Name() == "seedDemoLocal" &&
						(documentEnclosingSite(pkg, name, stack) != demoProfile || directDocumentCall(node, stack) == nil) {
						t.Errorf("%s: seedDemoLocal may only be called directly by DemoProfile", pkg.fset.Position(expr.Pos()))
					}
				}
				return true
			})
		}
	}
}

func documentSelectorProblem(pkg typedPackage, expr *ast.SelectorExpr, file string, stack []ast.Node) string {
	sel := pkg.info.Selections[expr]
	if sel == nil {
		return ""
	}
	f, ok := sel.Obj().(*types.Func)
	if !ok {
		return ""
	}
	sig := f.Signature()
	recv := dereference(sig.Recv().Type())
	if isNamed(recv, localPackage, "Server") {
		switch f.Name() {
		case "Read", "Write":
			call := directDocumentCall(expr, stack)
			if sel.Kind() != types.MethodVal || call == nil {
				return "local.Server document methods must be called directly, not taken as values or expressions"
			}
			if !rawDocumentAllowed(pkg, call, documentEnclosingSite(pkg, file, stack), f.Name()) {
				return "raw local.Server document access requires a fixed client-owned Outbox/Labels document or an allowed Demo seed write"
			}
		default:
			if key := documentBinding(sig); key != "" {
				site := documentEnclosingSite(pkg, file, stack)
				phoneDoc := key == "composerDraftsDocument" || key == "notesDocument" || key == "startDocument"
				if sel.Kind() != types.MethodVal || directDocumentCall(expr, stack) == nil ||
					site != desktopDocuments && !(site == phoneDocuments && phoneDoc) {
					return "document handles may only be bound directly at paired shell composition"
				}
			}
		}
		return ""
	}
	if key := documentFileKey(recv); key != "" && f.Name() == "Write" {
		if sel.Kind() == types.MethodVal && directDocumentCall(expr, stack) != nil {
			site := documentEnclosingSite(pkg, file, stack)
			for _, writer := range documentWriters[key] {
				if site == writer {
					return ""
				}
			}
		}
		return "document handle " + key + " may only be written by its designated store in a direct call"
	}
	if _, ok := sel.Recv().Underlying().(*types.Interface); ok && (erasedDocumentAccess(f.Name(), sig) || documentBinding(sig) != "") {
		return "do not erase the document authority behind a reader or writer interface"
	}
	return ""
}

func rawDocumentAllowed(pkg typedPackage, call *ast.CallExpr, site documentSite, method string) bool {
	if pkg.path != clientPackage || len(call.Args) == 0 {
		return false
	}
	v := pkg.info.Types[call.Args[0]].Value
	if v == nil || v.Kind() != constant.String {
		return false
	}
	name := constant.StringVal(v)
	if site != demoSeed {
		return name == "outbox.json" || name == "labels.json"
	}
	if method != "Write" {
		return false
	}
	switch name {
	case "labels.json", "composer-drafts.json", "decision-notes.json", "metrics.json", "start.json", "workspace.json", "places.json", "home.json":
		return true
	}
	return false
}

func documentBinding(sig *types.Signature) string {
	if sig.Results().Len() == 1 {
		return documentFileKey(sig.Results().At(0).Type())
	}
	return ""
}

func documentFileKey(typ types.Type) string {
	if !isNamed(typ, localPackage, "documentFile") {
		return ""
	}
	return types.Unalias(typ).(*types.Named).TypeArgs().At(0).(*types.Named).Obj().Name()
}

func erasedDocumentAccess(name string, sig *types.Signature) bool {
	args, results := sig.Params(), sig.Results()
	if sig.Variadic() || results.Len() == 0 || !types.Identical(results.At(results.Len()-1).Type(), types.Universe.Lookup("error").Type()) {
		return false
	}
	switch name {
	case "Read":
		return args.Len() == 1 && isNamed(args.At(0).Type(), localPackage, "Document") && results.Len() == 2
	case "Write":
		return results.Len() == 1 && (args.Len() == 1 || args.Len() == 2 && isNamed(args.At(0).Type(), localPackage, "Document")) &&
			types.Identical(args.At(args.Len()-1).Type(), types.NewSlice(types.Typ[types.Byte]))
	}
	return false
}

func directDocumentCall(node ast.Node, stack []ast.Node) *ast.CallExpr {
	for i := len(stack) - 1; i >= 0; i-- {
		switch n := stack[i].(type) {
		case *ast.ParenExpr:
			node = n
		case *ast.CallExpr:
			if n.Fun == node {
				return n
			}
			return nil
		default:
			return nil
		}
	}
	return nil
}

func documentEnclosingSite(pkg typedPackage, file string, stack []ast.Node) documentSite {
	for i := len(stack) - 1; i >= 0; i-- {
		switch n := stack[i].(type) {
		case *ast.FuncLit:
			return documentSite{} // a closure must not mint or forward write authority
		case *ast.FuncDecl:
			site := documentSite{pkg: pkg.path, file: file, function: n.Name.Name}
			if recv := pkg.info.Defs[n.Name].(*types.Func).Signature().Recv(); recv != nil {
				site.receiver = types.Unalias(dereference(recv.Type())).(*types.Named).Obj().Name()
			}
			return site
		}
	}
	return documentSite{}
}
