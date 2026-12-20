// Copyright 2026 The gVisor Authors.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package checklocks

import (
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"

	"github.com/jba/directives"
)

// Guards are Go expressions in directive arguments. A guard denotes a
// mutex reached from a root by zero or more field selections. The root is
// a field of the struct (for a guard on a field), a parameter, receiver or
// named result (for a guard on a function), or a package-level variable,
// possibly of an imported package.

// guardPath is a resolved guard.
type guardPath struct {
	// name is the guard's names joined by dots, which identifies the
	// guard in facts and messages, as in "mu" or "s.inner.mu".
	name string
	// root is the variable at the start of the path, or nil if the
	// path starts at a struct.
	root *types.Var
	// fl is the field list from the root (or struct) to the lock.
	fl fieldList
	// lock is the object denoted by the guard.
	lock types.Object
}

// errNotPath is returned for a guard that is not a path of names.
var errNotPath = errors.New("not a field or variable")

// selectorChain returns the identifiers of x or x.f1...fn, ignoring
// parentheses, or nil if expr has another form.
func selectorChain(expr ast.Expr) []*ast.Ident {
	switch e := ast.Unparen(expr).(type) {
	case *ast.Ident:
		return []*ast.Ident{e}
	case *ast.SelectorExpr:
		if names := selectorChain(e.X); names != nil {
			return append(names, e.Sel)
		}
	}
	return nil
}

// chainExpr returns the selector expression for names.
func chainExpr(names []*ast.Ident) ast.Expr {
	var x ast.Expr = names[0]
	for _, id := range names[1:] {
		x = &ast.SelectorExpr{X: x, Sel: id}
	}
	return x
}

// joinNames returns the names joined by dots.
func joinNames(names []*ast.Ident) string {
	var ss []string
	for _, id := range names {
		ss = append(ss, id.Name)
	}
	return strings.Join(ss, ".")
}

// fieldListFor returns the fieldList for selecting steps in turn from a
// value of type t, including the embedded fields through which promoted
// fields are reached. It also returns the length of the fieldList after
// each step.
func (pc *passContext) fieldListFor(t types.Type, steps []directives.FieldStep) (fieldList, []int) {
	var fl fieldList
	var lens []int
	for _, step := range steps {
		for _, i := range step.Index {
			st, _ := resolveStruct(t)
			f := st.Field(i)
			fl = append(fl, pc.fieldEntryFor(f, i))
			t = f.Type()
		}
		lens = append(lens, len(fl))
	}
	return fl, lens
}

// resolveGuard resolves expr, a guard in a directive on node, which is a
// function declaration or a package-level variable specification.
//
// The root of the guard is resolved as Go resolves the name at node, with
// [directives.CheckExpr]. If that fails, rootErr is set. The fields after
// the root are resolved with [directives.ResolvePath] without access
// checks, so a guard may name unexported fields of other packages' types;
// if that fails, err is set.
func (pc *passContext) resolveGuard(node ast.Node, expr ast.Expr) (gp guardPath, rootErr, err error) {
	names := selectorChain(expr)
	if names == nil {
		return guardPath{name: types.ExprString(expr)}, errNotPath, nil
	}
	gp.name = joinNames(names)
	info := &types.Info{Uses: make(map[*ast.Ident]types.Object)}
	if err := directives.CheckExpr(pc.pass, node, names[0], info); err != nil {
		return gp, err, nil
	}
	rest := names[1:]
	obj := info.Uses[names[0]]
	if _, ok := obj.(*types.PkgName); ok && len(rest) > 0 {
		// A qualified identifier.
		sel := chainExpr(names[:2])
		if err := directives.CheckExpr(pc.pass, node, sel, info); err != nil {
			return gp, err, nil
		}
		obj = info.Uses[names[1]]
		rest = names[2:]
	}
	root, ok := obj.(*types.Var)
	if !ok || root.IsField() {
		return gp, fmt.Errorf("%s is not a variable", obj.Name()), nil
	}
	gp.root, gp.lock = root, root
	if len(rest) > 0 {
		steps, err := directives.ResolvePath(pc.pass.Fset, nil, root.Type(), chainExpr(rest))
		if err != nil {
			return gp, nil, err
		}
		gp.fl, _ = pc.fieldListFor(root.Type(), steps)
		gp.lock = steps[len(steps)-1].Field
	}
	return gp, nil, nil
}

// globalGuardFor returns the guard for gp, whose root is a package-level
// variable.
func globalGuardFor(gp guardPath) *globalGuard {
	root := gp.root
	key := globalLockKey(root.Pkg().Path(), root.Name())
	typ := root.Type()
	ls := newLockState()
	for _, entry := range gp.fl {
		var o types.Object
		key, o = entry.synthesize(key, typ, ls)
		typ = o.Type()
	}
	return &globalGuard{
		ObjectName:  root.Name(),
		PackageName: root.Pkg().Path(),
		FieldList:   gp.fl,
		Key:         key,
	}
}

// isPackageLevel reports whether v is a package-level variable.
func isPackageLevel(v *types.Var) bool {
	return v.Pkg() != nil && v.Parent() == v.Pkg().Scope()
}

// addGuard records the guard fr, named name, in lgf, reporting a duplicate.
func (pc *passContext) addGuard(pos token.Pos, name string, fr fieldGuardResolver, lgf *lockGuardFacts) {
	if _, ok := lgf.GuardedBy[name]; ok {
		pc.maybeFail(pos, "annotation %s specified more than once", name)
		return
	}
	if lgf.GuardedBy == nil {
		lgf.GuardedBy = make(map[string]fieldGuardResolver)
	}
	lgf.GuardedBy[name] = fr
}

// globalGuardDirective handles a "//checklocks:guard EXPR" directive on the
// package-level variable obj declared by vs. EXPR must denote a mutex that
// is a package-level variable or is reached from one.
func (pc *passContext) globalGuardDirective(vs *ast.ValueSpec, obj types.Object, d *ast.Directive, lgf *lockGuardFacts) {
	pos := obj.Pos()
	expr, err := directives.ParseArgsExpr(*d)
	if err != nil {
		pc.maybeFail(pos, "invalid guard %q: %v", d.Args, err)
		return
	}
	gp, rootErr, err := pc.resolveGuard(vs, expr)
	if rootErr != nil || err != nil || !isPackageLevel(gp.root) {
		pc.maybeFail(pos, "annotation %s cannot be resolved", gp.name)
		return
	}
	if pc.lockKind(pos, gp.lock) == nil {
		return
	}
	pc.addGuard(pos, gp.name, globalGuardFor(gp), lgf)
}

// fieldGuardDirective handles a "//checklocks:guard EXPR" directive on a
// field of the struct type ss. EXPR is a Go expression denoting the mutex
// that guards the field:
//
//   - a field of the struct, possibly promoted, followed by zero or more
//     field selections, as in a method of the struct: mu, inner.mu;
//   - a package-level variable, possibly qualified by an imported package's
//     name, followed by zero or more field selections: globalMu,
//     globalStruct.mu, otherpkg.Mu.
//
// EXPR is type-checked by [directives.CheckFieldExpr], so names are
// resolved as Go resolves them.
func (pc *passContext) fieldGuardDirective(ss *ast.StructType, obj types.Object, d *ast.Directive, lgf *lockGuardFacts) {
	// Failures are reported at the field, where a "fail" directive can
	// expect them.
	pos := obj.Pos()
	expr, err := directives.ParseArgsExpr(*d)
	if err != nil {
		pc.maybeFail(pos, "invalid guard %q: %v", d.Args, err)
		return
	}
	lockObj, path, err := directives.CheckFieldExpr(pc.pass, ss, expr, nil)
	if err != nil {
		if terr, ok := err.(types.Error); ok {
			err = errors.New(terr.Msg) // omit the position
		}
		pc.maybeFail(pos, "invalid guard %q: %v", d.Args, err)
		return
	}
	if path == nil {
		pc.maybeFail(pos, "guard %s is not a field or variable", types.ExprString(expr))
		return
	}

	// The name is the path's names.
	var names []string
	if r := path.Root; r != nil {
		name := r.Name()
		if r.Pkg() != pc.pass.Pkg {
			name = r.Pkg().Name() + "." + name
		}
		names = append(names, name)
	}
	for _, step := range path.Steps {
		names = append(names, step.Name.Name)
	}
	name := strings.Join(names, ".")
	if _, ok := lgf.GuardedBy[name]; ok {
		pc.maybeFail(pos, "annotation %s specified more than once", name)
		return
	}
	if !pc.validateMutex(pos, lockObj, true /* exclusive */) {
		return
	}

	if path.Root == nil {
		fl, _ := pc.fieldListFor(pc.pass.TypesInfo.TypeOf(ss), path.Steps)
		pc.addGuard(pos, name, &fieldGuard{FieldList: fl}, lgf)
		return
	}
	if !isPackageLevel(path.Root) {
		pc.maybeFail(pos, "guard %s is not a field or package-level variable", name)
		return
	}
	fl, _ := pc.fieldListFor(path.Root.Type(), path.Steps)
	pc.addGuard(pos, name, globalGuardFor(guardPath{name: name, root: path.Root, fl: fl}), lgf)
}
