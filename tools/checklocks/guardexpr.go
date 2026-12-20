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
	"go/ast"
	"go/types"
	"strings"

	"github.com/jba/directives"
)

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
// resolved as Go resolves them. The guard is added to lgf.GuardedBy, keyed
// by EXPR's names joined by dots.
func (pc *passContext) fieldGuardDirective(ss *ast.StructType, obj types.Object, d *ast.Directive, lgf *lockGuardFacts) {
	// As for the old form, failures are reported at the field, where
	// a "fail" annotation can expect them.
	pos := obj.Pos()
	expr, err := directives.ParseArgsExpr(*d)
	if err != nil {
		pc.maybeFail(pos, "invalid guard %q: %v", d.Args, err)
		return
	}
	info := &types.Info{Uses: make(map[*ast.Ident]types.Object)}
	lockObj, err := directives.CheckFieldExpr(pc.pass, ss, expr, info)
	if err != nil {
		if terr, ok := err.(types.Error); ok {
			err = errors.New(terr.Msg) // omit the position
		}
		pc.maybeFail(pos, "invalid guard %q: %v", d.Args, err)
		return
	}

	// The expression must be a path of names: x.f1.f2...fn.
	var chain []*ast.Ident
	for e := ast.Unparen(expr); ; {
		if sel, ok := e.(*ast.SelectorExpr); ok {
			chain = append([]*ast.Ident{sel.Sel}, chain...)
			e = ast.Unparen(sel.X)
			continue
		}
		if id, ok := e.(*ast.Ident); ok {
			chain = append([]*ast.Ident{id}, chain...)
		} else {
			chain = nil
		}
		break
	}
	// The key is the path without parentheses, as in the old form.
	name := types.ExprString(expr)
	if chain != nil {
		var names []string
		for _, id := range chain {
			names = append(names, id.Name)
		}
		name = strings.Join(names, ".")
	}
	if _, ok := lgf.GuardedBy[name]; ok {
		pc.maybeFail(pos, "annotation %s specified more than once", name)
		return
	}
	if chain == nil || lockObj == nil {
		pc.maybeFail(pos, "guard %s is not a field or variable", name)
		return
	}
	if !pc.validateMutex(pos, lockObj, true /* exclusive */) {
		return
	}

	var fr fieldGuardResolver
	root := info.Uses[chain[0]]
	if _, ok := root.(*types.PkgName); ok && len(chain) > 1 {
		// A qualified identifier: pkg.Var...
		root = info.Uses[chain[1]]
		chain = chain[1:]
	}
	switch root := root.(type) {
	case *types.Var:
		if root.IsField() {
			// A path from the struct: CheckFieldExpr resolved the
			// first name as a field of the struct.
			fl, ok := pc.selectionPath(pc.pass.TypesInfo.TypeOf(ss), chain)
			if !ok {
				pc.maybeFail(pos, "guard %s is not a path of fields", name)
				return
			}
			fr = &fieldGuard{FieldList: fl}
			break
		}
		if root.Parent() != root.Pkg().Scope() {
			pc.maybeFail(pos, "guard %s is not a field or package-level variable", name)
			return
		}
		fl, ok := pc.selectionPath(root.Type(), chain[1:])
		if !ok {
			pc.maybeFail(pos, "guard %s is not a path of fields", name)
			return
		}
		key := globalLockKey(root.Pkg().Path(), root.Name())
		typ := root.Type()
		ls := newLockState()
		for _, entry := range fl {
			var o types.Object
			key, o = entry.synthesize(key, typ, ls)
			typ = o.Type()
		}
		fr = &globalGuard{
			ObjectName:  root.Name(),
			PackageName: root.Pkg().Path(),
			FieldList:   fl,
			Key:         key,
		}
	default:
		pc.maybeFail(pos, "guard %s is not a field or variable", name)
		return
	}
	if lgf.GuardedBy == nil {
		lgf.GuardedBy = make(map[string]fieldGuardResolver)
	}
	lgf.GuardedBy[name] = fr
}

// selectionPath returns the fieldList for selecting the names of chain in
// turn, starting from a value of type t, including the embedded fields
// through which promoted fields are reached. It reports false if a name
// is not a field.
func (pc *passContext) selectionPath(t types.Type, chain []*ast.Ident) (fieldList, bool) {
	var fl fieldList
	for _, id := range chain {
		obj, index, _ := types.LookupFieldOrMethod(t, true, pc.pass.Pkg, id.Name)
		if _, ok := obj.(*types.Var); !ok {
			return nil, false
		}
		for _, i := range index {
			st, ok := resolveStruct(t)
			if !ok {
				return nil, false
			}
			f := st.Field(i)
			fl = append(fl, pc.fieldEntryFor(f, i))
			t = f.Type()
		}
	}
	return fl, true
}
