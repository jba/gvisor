// Copyright 2022 The gVisor Authors.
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

// Package crosspkg is a second package for testing.
package crosspkg

import (
	"sync"

	atomicfields "gvisor.dev/gvisor/tools/checklocks/testnew/atomic"
)

var (
	//checklocks:guard FooMu
	Foo   int
	FooMu sync.Mutex
)

// StandaloneFoo is a guarded global declared outside a var block.
//
//checklocks:guard FooMu
var StandaloneFoo int

// GenericGuard is a generic type with a guarded field. This is used to verify
// that facts exported by this package are correctly imported when another
// package instantiates GenericGuard[T].
type GenericGuard[T any] struct {
	Mu sync.Mutex
	//checklocks:guard Mu
	Value T
}

// ReadAnyGuard allows readers to hold either mutex; writers need both.
type ReadAnyGuard[T any] struct {
	Mu      sync.Mutex
	OtherMu sync.RWMutex

	//checklocks:guard Mu
	//checklocks:guard OtherMu
	Value T //checklocks:readany
}

// Do not import sync/atomic or gvisor.dev/gvisor/pkg/atomicbitops here: their
// methods must be resolved from type information for a transitive dependency,
// not a direct SSA import.
func readIndirectAtomics(v *atomicfields.Values) {
	_ = atomicfields.Load(&v.Raw) //checklocks:fail non-atomic function
	_ = v.Standard.Load()
	_ = v.Bitops.Load()
	v.Standard.Store(nil)
	v.Bitops.Store(1)
	_ = v.Bitops.RacyLoad() //checklocks:fail non-atomic operation
	// A method expression forces an SSA wrapper instead of selecting the
	// embedded field directly, as an ordinary promoted call would.
	_ = (*atomicfields.WrappedAtomic).Load(&v.Promoted) //checklocks:fail shared function or wrapper

	v.Mu.Lock()
	_ = v.Mixed.RacyLoad()
	v.Mu.Unlock()
}

// Keep the lock/unlock functions out of line so importers do not need these
// private globals for inlined calls. Their guards still cross the package
// boundary.
var globalMu sync.Mutex

// The fixture always acquires globalMu before globalStruct.mu, so inference
// also reports the nested lock as guarded.
var globalStruct struct { //checklocks:fail may require checklocks annotation for globalMu
	mu sync.Mutex //checklocks:fail may require checklocks annotation for globalMu
}

// LockPrivate acquires both private locks.
//
//checklocks:acquire globalMu
//checklocks:acquire globalStruct.mu
//
//go:noinline
func LockPrivate() {
	globalMu.Lock()
	globalStruct.mu.Lock()
}

// UnlockPrivate releases both private locks.
//
//checklocks:release globalMu
//checklocks:release globalStruct.mu
//
//go:noinline
func UnlockPrivate() {
	globalStruct.mu.Unlock()
	globalMu.Unlock()
}

// RequirePrivate requires both private locks.
//
//checklocks:guard globalMu
//checklocks:guard globalStruct.mu
func RequirePrivate() {}

// ExcludePrivate excludes both private locks.
//
//checklocks:exclude globalMu
//checklocks:exclude globalStruct.mu
func ExcludePrivate() {}

// IndirectValues exposes methods without importing their defining package.
type IndirectValues = atomicfields.Values

var privateFieldMu sync.Mutex

var privateFieldStruct struct {
	mu sync.Mutex
}

var (
	//checklocks:guard privateFieldMu
	PrivateValue int
)

// PrivateState exposes a field protected by a private global's mutex field.
type PrivateState struct {
	//checklocks:guard privateFieldStruct.mu
	Value int
}

// LockPrivateField acquires the private global mutex.
// Keep acquisition and release out of line so export data does not include
// the private globals merely because an importer might inline these bodies.
//
//checklocks:acquire privateFieldMu
//
//go:noinline
func LockPrivateField() { privateFieldMu.Lock() }

// UnlockPrivateField releases the private global mutex.
//checklocks:release privateFieldMu
//
//go:noinline
func UnlockPrivateField() { privateFieldMu.Unlock() }

// RequirePrivateField requires the private global mutex to be held.
//checklocks:guard privateFieldMu
func RequirePrivateField() {}

// ExcludePrivateField requires the private global mutex not to be held.
//checklocks:exclude privateFieldMu
func ExcludePrivateField() {}

// LockPrivateStruct acquires the mutex in the private global struct.
//checklocks:acquire privateFieldStruct.mu
//
//go:noinline
func LockPrivateStruct() { privateFieldStruct.mu.Lock() }

// UnlockPrivateStruct releases the mutex in the private global struct.
//checklocks:release privateFieldStruct.mu
//
//go:noinline
func UnlockPrivateStruct() { privateFieldStruct.mu.Unlock() }

// RequirePrivateStruct requires the private struct's mutex to be held.
//checklocks:guard privateFieldStruct.mu
func RequirePrivateStruct() {}

// ExcludePrivateStruct requires the private struct's mutex not to be held.
//checklocks:exclude privateFieldStruct.mu
func ExcludePrivateStruct() {}
