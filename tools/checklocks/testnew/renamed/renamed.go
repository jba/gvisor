//go:directive cl gvisor.dev/gvisor/tools/checklocks

// Package renamed tests a renamed checklocks prefix.
package renamed

import "sync"

type s struct {
	mu sync.Mutex
	//cl:guard mu
	x int
	//checklocks:guard mu
	y int // not guarded: checklocks is not this file's prefix
	// +checklocks:mu
	z int // the old form is unaffected
}

func f(v *s) {
	v.x = 1 //cl:fail
	v.y = 1
	v.z = 1 //cl:fail
}
