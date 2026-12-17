package gostrc

import (
	"fmt"
	"sync"

	"github.com/jamieyoung5/gostrc/journal"
)

// CircularQueue implements a thread-safe fixed-size fifo ring buffer
//
// CircularQueue implements journal.Journaled. Each element is keyed by a sequence number that
// increases by one with every enqueue and is never reused: Enqueue reports a set of the new element's
// sequence number, Dequeue reports a delete of the head's.
type CircularQueue[T any] struct {
	data        []T
	head, tail  int
	count, size int
	seq         uint64 // sequence number of the element at head
	lock        sync.Mutex
	hook        journal.Hook[uint64, T]
}

func NewCircularQueue[T any](size int) *CircularQueue[T] {
	return &CircularQueue[T]{
		data: make([]T, size),
		size: size,
	}
}

// Enqueue adds a new element to the back of the queue
func (cq *CircularQueue[T]) Enqueue(value T) bool {
	cq.lock.Lock()
	defer cq.lock.Unlock()

	if cq.count == cq.size {
		return false
	}

	key := cq.seq + uint64(cq.count)
	cq.enqueue(value)
	cq.hook.Put(key, value)

	return true
}

// Dequeue removes the element at the front of the queue
func (cq *CircularQueue[T]) Dequeue() (T, bool) {
	cq.lock.Lock()
	defer cq.lock.Unlock()

	if cq.count == 0 {
		var zeroValue T
		return zeroValue, false
	}

	key := cq.seq
	value := cq.dequeue()
	cq.hook.Delete(key)

	return value, true
}

// Peek returns the element at the head of the queue, if there is one
func (cq *CircularQueue[T]) Peek() (T, bool) {
	cq.lock.Lock()
	defer cq.lock.Unlock()

	if cq.count == 0 {
		var zeroValue T
		return zeroValue, false
	}

	return cq.data[cq.head], true
}

// IsEmpty returns true if the queue is empty, false if not
func (cq *CircularQueue[T]) IsEmpty() bool {
	cq.lock.Lock()
	defer cq.lock.Unlock()
	return cq.count == 0
}

// IsFull returns true if the queue is full, false if not
func (cq *CircularQueue[T]) IsFull() bool {
	cq.lock.Lock()
	defer cq.lock.Unlock()
	return cq.count == cq.size
}

// Size returns the number of queued elements
func (cq *CircularQueue[T]) Size() int {
	cq.lock.Lock()
	defer cq.lock.Unlock()
	return cq.count
}

// OnChange implements journal.Journaled
func (cq *CircularQueue[T]) OnChange(f func(journal.Change[uint64, T])) {
	cq.lock.Lock()
	defer cq.lock.Unlock()

	cq.hook.Subscribe(f)
}

// Apply implements journal.Journaled. A set must be for the sequence number after the tail, and a
// delete must be for the head. When the queue is empty, a set may use any sequence number and the
// queue continues from it, so a compacted log that no longer starts at 0 can be replayed.
func (cq *CircularQueue[T]) Apply(c journal.Change[uint64, T]) error {
	cq.lock.Lock()
	defer cq.lock.Unlock()

	if c.Deleted {
		if cq.count == 0 || c.Key != cq.seq {
			return fmt.Errorf("%w: queue delete of %d, head is %d (%d queued)", journal.ErrInvalidChange, c.Key, cq.seq, cq.count)
		}
		cq.dequeue()
		return nil
	}

	if cq.count == cq.size {
		return fmt.Errorf("%w: queue set of %d, queue is full", journal.ErrInvalidChange, c.Key)
	}
	if cq.count == 0 {
		cq.seq = c.Key
	}
	if next := cq.seq + uint64(cq.count); c.Key != next {
		return fmt.Errorf("%w: queue set of %d, next is %d", journal.ErrInvalidChange, c.Key, next)
	}
	cq.enqueue(c.Value)

	return nil
}

func (cq *CircularQueue[T]) enqueue(value T) {
	cq.data[cq.tail] = value
	cq.tail = (cq.tail + 1) % cq.size
	cq.count++
}

func (cq *CircularQueue[T]) dequeue() T {
	value := cq.data[cq.head]
	var zeroValue T
	cq.data[cq.head] = zeroValue
	cq.head = (cq.head + 1) % cq.size
	cq.count--
	cq.seq++
	return value
}
