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

import "sync"

//checklocks:alias inner.mu mu
type aliasOuter struct {
	mu    sync.Mutex
	inner aliasInner

	//checklocks:guard inner.mu
	guardedField int
}

func testTypeAliasValid(a *aliasOuter) {
	a.mu.Lock()
	a.guardedField = 1
	a.mu.Unlock()
}

func testTypeAliasInvalid(a *aliasOuter) {
	a.guardedField = 1 //checklocks:fail
}

type aliasInner struct {
	mu *sync.Mutex
}

//checklocks:alias inner.mu mu
type aliasInnerNested struct {
	mu    sync.Mutex
	inner aliasInner
}

//checklocks:alias inner.mu mu
//checklocks:alias inner.mu mu
type aliasDuplicateExact struct { //checklocks:fail is redundant
	mu    sync.Mutex
	inner aliasInner
}

//checklocks:alias inner.mu mu
//checklocks:alias mu inner.mu
type aliasDuplicateSwapped struct { //checklocks:fail is redundant
	mu    sync.Mutex
	inner aliasInner
}

//checklocks:alias inner.mu mu
type aliasNonStructField struct { //checklocks:fail expected to be struct
	mu    sync.Mutex
	inner int
}

//checklocks:alias mu mu
type aliasSameLock struct { //checklocks:fail refers to the same lock
	mu sync.Mutex
}

//checklocks:alias mu inner.mu
type aliasRequiresPointer struct { //checklocks:fail requires a pointer or interface lock
	mu    sync.Mutex
	inner struct{ mu sync.Mutex }
}

//checklocks:alias mu
type aliasInvalidFormat struct { //checklocks:fail invalid annotation
	mu sync.Mutex
}

//checklocks:alias mu other.mu
type aliasNonStructType int //checklocks:fail only valid on struct types

//checklocks:alias inner.inner.mu inner.mu
type aliasRedundantNested struct { //checklocks:fail is redundant
	inner aliasInnerNested
}

type aliasEndpoint struct {
	mu sync.Mutex
}

type aliasSender struct {
	ep *aliasEndpoint
}

//checklocks:alias snd.ep.mu ep.mu
type aliasReceiver struct {
	ep  *aliasEndpoint
	snd aliasSender
}

//checklocks:alias rc.snd.ep.mu rc.ep.mu
type aliasRedundantDeep struct { //checklocks:fail is redundant
	rc aliasReceiver
}

//checklocks:alias inner.mu mu
type aliasRWOuter struct {
	mu    sync.RWMutex
	inner struct{ mu *sync.RWMutex }
}

//checklocks:guard mu
func aliasRequireWrite(mu *sync.RWMutex) {}

//checklocks:read mu
func aliasRequireRead(mu *sync.RWMutex) {}

// A read lock must retain its mode when reached through a type alias.
//
//checklocks:read a.mu
func testAliasReadMode(a *aliasRWOuter) {
	aliasRequireRead(a.inner.mu)
	aliasRequireWrite(a.inner.mu) //checklocks:fail must hold mu exclusively
}

//checklocks:guard a.mu
func testAliasWriteMode(a *aliasRWOuter) {
	aliasRequireRead(a.inner.mu)
	aliasRequireWrite(a.inner.mu)
}

func testAliasUnlocked(a *aliasRWOuter) {
	aliasRequireRead(a.inner.mu) //checklocks:fail must hold mu non-exclusively
}

//checklocks:alias inner.mu mu
type aliasBranchOuter struct {
	mu sync.RWMutex

	//checklocks:guard mu
	inner *aliasBranchInner
}

//checklocks:alias mu outer.mu
type aliasBranchInner struct {
	mu    *sync.RWMutex
	outer *aliasBranchOuter
}

// Visiting the inner type discovers the reverse alias, which can change the
// held mutex's representative without changing its identity.
func visitAliasBranchInner(inner *aliasBranchInner) {}

//checklocks:guard a.mu
//checklocks:guard b.mu
func testAliasBranchSameLock(a, b *aliasBranchOuter, visit bool) {
	if !visit {
		return
	}
	visitAliasBranchInner(a.inner)
}

// The negative cases return values so exit diagnostics have positions distinct
// from the incompatible-state diagnostic at the function declaration.
//
//checklocks:guard a.mu
func testAliasBranchWrongMode(a *aliasBranchOuter, visit bool) bool { //checklocks:fail incompatible return states
	if !visit {
		return false
	}
	visitAliasBranchInner(a.inner)
	a.mu.Unlock()
	a.mu.RLock()
	return true //checklocks:fail not held exclusively
}

//checklocks:guard a.mu
//checklocks:guard b.mu
func testAliasBranchWrongOwner(a, b, c *aliasBranchOuter, visit bool) bool { //checklocks:fail incompatible return states
	if !visit {
		return false
	}
	visitAliasBranchInner(a.inner)
	b.mu.Unlock()
	c.mu.Lock()
	return true //checklocks:fail not held exclusively
}

//checklocks:guard a.mu
func testAliasBranchExtraLock(a, b *aliasBranchOuter, visit bool) bool { //checklocks:fail incompatible return states
	if !visit {
		return false
	}
	visitAliasBranchInner(a.inner)
	b.mu.Lock()
	return true //checklocks:fail return with unexpected locks held
}
