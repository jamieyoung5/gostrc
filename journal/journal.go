// Package journal defines the change events that gostrc data structures report when they are modified.
//
// It contains no IO. A structure that implements [Journaled] reports every change it makes as a
// [Change], and can rebuild its state from a sequence of those changes. Packages such as persist build
// on top of this without the data structures knowing about them.
package journal

import "errors"

// ErrInvalidChange is returned by Apply when a change cannot be applied to the current state,
// e.g. deleting an element that does not exist. It usually means a log is corrupt or was replayed
// into a structure that was not empty.
var ErrInvalidChange = errors.New("journal: invalid change")

// Change describes one entry of a data structure being set or deleted.
// Value is the zero value when Deleted is true.
type Change[K comparable, V any] struct {
	Key     K
	Value   V
	Deleted bool
}

// Journaled is implemented by data structures that report their changes and can replay them.
type Journaled[K comparable, V any] interface {
	// OnChange registers f to be called after every change to the structure, replacing any
	// previously registered function. Passing nil removes it.
	//
	// f is called while the structure's lock is held, so changes are reported in the order they were
	// applied. f must not call methods on the structure, or it will deadlock.
	OnChange(f func(Change[K, V]))

	// Apply applies a change previously reported through OnChange, without reporting it again.
	// It returns an error wrapping ErrInvalidChange if the change does not fit the current state.
	Apply(c Change[K, V]) error
}

// Hook stores the function registered with OnChange. Data structures embed it as an unexported
// field and call Put and Delete from their mutating methods. The zero value is ready to use.
type Hook[K comparable, V any] struct {
	f func(Change[K, V])
}

// Subscribe replaces the registered function. Callers must hold the structure's lock.
func (h *Hook[K, V]) Subscribe(f func(Change[K, V])) {
	h.f = f
}

// Put reports that key was set to value.
func (h *Hook[K, V]) Put(key K, value V) {
	if h.f != nil {
		h.f(Change[K, V]{Key: key, Value: value})
	}
}

// Delete reports that key was removed.
func (h *Hook[K, V]) Delete(key K) {
	if h.f != nil {
		h.f(Change[K, V]{Key: key, Deleted: true})
	}
}
