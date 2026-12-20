package channel

import (
	"reflect"

	"gvisor.dev/gvisor/pkg/sync"
	"gvisor.dev/gvisor/pkg/sync/locking"
)

// RWMutex is sync.RWMutex with the correctness validator.
type queueRWMutex struct {
	mu sync.RWMutex
}

// lockNames is a list of user-friendly lock names.
// Populated in init.
var queuelockNames []string

// lockNameIndex is used as an index passed to NestedLock and NestedUnlock,
// referring to an index within lockNames.
// Values are specified using the "consts" field of go_template_instance.
type queuelockNameIndex int

// DO NOT REMOVE: The following function automatically replaced with lock index constants.
// LOCK_NAME_INDEX_CONSTANTS
const ()

// Lock locks m.
//
//checklocks:ignore
func (m *queueRWMutex) Lock() {
	locking.AddGLock(queueprefixIndex, -1) // escapes: lockdep.
	m.mu.Lock()
}

// NestedLock locks m knowing that another lock of the same type is held.
//
//checklocks:ignore
func (m *queueRWMutex) NestedLock(i queuelockNameIndex) {
	locking.AddGLock(queueprefixIndex, int(i)) // escapes: lockdep.
	m.mu.Lock()
}

// Unlock unlocks m.
//
//checklocks:ignore
func (m *queueRWMutex) Unlock() {
	m.mu.Unlock()
	locking.DelGLock(queueprefixIndex, -1) // escapes: lockdep.
}

// NestedUnlock unlocks m knowing that another lock of the same type is held.
//
//checklocks:ignore
func (m *queueRWMutex) NestedUnlock(i queuelockNameIndex) {
	m.mu.Unlock()
	locking.DelGLock(queueprefixIndex, int(i)) // escapes: lockdep.
}

// RLock locks m for reading.
//
//checklocks:ignore
func (m *queueRWMutex) RLock() {
	locking.AddGLock(queueprefixIndex, -1) // escapes: lockdep.
	m.mu.RLock()
}

// NestedRLock locks m for reading knowing that another lock of the same type is held.
//
//checklocks:ignore
func (m *queueRWMutex) NestedRLock(i queuelockNameIndex) {
	locking.AddGLock(queueprefixIndex, int(i)) // escapes: lockdep.
	m.mu.RLock()
}

// RUnlock undoes a single RLock call.
//
//checklocks:ignore
func (m *queueRWMutex) RUnlock() {
	m.mu.RUnlock()
	locking.DelGLock(queueprefixIndex, -1) // escapes: lockdep.
}

// NestedRUnlock undoes a single NestedRLock call.
//
//checklocks:ignore
func (m *queueRWMutex) NestedRUnlock(i queuelockNameIndex) {
	m.mu.RUnlock()
	locking.DelGLock(queueprefixIndex, int(i)) // escapes: lockdep.
}

// RLockBypass locks m for reading without executing the validator.
//
//checklocks:ignore
func (m *queueRWMutex) RLockBypass() {
	m.mu.RLock()
}

// RUnlockBypass undoes a single RLockBypass call.
//
//checklocks:ignore
func (m *queueRWMutex) RUnlockBypass() {
	m.mu.RUnlock()
}

// DowngradeLock atomically unlocks rw for writing and locks it for reading.
//
//checklocks:ignore
func (m *queueRWMutex) DowngradeLock() {
	m.mu.DowngradeLock()
}

var queueprefixIndex *locking.MutexClass

// DO NOT REMOVE: The following function is automatically replaced.
func queueinitLockNames() {}

func init() {
	queueinitLockNames()
	queueprefixIndex = locking.NewMutexClass(reflect.TypeFor[queueRWMutex](), queuelockNames)
}
