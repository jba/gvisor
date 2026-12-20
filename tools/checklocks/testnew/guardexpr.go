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

package test

import (
	"sync"

	"gvisor.dev/gvisor/tools/checklocks/testnew/crosspkg"
)

// Tests of //checklocks:guard EXPR on struct fields, which is
// type-checked by directives.CheckFieldExpr.

var shadowMu sync.Mutex

type guardInner struct {
	innerMu sync.Mutex
}

type guardExprStruct struct {
	guardInner
	mu       sync.Mutex
	shadowMu sync.Mutex // shadows the global
	ptr      *guardInner

	//checklocks:guard (mu)
	paren int
	//checklocks:guard innerMu
	promoted int
	//checklocks:guard guardInner.innerMu
	explicit int
	//checklocks:guard ptr.innerMu
	viaPtr int
	//checklocks:guard shadowMu
	shadowed int
	//checklocks:guard crosspkg.FooMu
	imported int

	//checklocks:guard nosuch
	undefined int //checklocks:fail undefined: nosuch
	//checklocks:guard mu.nosuch
	badSel int //checklocks:fail nosuch undefined
	//checklocks:guard ptr
	notMutex int //checklocks:fail is not a Mutex
	//checklocks:guard mu.Lock
	method int //checklocks:fail
	//checklocks:guard mu +
	syntax int //checklocks:fail invalid guard
	//checklocks:guard sync.Mutex{}
	notPath int //checklocks:fail is not a field or variable
	//checklocks:guard mu
	//checklocks:guard (mu)
	twice int //checklocks:fail specified more than once
}

func testGuardExprValid(g *guardExprStruct) {
	g.mu.Lock()
	g.paren = 1
	g.mu.Unlock()

	g.innerMu.Lock()
	g.promoted = 1
	g.explicit = 1
	g.innerMu.Unlock()

	g.ptr.innerMu.Lock()
	g.viaPtr = 1
	g.ptr.innerMu.Unlock()

	g.shadowMu.Lock()
	g.shadowed = 1
	g.shadowMu.Unlock()

	crosspkg.FooMu.Lock()
	g.imported = 1
	crosspkg.FooMu.Unlock()
}

func testGuardExprInvalid(g *guardExprStruct) {
	g.paren = 1    //checklocks:fail
	g.promoted = 1 //checklocks:fail
	g.viaPtr = 1   //checklocks:fail

	// The field, not the global, guards shadowed.
	shadowMu.Lock()
	g.shadowed = 1 //checklocks:fail
	shadowMu.Unlock()

	g.imported = 1 //checklocks:fail
}
