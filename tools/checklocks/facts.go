// Copyright 2020 The gVisor Authors.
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
	"encoding/gob"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"regexp"
	"slices"

	"github.com/jba/directives"
	"golang.org/x/tools/go/analysis/passes/buildssa"
	"golang.org/x/tools/go/ssa"
)

// atomicAlignment is saved per type.
//
// This represents the alignment required for the type, which may
// be implied and imposed by other types within the aggregate type.
type atomicAlignment int

// AFact implements analysis.Fact.AFact.
func (*atomicAlignment) AFact() {}

// atomicDisposition is saved per field.
//
// This represents how the field must be accessed. It must either
// be non-atomic (default), atomic or ignored.
type atomicDisposition int

const (
	atomicDisallow atomicDisposition = iota
	atomicIgnore
	atomicRequired
)

// fieldEntry is a single field type.
type fieldEntry interface {
	// synthesize produces a string that is compatible with valueAndObject,
	// along with the same object that should be produced in that case.
	//
	// This uses the type and memory state without constructing SSA values.
	synthesize(s string, typ types.Type, ls *lockState) (string, types.Object)
}

// fieldStruct is a non-pointer struct element.
type fieldStruct struct {
	Field int
}

// synthesize implements fieldEntry.synthesize.
func (f *fieldStruct) synthesize(s string, typ types.Type, _ *lockState) (string, types.Object) {
	field, ok := findField(typ, f.Field)
	if !ok {
		// Should not happen as long as fieldList construction is correct.
		panic(fmt.Sprintf("unable to resolve field %d in %s", f.Field, typ.String()))
	}
	return fieldKey(s, field), field
}

// fieldStructPtr is a pointer struct element.
type fieldStructPtr struct {
	Field int
}

// synthesize implements fieldEntry.synthesize.
func (f *fieldStructPtr) synthesize(s string, typ types.Type, ls *lockState) (string, types.Object) {
	field, ok := findField(typ, f.Field)
	if !ok {
		// See above, this should not happen.
		panic(fmt.Sprintf("unable to resolve ptr field %d in %s", f.Field, typ.String()))
	}
	value, _ := ls.loadKeyAndObject(fieldKey(s, field), field)
	return value, field
}

func fieldEntryEqual(left, right fieldEntry) bool {
	if left, ok := left.(*fieldStruct); ok {
		if right, ok := right.(*fieldStruct); ok {
			return left.Field == right.Field
		}
	}
	if left, ok := left.(*fieldStructPtr); ok {
		if right, ok := right.(*fieldStructPtr); ok {
			return left.Field == right.Field
		}
	}
	return false
}

// fieldList is a simple list of fields, used in two types below.
type fieldList []fieldEntry

// resolvedValue identifies a lock through SSA or an exported global identity.
type resolvedValue struct {
	value     ssa.Value
	fieldList fieldList

	// key identifies an imported global whose declaration or package is absent
	// from SSA. It is synthesized where the declaration's type is available.
	key string
}

// makeResolvedValue makes a new resolvedValue.
func makeResolvedValue(v ssa.Value, fl fieldList) resolvedValue {
	return resolvedValue{
		value:     v,
		fieldList: fl,
	}
}

// valid indicates whether this is a valid resolvedValue.
func (rv *resolvedValue) valid() bool {
	return rv.value != nil || rv.key != ""
}

// valueAndObject returns a string and object.
//
// An imported identity may have no source object. Otherwise, resolve the base
// SSA value through lockState and synthesize its field path.
func (rv *resolvedValue) valueAndObject(ls *lockState) (string, types.Object) {
	if rv.key != "" {
		return rv.key, nil
	}
	// N.B. obj.Type() and typ should be equal, but a check is omitted
	// since, 1) we automatically chase through pointers during field
	// resolution, and 2) obj may be nil if there is no source object.
	s, obj := ls.valueAndObject(rv.value)
	typ := rv.value.Type()
	for _, entry := range rv.fieldList {
		s, obj = entry.synthesize(s, typ, ls)
		typ = obj.Type()
	}
	return s, obj
}

// fieldGuardResolver details a guard for a field.
type fieldGuardResolver interface {
	// resolveField is used to resolve a guard during a field access. The
	// parent structure is available, as well as the current lock state.
	resolveField(pc *passContext, ls *lockState, parent ssa.Value) resolvedValue
}

// functionGuardResolver details a guard for a function.
type functionGuardResolver interface {
	// resolveStatic is used to resolve a guard during static analysis,
	// e.g. based on static annotations applied to a method. The function's
	// ssa object is available, as well as the return value.
	resolveStatic(pc *passContext, ls *lockState, fn *ssa.Function, rv any) resolvedValue

	// resolveCall is used to resolve a guard during a call. The ssa
	// return value is available from the instruction context where the
	// call occurs, but the target's ssa representation is not available.
	resolveCall(pc *passContext, ls *lockState, args []ssa.Value, rv ssa.Value) resolvedValue
}

// lockGuardFacts contains guard information.
type lockGuardFacts struct {
	// GuardedBy is the set of locks that are guarding this field. The key
	// is the original annotation value, and the field list is the object
	// traversal path.
	GuardedBy map[string]fieldGuardResolver

	// ReadAny allows immediate non-atomic reads with any guard held.
	// Writes still require all guards exclusively.
	ReadAny bool

	// AtomicDisposition is the disposition for this field. Note that this
	// can affect the interpretation of the GuardedBy field above, see the
	// relevant comment.
	AtomicDisposition atomicDisposition
}

// AFact implements analysis.Fact.AFact.
func (*lockGuardFacts) AFact() {}

// globalGuard is a global value.
type globalGuard struct {
	// ObjectName indicates the object from which resolution should occur.
	ObjectName string

	// PackageName is the package where the object lives.
	PackageName string

	// FieldList is the traversal path from object.
	FieldList fieldList

	// Key preserves the complete lock identity when export data omits the
	// private global or the caller does not directly import its package.
	Key string
}

func globalLockKey(pkgPath, name string) string {
	return fmt.Sprintf("{global:%s.%s}", pkgPath, name)
}

// ssaPackager returns the ssa package.
type ssaPackager interface {
	Package() *ssa.Package
}

// resolveCommon implements resolution for all cases.
func (g *globalGuard) resolveCommon(pc *passContext, ls *lockState) resolvedValue {
	state := pc.pass.ResultOf[buildssa.Analyzer].(*buildssa.SSA)
	pkg := state.Pkg
	if g.PackageName != "" && g.PackageName != state.Pkg.Pkg.Path() {
		pkg = state.Pkg.Prog.ImportedPackage(g.PackageName)
	}
	if pkg != nil {
		if v, ok := pkg.Members[g.ObjectName].(ssa.Value); ok {
			return makeResolvedValue(v, g.FieldList)
		}
	}
	return resolvedValue{key: g.Key}
}

// resolveStatic implements functionGuardResolver.resolveStatic.
func (g *globalGuard) resolveStatic(pc *passContext, ls *lockState, _ *ssa.Function, v any) resolvedValue {
	return g.resolveCommon(pc, ls)
}

// resolveCall implements functionGuardResolver.resolveCall.
func (g *globalGuard) resolveCall(pc *passContext, ls *lockState, _ []ssa.Value, v ssa.Value) resolvedValue {
	return g.resolveCommon(pc, ls)
}

// resolveField implements fieldGuardResolver.resolveField.
func (g *globalGuard) resolveField(pc *passContext, ls *lockState, parent ssa.Value) resolvedValue {
	return g.resolveCommon(pc, ls)
}

// fieldGuard is a field-based guard.
type fieldGuard struct {
	// FieldList is the traversal path from the parent.
	FieldList fieldList
}

// resolveField implements fieldGuardResolver.resolveField.
func (f *fieldGuard) resolveField(_ *passContext, _ *lockState, parent ssa.Value) resolvedValue {
	return makeResolvedValue(parent, f.FieldList)
}

// parameterGuard is a parameter-based guard.
type parameterGuard struct {
	// Index is the parameter index of the object that contains the
	// guarding mutex.
	Index int

	// fieldList is the traversal path from the parameter.
	FieldList fieldList
}

// resolveStatic implements functionGuardResolver.resolveStatic.
func (p *parameterGuard) resolveStatic(_ *passContext, _ *lockState, fn *ssa.Function, _ any) resolvedValue {
	return makeResolvedValue(fn.Params[p.Index], p.FieldList)
}

// resolveCall implements functionGuardResolver.resolveCall.
func (p *parameterGuard) resolveCall(_ *passContext, _ *lockState, args []ssa.Value, _ ssa.Value) resolvedValue {
	return makeResolvedValue(args[p.Index], p.FieldList)
}

// returnGuard is a return-based guard.
type returnGuard struct {
	// Index is the index of the return value.
	Index int

	// NeedsExtract is used in the case of a return value, and indicates
	// that the field must be extracted from a tuple.
	NeedsExtract bool

	// FieldList is the traversal path from the return value.
	FieldList fieldList
}

// resolveCommon implements resolution for both cases.
func (r *returnGuard) resolveCommon(rv any) resolvedValue {
	if rv == nil {
		// For defers and other objects, this may be nil. This is
		// handled in state.go in the actual lock checking logic. This
		// means that there is no resolvedValue available.
		return resolvedValue{}
	}
	// If this is a *ssa.Return object, i.e. we are analyzing the function
	// and not the call site, then we can just pull the result directly.
	if ret, ok := rv.(*ssa.Return); ok {
		return makeResolvedValue(ret.Results[r.Index], r.FieldList)
	}
	if r.NeedsExtract {
		// Resolve on the extracted field, this is necessary if the
		// type here is not an explicit return. Note that rv must be an
		// ssa.Value, since it is not an *ssa.Return.
		v := rv.(ssa.Value)
		if refs := v.Referrers(); refs != nil {
			for _, inst := range *refs {
				if x, ok := inst.(*ssa.Extract); ok && x.Tuple == v && x.Index == r.Index {
					return makeResolvedValue(x, r.FieldList)
				}
			}
		}
		// Nothing resolved.
		return resolvedValue{}
	}
	if r.Index != 0 {
		// This should not happen, NeedsExtract should always be set.
		panic("NeedsExtract is false, but return value index is non-zero")
	}
	// Resolve on the single return.
	return makeResolvedValue(rv.(ssa.Value), r.FieldList)
}

// resolveStatic implements functionGuardResolver.resolveStatic.
func (r *returnGuard) resolveStatic(_ *passContext, _ *lockState, _ *ssa.Function, rv any) resolvedValue {
	return r.resolveCommon(rv)
}

// resolveCall implements functionGuardResolver.resolveCall.
func (r *returnGuard) resolveCall(_ *passContext, _ *lockState, _ []ssa.Value, rv ssa.Value) resolvedValue {
	return r.resolveCommon(rv)
}

// functionGuardInfo is information about a method guard.
type functionGuardInfo struct {
	// Resolver is the resolver for this guard.
	Resolver functionGuardResolver

	// Exclusive indicates an exclusive lock is required or excluded.
	Exclusive bool
}

// lockFunctionFacts apply on every method.
type lockFunctionFacts struct {
	// HeldOnEntry tracks the names and number of parameter (including receiver)
	// lockFuncfields that guard calls to this function.
	//
	// The key is the name specified in the checklocks annotation. e.g given
	// the following code:
	//
	// ```
	// type A struct {
	//	mu sync.Mutex
	//	a int
	// }
	//
	// //checklocks:guard a.mu
	// func xyz(a *A) {..}
	// ```
	//
	// '//checklocks:guard a.mu' will result in an entry in this map as shown below.
	// HeldOnEntry: {"a.mu" => {Resolver: &parameterGuard{Index: 0}}
	HeldOnEntry map[string]functionGuardInfo

	// HeldOnExit tracks the locks that are expected to be held on exit.
	HeldOnExit map[string]functionGuardInfo

	// ExcludedOnEntry tracks locks that must not be held on entry.
	//
	// ExcludedOnEntry differs from HeldOnEntry in that it is checked only at call
	// sites, and does not affect the caller's lock state after the call.
	//
	// Exclusive indicates whether the lock must not be held exclusively. If
	// false, then the lock must not be held in any mode.
	ExcludedOnEntry map[string]functionGuardInfo

	// Ignore means this function has local analysis ignores.
	//
	// This is not used outside the local package.
	Ignore bool
}

// AFact implements analysis.Fact.AFact.
func (*lockFunctionFacts) AFact() {}

// checkGuard resolves and validates the guard in the directive dir.
func (lff *lockFunctionFacts) checkGuard(pc *passContext, d *ast.FuncDecl, dir *ast.Directive, exclusive bool, allowReturn bool) (string, functionGuardInfo, bool) {
	guardName, res, lockObj, ok := pc.resolveFunctionGuard(d, dir, allowReturn)
	if !ok {
		return "", functionGuardInfo{}, false
	}
	if fg, ok := lff.ExcludedOnEntry[guardName]; ok {
		if exclusive || !fg.Exclusive {
			pc.maybeFail(d.Pos(), "annotation %s cannot be both required and forbidden", guardName)
			return "", functionGuardInfo{}, false
		}
	}
	if _, ok := lff.HeldOnEntry[guardName]; ok {
		pc.maybeFail(d.Pos(), "annotation %s specified more than once, already required", guardName)
		return "", functionGuardInfo{}, false
	}
	if _, ok := lff.HeldOnExit[guardName]; ok {
		pc.maybeFail(d.Pos(), "annotation %s specified more than once, already acquired", guardName)
		return "", functionGuardInfo{}, false
	}
	if !exclusive && !pc.validateMutex(d.Pos(), lockObj, false /* exclusive */) {
		return "", functionGuardInfo{}, false
	}
	return guardName, functionGuardInfo{
		Resolver:  res,
		Exclusive: exclusive,
	}, true
}

func (lff *lockFunctionFacts) addExcludes(pc *passContext, d *ast.FuncDecl, dir *ast.Directive, exclusiveOnly bool) {
	guardName, res, _, ok := pc.resolveFunctionGuard(d, dir, false /* allowReturn */)
	if !ok {
		return
	}
	if _, ok := lff.ExcludedOnEntry[guardName]; ok {
		pc.maybeFail(d.Pos(), "annotation %s specified more than once, already forbidden", guardName)
		return
	}
	if fg, ok := lff.HeldOnEntry[guardName]; ok {
		if !exclusiveOnly || fg.Exclusive {
			pc.maybeFail(d.Pos(), "annotation %s cannot be both required and forbidden", guardName)
			return
		}
	}
	if lff.ExcludedOnEntry == nil {
		lff.ExcludedOnEntry = make(map[string]functionGuardInfo)
	}
	lff.ExcludedOnEntry[guardName] = functionGuardInfo{
		Resolver:  res,
		Exclusive: exclusiveOnly,
	}
}

// addGuardedBy adds a field to both HeldOnEntry and HeldOnExit.
func (lff *lockFunctionFacts) addGuardedBy(pc *passContext, d *ast.FuncDecl, dir *ast.Directive, exclusive bool) {
	if guardName, fg, ok := lff.checkGuard(pc, d, dir, exclusive, false /* allowReturn */); ok {
		if lff.HeldOnEntry == nil {
			lff.HeldOnEntry = make(map[string]functionGuardInfo)
		}
		if lff.HeldOnExit == nil {
			lff.HeldOnExit = make(map[string]functionGuardInfo)
		}
		lff.HeldOnEntry[guardName] = fg
		lff.HeldOnExit[guardName] = fg
	}
}

// addAcquires adds a field to HeldOnExit.
func (lff *lockFunctionFacts) addAcquires(pc *passContext, d *ast.FuncDecl, dir *ast.Directive, exclusive bool) {
	if guardName, fg, ok := lff.checkGuard(pc, d, dir, exclusive, true /* allowReturn */); ok {
		if lff.HeldOnExit == nil {
			lff.HeldOnExit = make(map[string]functionGuardInfo)
		}
		lff.HeldOnExit[guardName] = fg
	}
}

// addReleases adds a field to HeldOnEntry.
func (lff *lockFunctionFacts) addReleases(pc *passContext, d *ast.FuncDecl, dir *ast.Directive, exclusive bool) {
	if guardName, fg, ok := lff.checkGuard(pc, d, dir, exclusive, false /* allowReturn */); ok {
		if lff.HeldOnEntry == nil {
			lff.HeldOnEntry = make(map[string]functionGuardInfo)
		}
		lff.HeldOnEntry[guardName] = fg
	}
}

func fieldListEqual(left fieldList, right fieldList) bool {
	return slices.EqualFunc(left, right, fieldEntryEqual)
}

func aliasPathHasPtrOrIface(fl fieldList) bool {
	return slices.ContainsFunc(fl, func(entry fieldEntry) bool {
		_, ok := entry.(*fieldStructPtr)
		return ok
	})
}

type typeAlias struct {
	Left  fieldList
	Right fieldList
}

type lockTypeFacts struct {
	Aliases []typeAlias
}

// AFact implements analysis.Fact.AFact.
func (*lockTypeFacts) AFact() {}

func (ltf *lockTypeFacts) addTypeAlias(pc *passContext, ts *ast.TypeSpec, structType *types.Struct, dir *ast.Directive) {
	guardName := dir.Args
	args, err := dir.ParseArgs()
	if err != nil || len(args) != 2 {
		pc.maybeFail(ts.Pos(), "invalid annotation %s for alias: want two arguments", guardName)
		return
	}
	left, lerr := directives.ParseArgExpr(args[0])
	right, rerr := directives.ParseArgExpr(args[1])
	if lerr != nil || rerr != nil {
		pc.maybeFail(ts.Pos(), "invalid annotation %s for alias", guardName)
		return
	}
	if types.ExprString(left) == types.ExprString(right) {
		pc.maybeFail(ts.Pos(), "alias annotation %s refers to the same lock", guardName)
		return
	}

	leftFL, leftPrefixLens, leftObjs, ok := pc.resolveFieldPath(ts.Pos(), structType, left)
	if !ok {
		return
	}
	rightFL, rightPrefixLens, rightObjs, ok := pc.resolveFieldPath(ts.Pos(), structType, right)
	if !ok {
		return
	}

	leftObj := leftObjs[len(leftObjs)-1]
	rightObj := rightObjs[len(rightObjs)-1]
	if !pc.validateMutex(ts.Pos(), leftObj, true /* exclusive */) {
		return
	}
	if !pc.validateMutex(ts.Pos(), rightObj, true /* exclusive */) {
		return
	}
	if !aliasPathHasPtrOrIface(leftFL) && !aliasPathHasPtrOrIface(rightFL) {
		pc.maybeFail(ts.Pos(), "alias annotation %s requires a pointer or interface lock", guardName)
		return
	}

	min := slices.Min([]int{len(leftPrefixLens), len(rightPrefixLens)})
	for i := -1; i < min; i++ {
		var aliases []typeAlias
		var leftSuffix fieldList
		var rightSuffix fieldList
		if i == -1 {
			aliases = ltf.Aliases
			leftSuffix = leftFL
			rightSuffix = rightFL
		} else {
			leftPrefix := leftFL[:leftPrefixLens[i]]
			rightPrefix := rightFL[:rightPrefixLens[i]]
			if !fieldListEqual(leftPrefix, rightPrefix) {
				break
			}
			leftSuffix = leftFL[leftPrefixLens[i]:]
			rightSuffix = rightFL[rightPrefixLens[i]:]
			var nestedFacts lockTypeFacts
			pc.importLockTypeFacts(leftObjs[i].Type(), &nestedFacts)
			aliases = nestedFacts.Aliases
		}
		for _, alias := range aliases {
			redundant := false
			redundant = redundant || (fieldListEqual(alias.Left, leftSuffix) && fieldListEqual(alias.Right, rightSuffix))
			redundant = redundant || (fieldListEqual(alias.Left, rightSuffix) && fieldListEqual(alias.Right, leftSuffix))
			if redundant {
				pc.maybeFail(ts.Pos(), "alias annotation %s is redundant", guardName)
				return
			}
		}
	}

	ltf.Aliases = append(ltf.Aliases, typeAlias{
		Left:  leftFL,
		Right: rightFL,
	})
}

// fieldEntryFor returns the fieldList value for the given object.
func (pc *passContext) fieldEntryFor(fieldObj types.Object, index int) fieldEntry {
	// Return the resolution path.
	switch types.Unalias(fieldObj.Type()).Underlying().(type) {
	case *types.Pointer, *types.Interface:
		return &fieldStructPtr{Field: index}
	default:
		return &fieldStruct{Field: index}
	}
}

var (
	mutexRE   = regexp.MustCompile(".*Mutex")
	rwMutexRE = regexp.MustCompile(".*RWMutex")
	lockerRE  = regexp.MustCompile(".*sync.Locker")
)

type lockKind interface {
	isLockKind()
}

type lockKindMutex struct{}

func (*lockKindMutex) isLockKind() {}

type lockKindRWMutex struct{}

func (*lockKindRWMutex) isLockKind() {}

// lockKind validates the mutex type and returns its kind.
//
// This function returns nil iff obj is not a supported lock and reports an
// error at the given position.
func (pc *passContext) lockKind(pos token.Pos, obj types.Object) lockKind {
	// Check that it is indeed a mutex.
	s := obj.Type().String()
	switch {
	case rwMutexRE.MatchString(s):
		return &lockKindRWMutex{}
	case mutexRE.MatchString(s), lockerRE.MatchString(s):
		return &lockKindMutex{}
	default:
		// Not a mutex at all?
		pc.maybeFail(pos, "field %s is not a Mutex or an RWMutex", obj.Name())
		return nil
	}
}

// validateMutex validates the mutex type.
//
// This function returns true iff the object is a valid mutex with an error
// reported at the given position if necessary.
func (pc *passContext) validateMutex(pos token.Pos, obj types.Object, exclusive bool) bool {
	kind := pc.lockKind(pos, obj)
	switch kind.(type) {
	case nil:
		return false
	case *lockKindMutex:
		// If we require a non-exclusive hold, this must be a RWMutex.
		if !exclusive {
			pc.maybeFail(pos, "field %s must be a RWMutex", obj.Name())
			return false
		}
	case *lockKindRWMutex:
	default:
		panic(fmt.Sprintf("unknown lock kind: %T", kind))
	}
	return true
}

// resolveFieldPath resolves expr as a path of fields selected from
// structType. It returns the fieldList for the whole path, the length of the
// fieldList after each name, and the field each name denotes.
func (pc *passContext) resolveFieldPath(pos token.Pos, structType *types.Struct, expr ast.Expr) (fieldList, []int, []types.Object, bool) {
	steps, err := directives.ResolvePath(pc.pass.Fset, nil, structType, expr)
	if err != nil {
		if n := len(steps); n > 0 {
			if _, ok := resolveStruct(steps[n-1].Field.Type()); !ok {
				// N.B. This is associated with the original position.
				pc.maybeFail(pos, "field %s expected to be struct", steps[n-1].Name.Name)
			}
		}
		return nil, nil, nil, false
	}
	fl, prefixLens := pc.fieldListFor(structType, steps)
	var objs []types.Object
	for _, step := range steps {
		objs = append(objs, step.Field)
	}
	return fl, prefixLens, objs, true
}

// fillLockGuardFacts fills the facts with guard information.
//
// guard handles a guard directive.
func (pc *passContext) fillLockGuardFacts(obj types.Object, anns []annotation, guard func(*ast.Directive), lgf *lockGuardFacts) {
	{
		pc.extractAnnotations(anns, map[string]func(annotation){
			"readany": func(an annotation) {
				if field, ok := obj.(*types.Var); !ok || !field.IsField() {
					pc.maybeFail(obj.Pos(), "checklocksreadany is only valid on fields")
					return
				}
				if an.arg != "" {
					pc.maybeFail(obj.Pos(), "checklocksreadany does not take arguments")
					return
				}
				if lgf.ReadAny {
					pc.maybeFail(obj.Pos(), "checklocksreadany specified more than once")
				}
				lgf.ReadAny = true
			},
			"atomic": func(annotation) {
				switch lgf.AtomicDisposition {
				case atomicRequired:
					pc.maybeFail(obj.Pos(), "annotation is redundant, already atomic required")
				case atomicIgnore:
					pc.maybeFail(obj.Pos(), "annotation is contradictory, already atomic ignored")
				}
				lgf.AtomicDisposition = atomicRequired
			},
			"ignore": func(annotation) {
				switch lgf.AtomicDisposition {
				case atomicIgnore:
					pc.maybeFail(obj.Pos(), "annotation is redundant, already atomic ignored")
				case atomicRequired:
					pc.maybeFail(obj.Pos(), "annotation is contradictory, already atomic required")
				}
				lgf.AtomicDisposition = atomicIgnore
			},
			"guard": func(an annotation) { guard(an.dir) },
			// N.B. We support only the vanilla annotation on
			// individual fields. If the field is a read lock, then
			// we will allow read access by default.
			"read": func(an annotation) {
				pc.maybeFail(obj.Pos(), "annotation %s not legal on fields", an.arg)
			},
		})
	}
}

// exportLockGuardFacts validates and exports facts after all declaration comments are read.
func (pc *passContext) exportLockGuardFacts(obj types.Object, lgf *lockGuardFacts) {
	if lgf.ReadAny {
		if len(lgf.GuardedBy) == 0 {
			pc.maybeFail(obj.Pos(), "checklocksreadany requires at least one checklocks guard")
			lgf.ReadAny = false
		}
		if lgf.AtomicDisposition == atomicIgnore {
			pc.maybeFail(obj.Pos(), "checklocksreadany cannot be combined with checklocksignore")
			lgf.ReadAny = false
		}
	}
	// Save only if there is something meaningful.
	if len(lgf.GuardedBy) > 0 || lgf.AtomicDisposition != atomicDisallow {
		pc.pass.ExportObjectFact(obj, lgf)
	}
}

// structLockGuardFacts finds all relevant guard information for structures.
func (pc *passContext) structLockGuardFacts(structType *types.Struct, ss *ast.StructType) {
	fieldIndex := 0
	for _, field := range ss.Fields.List {
		// One AST declaration can expand to multiple struct fields. Embedded
		// fields have no names but still occupy one position.
		for range max(1, len(field.Names)) {
			fieldObj := structType.Field(fieldIndex)
			fieldIndex++
			var lgf lockGuardFacts
			guard := func(d *ast.Directive) { pc.fieldGuardDirective(ss, fieldObj, d, &lgf) }
			pc.fillLockGuardFacts(fieldObj, pc.annotations(field), guard, &lgf)
			pc.exportLockGuardFacts(fieldObj, &lgf)
		}
	}
}

// globalLockGuardFacts finds all relevant guard information for globals.
func (pc *passContext) globalLockGuardFacts(vs *ast.ValueSpec, decl *ast.GenDecl) {
	for _, name := range vs.Names {
		if name.Name == "_" {
			continue
		}
		var lgf lockGuardFacts
		obj := pc.pass.TypesInfo.ObjectOf(name)
		guard := func(d *ast.Directive) { pc.globalGuardDirective(vs, obj, d, &lgf) }
		pc.fillLockGuardFacts(obj, pc.annotations(decl, vs), guard, &lgf)
		pc.exportLockGuardFacts(obj, &lgf)
	}
}

// resolveFunctionGuard resolves the guard in the directive d on the
// function fd. The guard's root may be the receiver, a parameter, a named
// result (if allowReturn is true) or a package-level variable.
//
// This function reports errors directly, but does not impose any lock-mode
// requirements (e.g. RWMutex-only for non-exclusive holds).
func (pc *passContext) resolveFunctionGuard(fd *ast.FuncDecl, d *ast.Directive, allowReturn bool) (string, functionGuardResolver, types.Object, bool) {
	pos := fd.Pos()
	expr, err := directives.ParseArgsExpr(*d)
	if err != nil {
		pc.maybeFail(pos, "invalid annotation %q: %v", d.Args, err)
		return "", nil, nil, false
	}
	gp, rootErr, err := pc.resolveGuard(fd, expr)
	if err != nil {
		pc.maybeFail(pos, "name %s does not resolve to a field: %v", gp.name, err)
		return "", nil, nil, false
	}
	var res functionGuardResolver
	if rootErr == nil {
		sig := pc.pass.TypesInfo.Defs[fd.Name].(*types.Func).Signature()
		var params []*types.Var
		if sig.Recv() != nil {
			params = append(params, sig.Recv())
		}
		for i := range sig.Params().Len() {
			params = append(params, sig.Params().At(i))
		}
		if i := slices.Index(params, gp.root); i >= 0 {
			res = &parameterGuard{Index: i, FieldList: gp.fl}
		} else if i := tupleIndex(sig.Results(), gp.root); i >= 0 && allowReturn {
			res = &returnGuard{Index: i, FieldList: gp.fl, NeedsExtract: sig.Results().Len() > 1}
		} else if isPackageLevel(gp.root) {
			res = globalGuardFor(gp)
		}
	}
	if res == nil {
		pc.maybeFail(pos, "annotation %s does not have a match any parameter, return value or global", gp.name)
		return "", nil, nil, false
	}
	if pc.lockKind(pos, gp.lock) == nil {
		return "", nil, nil, false
	}
	return gp.name, res, gp.lock, true
}

// tupleIndex returns the index of v in t, or -1.
func tupleIndex(t *types.Tuple, v *types.Var) int {
	for i := range t.Len() {
		if t.At(i) == v {
			return i
		}
	}
	return -1
}

// functionFacts exports relevant function findings.
func (pc *passContext) functionFacts(d *ast.FuncDecl) {
	// Extract guard information.
	anns := pc.annotations(d)
	if len(anns) == 0 {
		return
	}
	var lff lockFunctionFacts
	{
		pc.extractAnnotations(anns, map[string]func(annotation){
			"ignore": func(annotation) {
				// Note that this applies to all atomic
				// analysis as well. There is no provided way
				// to selectively ignore only lock analysis or
				// atomic analysis, as we expect this use to be
				// extremely rare.
				lff.Ignore = true
			},
			"readany":      func(annotation) { pc.maybeFail(d.Pos(), "checklocksreadany is only valid on fields") },
			"guard":        func(an annotation) { lff.addGuardedBy(pc, d, an.dir, true /* exclusive */) },
			"read":         func(an annotation) { lff.addGuardedBy(pc, d, an.dir, false /* exclusive */) },
			"acquire":      func(an annotation) { lff.addAcquires(pc, d, an.dir, true /* exclusive */) },
			"acquireread":  func(an annotation) { lff.addAcquires(pc, d, an.dir, false /* exclusive */) },
			"release":      func(an annotation) { lff.addReleases(pc, d, an.dir, true /* exclusive */) },
			"releaseread":  func(an annotation) { lff.addReleases(pc, d, an.dir, false /* exclusive */) },
			"exclude":      func(an annotation) { lff.addExcludes(pc, d, an.dir, false /* exclusiveOnly */) },
			"excludewrite": func(an annotation) { lff.addExcludes(pc, d, an.dir, true /* exclusiveOnly */) },
		})
	}

	// Export the function facts if there is anything to save.
	if lff.Ignore || len(lff.HeldOnEntry) > 0 || len(lff.HeldOnExit) > 0 || len(lff.ExcludedOnEntry) > 0 {
		funcObj := pc.pass.TypesInfo.Defs[d.Name].(*types.Func)
		pc.pass.ExportObjectFact(funcObj, &lff)
	}
}

func (pc *passContext) typeAliasFacts(ts *ast.TypeSpec, decl *ast.GenDecl) {
	var ltf lockTypeFacts
	structType, ok := resolveStruct(pc.pass.TypesInfo.TypeOf(ts.Name))
	{
		{
			pc.extractAnnotations(pc.annotations(ts, decl), map[string]func(annotation){
				"readany": func(annotation) { pc.maybeFail(ts.Pos(), "checklocksreadany is only valid on fields") },
				"alias": func(an annotation) {
					if !ok {
						pc.maybeFail(ts.Pos(), "annotation %s is only valid on struct types", an.arg)
						return
					}
					ltf.addTypeAlias(pc, ts, structType, an.dir)
				},
			})
		}
	}

	if len(ltf.Aliases) > 0 {
		typeObj := pc.pass.TypesInfo.Defs[ts.Name].(*types.TypeName)
		pc.pass.ExportObjectFact(typeObj, &ltf)
	}
}

func init() {
	gob.Register((*returnGuard)(nil))
	gob.Register((*globalGuard)(nil))
	gob.Register((*parameterGuard)(nil))
	gob.Register((*fieldGuard)(nil))
	gob.Register((*fieldStructPtr)(nil))
	gob.Register((*fieldStruct)(nil))
}
