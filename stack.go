package gostrc

import (
	"container/list"
	"fmt"
	"sync"

	"github.com/jamieyoung5/gostrc/journal"
)

// Stack is an ordered set of elements where only the first element of the set can be changed or viewed.
// You can: push (add a new element to the top of the stack i.e becomes the first element of the set),
// pop (removes the element currently at the top of the stack) and peek (get the top element of the stack)
// https://en.wikipedia.org/wiki/Stack_(abstract_data_type)
//
// Stack implements journal.Journaled. Each element is keyed by its height in the stack, starting at 1:
// Push reports a set of the new height, Pop reports a delete of the old one.
type Stack[T any] struct {
	list *list.List
	lock sync.Mutex
	hook journal.Hook[uint64, T]
}

func NewStack[T any]() *Stack[T] {
	return &Stack[T]{list: list.New()}
}

// Push adds a new element to the top of the stack
func (s *Stack[T]) Push(value T) {
	s.lock.Lock()
	defer s.lock.Unlock()

	s.list.PushBack(value)
	s.hook.Put(uint64(s.list.Len()), value)
}

// Pop removes the element at the top of the stack
func (s *Stack[T]) Pop() T {
	s.lock.Lock()
	defer s.lock.Unlock()

	height := uint64(s.list.Len())
	value, ok := s.pop()
	if ok {
		s.hook.Delete(height)
	}

	return value
}

// Peek returns the element at the top of the stack
func (s *Stack[T]) Peek() T {
	s.lock.Lock()
	defer s.lock.Unlock()

	element := s.list.Back()
	if element != nil {
		return element.Value.(T)
	}

	var zeroValue T
	return zeroValue
}

// IsEmpty returns true if the stack has no elements, false if it does
func (s *Stack[T]) IsEmpty() bool {
	return s.list.Len() == 0
}

// Size returns the number of elements in the stack
func (s *Stack[T]) Size() int {
	return s.list.Len()
}

// OnChange implements journal.Journaled
func (s *Stack[T]) OnChange(f func(journal.Change[uint64, T])) {
	s.lock.Lock()
	defer s.lock.Unlock()

	s.hook.Subscribe(f)
}

// Apply implements journal.Journaled. A set must be for the height above the top of the stack,
// and a delete must be for the top of the stack.
func (s *Stack[T]) Apply(c journal.Change[uint64, T]) error {
	s.lock.Lock()
	defer s.lock.Unlock()

	height := uint64(s.list.Len())
	if c.Deleted {
		if c.Key != height || height == 0 {
			return fmt.Errorf("%w: stack delete of height %d, top is %d", journal.ErrInvalidChange, c.Key, height)
		}
		s.pop()
		return nil
	}

	if c.Key != height+1 {
		return fmt.Errorf("%w: stack set of height %d, next is %d", journal.ErrInvalidChange, c.Key, height+1)
	}
	s.list.PushBack(c.Value)

	return nil
}

func (s *Stack[T]) pop() (T, bool) {
	element := s.list.Back()
	if element == nil {
		var zeroValue T
		return zeroValue, false
	}

	s.list.Remove(element)
	return element.Value.(T), true
}
