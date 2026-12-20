package stack

import (
	"reflect"

	"gvisor.dev/gvisor/pkg/sync"
	"gvisor.dev/gvisor/pkg/sync/locking"
)

// RWMutex is sync.RWMutex with the correctness validator.
type bridgeRWMutex struct {
	mu sync.RWMutex
}

// lockNames is a list of user-friendly lock names.
// Populated in init.
var bridgelockNames []string

// lockNameIndex is used as an index passed to NestedLock and NestedUnlock,
// referring to an index within lockNames.
// Values are specified using the "consts" field of go_template_instance.
type bridgelockNameIndex int

// DO NOT REMOVE: The following function automatically replaced with lock index constants.
// LOCK_NAME_INDEX_CONSTANTS
const ()

// Lock locks m.
//
//checklocks:ignore
func (m *bridgeRWMutex) Lock() {
	locking.AddGLock(bridgeprefixIndex, -1) // escapes: lockdep.
	m.mu.Lock()
}

// NestedLock locks m knowing that another lock of the same type is held.
//
//checklocks:ignore
func (m *bridgeRWMutex) NestedLock(i bridgelockNameIndex) {
	locking.AddGLock(bridgeprefixIndex, int(i)) // escapes: lockdep.
	m.mu.Lock()
}

// Unlock unlocks m.
//
//checklocks:ignore
func (m *bridgeRWMutex) Unlock() {
	m.mu.Unlock()
	locking.DelGLock(bridgeprefixIndex, -1) // escapes: lockdep.
}

// NestedUnlock unlocks m knowing that another lock of the same type is held.
//
//checklocks:ignore
func (m *bridgeRWMutex) NestedUnlock(i bridgelockNameIndex) {
	m.mu.Unlock()
	locking.DelGLock(bridgeprefixIndex, int(i)) // escapes: lockdep.
}

// RLock locks m for reading.
//
//checklocks:ignore
func (m *bridgeRWMutex) RLock() {
	locking.AddGLock(bridgeprefixIndex, -1) // escapes: lockdep.
	m.mu.RLock()
}

// NestedRLock locks m for reading knowing that another lock of the same type is held.
//
//checklocks:ignore
func (m *bridgeRWMutex) NestedRLock(i bridgelockNameIndex) {
	locking.AddGLock(bridgeprefixIndex, int(i)) // escapes: lockdep.
	m.mu.RLock()
}

// RUnlock undoes a single RLock call.
//
//checklocks:ignore
func (m *bridgeRWMutex) RUnlock() {
	m.mu.RUnlock()
	locking.DelGLock(bridgeprefixIndex, -1) // escapes: lockdep.
}

// NestedRUnlock undoes a single NestedRLock call.
//
//checklocks:ignore
func (m *bridgeRWMutex) NestedRUnlock(i bridgelockNameIndex) {
	m.mu.RUnlock()
	locking.DelGLock(bridgeprefixIndex, int(i)) // escapes: lockdep.
}

// RLockBypass locks m for reading without executing the validator.
//
//checklocks:ignore
func (m *bridgeRWMutex) RLockBypass() {
	m.mu.RLock()
}

// RUnlockBypass undoes a single RLockBypass call.
//
//checklocks:ignore
func (m *bridgeRWMutex) RUnlockBypass() {
	m.mu.RUnlock()
}

// DowngradeLock atomically unlocks rw for writing and locks it for reading.
//
//checklocks:ignore
func (m *bridgeRWMutex) DowngradeLock() {
	m.mu.DowngradeLock()
}

var bridgeprefixIndex *locking.MutexClass

// DO NOT REMOVE: The following function is automatically replaced.
func bridgeinitLockNames() {}

func init() {
	bridgeinitLockNames()
	bridgeprefixIndex = locking.NewMutexClass(reflect.TypeFor[bridgeRWMutex](), bridgelockNames)
}
