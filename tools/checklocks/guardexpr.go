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

	// The key is the path's names, as in the old form.
	var names []string
	if r := path.Root; r != nil {
		name := r.Name()
		if r.Pkg() != pc.pass.Pkg {
			name = r.Pkg().Name() + "." + name
		}
		names = append(names, name)
	}
	// The fieldList has an entry for each field selected, including the
	// embedded fields through which promoted fields are reached.
	var fl fieldList
	t := pc.pass.TypesInfo.TypeOf(ss)
	if path.Root != nil {
		t = path.Root.Type()
	}
	for _, step := range path.Steps {
		names = append(names, step.Name.Name)
		for _, i := range step.Index {
			st, _ := resolveStruct(t)
			f := st.Field(i)
			fl = append(fl, pc.fieldEntryFor(f, i))
			t = f.Type()
		}
	}
	name := strings.Join(names, ".")
	if _, ok := lgf.GuardedBy[name]; ok {
		pc.maybeFail(pos, "annotation %s specified more than once", name)
		return
	}
	if !pc.validateMutex(pos, lockObj, true /* exclusive */) {
		return
	}

	var fr fieldGuardResolver
	if root := path.Root; root == nil {
		fr = &fieldGuard{FieldList: fl}
	} else {
		if root.Parent() != root.Pkg().Scope() {
			pc.maybeFail(pos, "guard %s is not a field or package-level variable", name)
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
	}
	if lgf.GuardedBy == nil {
		lgf.GuardedBy = make(map[string]fieldGuardResolver)
	}
	lgf.GuardedBy[name] = fr
}
