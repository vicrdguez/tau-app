package tau_test

import (
	"go/ast"
	"go/types"
	"path/filepath"
	"testing"
)

const reactivePackage = mygoPackage + "/internal/reactive" // ui.Store is an alias

func checkSessionModel(t *testing.T, packages []typedPackage) {
	t.Helper()
	for _, pkg := range packages {
		if pkg.path == clientPackage {
			continue
		}
		commit := checkCommitWiring(t, pkg)
		for expr, sel := range pkg.info.Selections {
			if expr == commit {
				continue
			}
			pos := pkg.fset.Position(expr.Pos())
			switch obj := sel.Obj().(type) {
			case *types.Var:
				if isSessionCommit(obj) {
					t.Errorf("%s: only client may access client.Env.Commit after wiring", pos)
				}
			case *types.Func:
				recv := dereference(obj.Signature().Recv().Type())
				switch obj.Name() {
				case "OpenDraft":
					if isNamed(recv, clientPackage, "Client") {
						t.Errorf("%s: Client.OpenDraft is client-only; use Restore", pos)
					}
				case "Update", "Set":
					if mutatesModelStore(sel, recv) {
						t.Errorf("%s: %s may not mutate the paired model or its child stores", pos, obj.Name())
					}
				case "Field":
					if elem := storeElement(recv); protectedStoreValue(elem) && !outboxField(&pkg.info, expr, elem) {
						t.Errorf("%s: Field on a paired model store may only project its protected Outbox slice", pos)
					}
				}
			}
		}
	}
}

func checkCommitWiring(t *testing.T, pkg typedPackage) *ast.SelectorExpr {
	t.Helper()
	var commit *ast.SelectorExpr
	for _, file := range pkg.files {
		ast.PreorderStack(file, nil, func(node ast.Node, stack []ast.Node) bool {
			lit, ok := node.(*ast.CompositeLit)
			if !ok {
				return true
			}
			if value := sessionCommitValue(&pkg.info, lit); value != nil {
				expr, _ := ast.Unparen(value).(*ast.SelectorExpr)
				if commit == nil && isModelUpdate(pkg.info.Selections[expr]) && sessionMount(pkg, file, stack) {
					commit = expr
				} else {
					t.Errorf("%s: client.Env.Commit may only wire the paired store's Update in the session mounts", pkg.fset.Position(value.Pos()))
				}
			}
			return true
		})
	}
	return commit
}

func storeElement(typ types.Type) types.Type {
	if isNamed(typ, reactivePackage, "Store") {
		return types.Unalias(typ).(*types.Named).TypeArgs().At(0)
	}
	return nil
}

// Reserve these store payloads in production, without tracking where an alias
// was assigned. ForStore over the Outbox slice gives out writable Pending
// stores. Field must not turn either of those protected stores (or the model
// itself) into an unprotected one. Unconstrained generic store writes could
// also write these payloads once instantiated.
func protectedStoreValue(typ types.Type) bool {
	switch v := types.Unalias(typ).(type) {
	case *types.TypeParam:
		return true
	case *types.Named:
		return isNamed(v, clientPackage, "Model") || isNamed(v, clientPackage, "Pending")
	case *types.Slice:
		switch elem := types.Unalias(v.Elem()).(type) {
		case *types.TypeParam:
			return true
		case *types.Named:
			return isNamed(elem, clientPackage, "Pending")
		}
	}
	return false
}

func outboxField(info *types.Info, expr *ast.SelectorExpr, receiverElement types.Type) bool {
	if !isNamed(receiverElement, clientPackage, "Model") {
		return false
	}
	sig, ok := info.TypeOf(expr).(*types.Signature)
	if !ok {
		return false
	}
	items, ok := types.Unalias(storeElement(dereference(sig.Results().At(0).Type()))).(*types.Slice)
	return ok && isNamed(items.Elem(), clientPackage, "Pending")
}

func mutatesModelStore(sel *types.Selection, recv types.Type) bool {
	if elem := storeElement(recv); elem != nil {
		return protectedStoreValue(elem)
	}
	// Don't let a setter interface erase the type of a paired store.
	if _, ok := sel.Recv().Underlying().(*types.Interface); !ok {
		return false
	}
	sig := sel.Obj().(*types.Func).Signature()
	if sig.Variadic() || sig.Params().Len() != 1 || sig.Results().Len() != 0 {
		return false
	}
	typ := types.Unalias(sig.Params().At(0).Type())
	if sel.Obj().Name() == "Set" {
		return protectedStoreValue(typ)
	}
	fn, ok := typ.(*types.Signature)
	if !ok || fn.Params().Len() != 1 || fn.Results().Len() != 0 {
		return false
	}
	ptr, ok := types.Unalias(fn.Params().At(0).Type()).(*types.Pointer)
	return ok && protectedStoreValue(ptr.Elem())
}

func isModelUpdate(sel *types.Selection) bool {
	if sel == nil || sel.Kind() != types.MethodVal || sel.Obj().Name() != "Update" {
		return false
	}
	method := sel.Obj().(*types.Func)
	return isNamed(storeElement(dereference(method.Signature().Recv().Type())), clientPackage, "Model")
}

func isSessionCommit(field *types.Var) bool {
	if !field.IsField() || field.Name() != "Commit" || field.Pkg() == nil || field.Pkg().Path() != clientPackage {
		return false
	}
	env := field.Pkg().Scope().Lookup("Env")
	actual, _, _ := types.LookupFieldOrMethod(env.Type(), false, nil, "Commit")
	return field == actual
}

func sessionCommitValue(info *types.Info, lit *ast.CompositeLit) ast.Expr {
	env := dereference(info.TypeOf(lit))
	if !isNamed(env, clientPackage, "Env") {
		return nil
	}
	fields := env.Underlying().(*types.Struct)
	for i, elem := range lit.Elts {
		if kv, ok := elem.(*ast.KeyValueExpr); ok {
			if key, ok := kv.Key.(*ast.Ident); ok && key.Name == "Commit" {
				return kv.Value
			}
		} else if fields.Field(i).Name() == "Commit" {
			return elem
		}
	}
	return nil
}

func sessionMount(pkg typedPackage, file *ast.File, stack []ast.Node) bool {
	// Match the dial argument, not any selector in the mount function.
	call, ok := stack[len(stack)-1].(*ast.CallExpr)
	if !ok {
		return false
	}
	decl, ok := stack[1].(*ast.FuncDecl)
	if !ok {
		return false
	}
	name := filepath.Base(pkg.fset.PositionFor(file.Pos(), false).Filename)
	switch pkg.path {
	case appPackage:
		dial, ok := call.Fun.(*ast.SelectorExpr)
		fn := pkg.info.Defs[decl.Name].(*types.Func)
		recv := fn.Signature().Recv()
		return name == "session.go" && decl.Name.Name == "start" && recv != nil &&
			isNamed(dereference(recv.Type()), appPackage, "root") && ok && dial.Sel.Name == "Dial" &&
			isNamed(dereference(pkg.info.TypeOf(dial.X)), appPackage, "root")
	case mobilePackage:
		dial, ok := call.Fun.(*ast.Ident)
		return name == "app.go" && decl.Name.Name == "mountApp" && decl.Recv == nil && ok && dial.Name == "dial"
	}
	return false
}
