// Copyright 2021 The gVisor Authors.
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

package test

import (
	"sync"

	"gvisor.dev/gvisor/tools/checklocks/testnew/crosspkg"
)

// oneReadGuardStruct has one read-guarded field.
type oneReadGuardStruct struct {
	mu sync.RWMutex
	//checklocks:guard mu
	guardedField int
}

func testRWAccessValidRead(tc *oneReadGuardStruct) {
	tc.mu.Lock()
	_ = tc.guardedField
	tc.mu.Unlock()
	tc.mu.RLock()
	_ = tc.guardedField
	tc.mu.RUnlock()
}

func testRWAccessValidWrite(tc *oneReadGuardStruct) {
	tc.mu.Lock()
	tc.guardedField = 1
	tc.mu.Unlock()
}

func testRWAccessInvalidWrite(tc *oneReadGuardStruct) {
	tc.guardedField = 2 //checklocks:fail
	tc.mu.RLock()
	tc.guardedField = 2 //checklocks:fail
	tc.mu.RUnlock()
}

func testRWAccessInvalidRead(tc *oneReadGuardStruct) {
	_ = tc.guardedField //checklocks:fail
}

//checklocks:excludewrite tc.mu
func testRWExcludeWrite(tc *oneReadGuardStruct) {
}

func testRWExcludeWriteSatisfied(tc *oneReadGuardStruct) {
	tc.mu.RLock()
	testRWExcludeWrite(tc)
	tc.mu.RUnlock()
}

func testRWExcludeWriteViolated(tc *oneReadGuardStruct) {
	tc.mu.Lock()
	testRWExcludeWrite(tc) //checklocks:fail
	tc.mu.Unlock()
}

func testReadAnyGuards(tc *crosspkg.ReadAnyGuard[int]) {
	_ = tc.Value //checklocks:fail at least one
	tc.Mu.Lock()
	_ = tc.Value
	tc.Value = 1 //checklocks:fail OtherMu
	tc.Mu.Unlock()

	tc.OtherMu.RLock()
	_ = tc.Value
	tc.Value = 2 //checklocks:fail access, Mu|access, OtherMu
	tc.OtherMu.RUnlock()

	tc.Mu.Lock()
	tc.OtherMu.RLock()
	tc.Value = 3 //checklocks:fail OtherMu
	tc.OtherMu.RUnlock()
	tc.OtherMu.Lock()
	tc.Value = 4
	tc.OtherMu.Unlock()
	tc.Mu.Unlock()
}

type invalidReadAnyGuards struct {
	mu sync.Mutex

	//checklocks:readany
	unguarded int //checklocks:fail requires at least one

	//checklocks:guard mu
	//checklocks:readany
	//checklocks:readany
	duplicate int //checklocks:fail specified more than once

	//checklocks:guard mu
	//checklocks:readany mu
	argument int //checklocks:fail does not take arguments

	//checklocks:guard mu
	//checklocks:readany
	//checklocks:ignore
	ignored int //checklocks:fail cannot be combined
}

//checklocks:readany
func invalidReadAnyFunction() {} //checklocks:fail only valid on fields

var (
	//checklocks:readany
	invalidReadAnyGlobal int //checklocks:fail only valid on fields
)

func testReadAnyIndirectWrites(tc *crosspkg.ReadAnyGuard[struct{ member int }]) {
	tc.Mu.Lock()
	tc.Value.member = 1             //checklocks:fail OtherMu
	mutateReadAny(&tc.Value.member) //checklocks:fail OtherMu
	tc.OtherMu.RLock()
	tc.Value.member = 2 //checklocks:fail OtherMu
	tc.OtherMu.RUnlock()
	tc.Mu.Unlock()
}

func mutateReadAny(p *int) {
	*p = 1
}

//checklocks:readany
type invalidReadAnyType int //checklocks:fail only valid on fields

// A modifier may precede a guard in the field's trailing comment.
type readAnyTrailingGuard struct {
	mu sync.Mutex

	//checklocks:readany
	value int //checklocks:guard mu
}

//checklocks:readany
var invalidStandaloneReadAny int //checklocks:fail only valid on fields

func testReadAnyRetainedAddress(tc *crosspkg.ReadAnyGuard[int]) {
	tc.Mu.Lock()
	p := &tc.Value //checklocks:fail OtherMu
	tc.Mu.Unlock()
	_ = *p

	// An immediate first load must not authorize a later unlocked load.
	tc.Mu.Lock()
	p = &tc.Value //checklocks:fail OtherMu
	_ = *p
	tc.Mu.Unlock()
	_ = *p
}

//checklocks:read tc.OtherMu
func testReadAnyPrecondition(tc *crosspkg.ReadAnyGuard[int]) int {
	return tc.Value
}

type groupedReadAnyGuards struct {
	// The fixture acquires otherMu only while mu is held.
	mu, otherMu sync.Mutex //checklocks:fail may require checklocks annotation for mu

	//checklocks:guard mu
	//checklocks:guard otherMu
	//checklocks:readany
	first, second int

	//checklocks:guard mu
	last int
}

func testGroupedReadAnyGuards(tc *groupedReadAnyGuards) {
	tc.first = 1  //checklocks:fail access, mu|access, otherMu
	tc.second = 2 //checklocks:fail access, mu|access, otherMu
	tc.last = 3   //checklocks:fail access, mu
	tc.mu.Lock()
	_ = tc.first
	_ = tc.second
	tc.last = 3
	tc.otherMu.Lock()
	tc.first = 1
	tc.second = 2
	tc.otherMu.Unlock()
	tc.mu.Unlock()
}
