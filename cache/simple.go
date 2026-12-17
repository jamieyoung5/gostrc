package cache

import (
	"fmt"
	"maps"
	"slices"
	"sync"

	"github.com/jamieyoung5/gostrc/journal"
)

// Simple is a map with a mutex
//
// Simple implements journal.Journaled. Set reports every write, the other methods report only
// writes and removals that actually happen, and RemoveAll reports a delete for every key.
type Simple[K comparable, V any] struct {
	mu   sync.Mutex
	data map[K]V
	hook journal.Hook[K, V]
}

func NewSimple[K comparable, V any]() *Simple[K, V] {
	data := make(map[K]V)

	return &Simple[K, V]{
		data: data,
	}
}

func (sc *Simple[K, V]) Values() []V {
	sc.mu.Lock()
	defer sc.mu.Unlock()

	return slices.Collect(maps.Values(sc.data))
}

func (sc *Simple[K, V]) Len() int {
	sc.mu.Lock()
	defer sc.mu.Unlock()

	return len(sc.data)
}

func (sc *Simple[K, V]) Get(key K) (V, bool) {
	sc.mu.Lock()
	defer sc.mu.Unlock()

	val, ok := sc.data[key]
	return val, ok
}

func (sc *Simple[K, V]) Set(key K, val V) {
	sc.mu.Lock()
	defer sc.mu.Unlock()

	_ = sc.initialised()

	sc.data[key] = val
	sc.hook.Put(key, val)
}

func (sc *Simple[K, V]) SetIfAbsent(key K, val V) bool {
	sc.mu.Lock()
	defer sc.mu.Unlock()

	if sc.initialised() {
		if _, ok := sc.data[key]; ok {
			return false
		}
	}

	sc.data[key] = val
	sc.hook.Put(key, val)

	return true
}

func (sc *Simple[K, V]) Remove(key K) {
	sc.mu.Lock()
	defer sc.mu.Unlock()

	if _, ok := sc.data[key]; ok {
		delete(sc.data, key)
		sc.hook.Delete(key)
	}
}

func (sc *Simple[K, V]) RemoveIf(key K, pred func(V) bool) bool {
	sc.mu.Lock()
	defer sc.mu.Unlock()

	v, ok := sc.data[key]
	if !ok || !pred(v) {
		return false
	}

	delete(sc.data, key)
	sc.hook.Delete(key)

	return true
}

func (sc *Simple[K, V]) RemoveAll() {
	sc.mu.Lock()
	defer sc.mu.Unlock()

	for key := range sc.data {
		sc.hook.Delete(key)
	}

	sc.data = make(map[K]V)
}

// OnChange implements journal.Journaled
func (sc *Simple[K, V]) OnChange(f func(journal.Change[K, V])) {
	sc.mu.Lock()
	defer sc.mu.Unlock()

	sc.hook.Subscribe(f)
}

// Apply implements journal.Journaled. A delete must be for a key that exists.
func (sc *Simple[K, V]) Apply(c journal.Change[K, V]) error {
	sc.mu.Lock()
	defer sc.mu.Unlock()

	_ = sc.initialised()

	if c.Deleted {
		if _, ok := sc.data[c.Key]; !ok {
			return fmt.Errorf("%w: cache delete of missing key %v", journal.ErrInvalidChange, c.Key)
		}
		delete(sc.data, c.Key)
		return nil
	}

	sc.data[c.Key] = c.Value

	return nil
}

func (sc *Simple[K, V]) initialised() bool {
	if sc.data == nil {
		sc.data = make(map[K]V)
		return false
	}

	return true
}
