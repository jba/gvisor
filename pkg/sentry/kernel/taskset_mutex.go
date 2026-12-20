package kernel

import (
	"reflect"

	"gvisor.dev/gvisor/pkg/sync"
	"gvisor.dev/gvisor/pkg/sync/locking"
)

// RWMutex is sync.RWMutex with the correctness validator.
type taskSetRWMutex struct {
	mu sync.RWMutex
}

// lockNames is a list of user-friendly lock names.
// Populated in init.
var taskSetlockNames []string

// lockNameIndex is used as an index passed to NestedLock and NestedUnlock,
// referring to an index within lockNames.
// Values are specified using the "consts" field of go_template_instance.
type taskSetlockNameIndex int

// DO NOT REMOVE: The following function automatically replaced with lock index constants.
// LOCK_NAME_INDEX_CONSTANTS
const ()

// Lock locks m.
//
//checklocks:ignore
func (m *taskSetRWMutex) Lock() {
	locking.AddGLock(taskSetprefixIndex, -1) // escapes: lockdep.
	m.mu.Lock()
}

// NestedLock locks m knowing that another lock of the same type is held.
//
//checklocks:ignore
func (m *taskSetRWMutex) NestedLock(i taskSetlockNameIndex) {
	locking.AddGLock(taskSetprefixIndex, int(i)) // escapes: lockdep.
	m.mu.Lock()
}

// Unlock unlocks m.
//
//checklocks:ignore
func (m *taskSetRWMutex) Unlock() {
	m.mu.Unlock()
	locking.DelGLock(taskSetprefixIndex, -1) // escapes: lockdep.
}

// NestedUnlock unlocks m knowing that another lock of the same type is held.
//
//checklocks:ignore
func (m *taskSetRWMutex) NestedUnlock(i taskSetlockNameIndex) {
	m.mu.Unlock()
	locking.DelGLock(taskSetprefixIndex, int(i)) // escapes: lockdep.
}

// RLock locks m for reading.
//
//checklocks:ignore
func (m *taskSetRWMutex) RLock() {
	locking.AddGLock(taskSetprefixIndex, -1) // escapes: lockdep.
	m.mu.RLock()
}

// NestedRLock locks m for reading knowing that another lock of the same type is held.
//
//checklocks:ignore
func (m *taskSetRWMutex) NestedRLock(i taskSetlockNameIndex) {
	locking.AddGLock(taskSetprefixIndex, int(i)) // escapes: lockdep.
	m.mu.RLock()
}

// RUnlock undoes a single RLock call.
//
//checklocks:ignore
func (m *taskSetRWMutex) RUnlock() {
	m.mu.RUnlock()
	locking.DelGLock(taskSetprefixIndex, -1) // escapes: lockdep.
}

// NestedRUnlock undoes a single NestedRLock call.
//
//checklocks:ignore
func (m *taskSetRWMutex) NestedRUnlock(i taskSetlockNameIndex) {
	m.mu.RUnlock()
	locking.DelGLock(taskSetprefixIndex, int(i)) // escapes: lockdep.
}

// RLockBypass locks m for reading without executing the validator.
//
//checklocks:ignore
func (m *taskSetRWMutex) RLockBypass() {
	m.mu.RLock()
}

// RUnlockBypass undoes a single RLockBypass call.
//
//checklocks:ignore
func (m *taskSetRWMutex) RUnlockBypass() {
	m.mu.RUnlock()
}

// DowngradeLock atomically unlocks rw for writing and locks it for reading.
//
//checklocks:ignore
func (m *taskSetRWMutex) DowngradeLock() {
	m.mu.DowngradeLock()
}

var taskSetprefixIndex *locking.MutexClass

// DO NOT REMOVE: The following function is automatically replaced.
func taskSetinitLockNames() {}

func init() {
	taskSetinitLockNames()
	taskSetprefixIndex = locking.NewMutexClass(reflect.TypeFor[taskSetRWMutex](), taskSetlockNames)
}
