package gostrc

import (
	"errors"
	"maps"
	"slices"
	"testing"

	"github.com/jamieyoung5/gostrc/journal"
)

// record returns the changes reported by s
func record[K comparable, V any](s journal.Journaled[K, V]) *[]journal.Change[K, V] {
	var changes []journal.Change[K, V]
	s.OnChange(func(c journal.Change[K, V]) { changes = append(changes, c) })
	return &changes
}

func replay[K comparable, V any](t *testing.T, s journal.Journaled[K, V], changes []journal.Change[K, V]) {
	t.Helper()
	for i, c := range changes {
		if err := s.Apply(c); err != nil {
			t.Fatalf("Apply change %d (%+v): %v", i, c, err)
		}
	}
}

func drainStack[T any](s *Stack[T]) []T {
	var out []T
	for !s.IsEmpty() {
		out = append(out, s.Pop())
	}
	return out
}

func TestStackJournal(t *testing.T) {
	s := NewStack[int]()
	changes := record(s)

	s.Push(1)
	s.Push(2)
	s.Pop()
	s.Pop()
	s.Pop() // empty: reports nothing
	s.Push(3)
	s.Push(4)

	want := []journal.Change[uint64, int]{
		{Key: 1, Value: 1}, {Key: 2, Value: 2}, {Key: 2, Deleted: true}, {Key: 1, Deleted: true},
		{Key: 1, Value: 3}, {Key: 2, Value: 4},
	}
	if !slices.Equal(*changes, want) {
		t.Fatalf("changes = %+v; want %+v", *changes, want)
	}

	copied := NewStack[int]()
	replay(t, copied, *changes)
	if got := drainStack(copied); !slices.Equal(got, []int{4, 3}) {
		t.Errorf("replayed stack = %v; want [4 3]", got)
	}
}

func TestStackApplyRejectsInvalid(t *testing.T) {
	s := NewStack[int]()
	if err := s.Apply(journal.Change[uint64, int]{Key: 2, Value: 1}); !errors.Is(err, journal.ErrInvalidChange) {
		t.Errorf("set past top: err = %v; want ErrInvalidChange", err)
	}
	if err := s.Apply(journal.Change[uint64, int]{Key: 0, Deleted: true}); !errors.Is(err, journal.ErrInvalidChange) {
		t.Errorf("delete from empty: err = %v; want ErrInvalidChange", err)
	}
}

func TestApplyDoesNotReport(t *testing.T) {
	s := NewStack[int]()
	changes := record(s)
	replay(t, s, []journal.Change[uint64, int]{{Key: 1, Value: 1}})
	if len(*changes) != 0 {
		t.Errorf("Apply reported %+v; want nothing", *changes)
	}
}

func TestOnChangeNilUnsubscribes(t *testing.T) {
	s := NewStack[int]()
	changes := record(s)
	s.OnChange(nil)
	s.Push(1)
	if len(*changes) != 0 {
		t.Errorf("got %+v after unsubscribing; want nothing", *changes)
	}
}

func drainQueue[T any](q *CircularQueue[T]) []T {
	var out []T
	for {
		v, ok := q.Dequeue()
		if !ok {
			return out
		}
		out = append(out, v)
	}
}

func TestCircularQueueJournal(t *testing.T) {
	q := NewCircularQueue[string](2)
	changes := record(q)

	q.Enqueue("a")
	q.Enqueue("b")
	q.Enqueue("c") // full: reports nothing
	q.Dequeue()
	q.Enqueue("c")
	q.Dequeue()

	want := []journal.Change[uint64, string]{
		{Key: 0, Value: "a"}, {Key: 1, Value: "b"}, {Key: 0, Deleted: true},
		{Key: 2, Value: "c"}, {Key: 1, Deleted: true},
	}
	if !slices.Equal(*changes, want) {
		t.Fatalf("changes = %+v; want %+v", *changes, want)
	}

	copied := NewCircularQueue[string](2)
	replay(t, copied, *changes)
	if got := drainQueue(copied); !slices.Equal(got, []string{"c"}) {
		t.Errorf("replayed queue = %v; want [c]", got)
	}
}

func TestCircularQueueApplyResumesSequenceWhenEmpty(t *testing.T) {
	// What a compacted log looks like once the first elements have been dequeued
	q := NewCircularQueue[int](3)
	replay(t, q, []journal.Change[uint64, int]{{Key: 7, Value: 7}, {Key: 8, Value: 8}})

	changes := record(q)
	q.Enqueue(9)
	q.Dequeue()

	want := []journal.Change[uint64, int]{{Key: 9, Value: 9}, {Key: 7, Deleted: true}}
	if !slices.Equal(*changes, want) {
		t.Errorf("changes = %+v; want %+v", *changes, want)
	}
}

func TestCircularQueueApplyRejectsInvalid(t *testing.T) {
	q := NewCircularQueue[int](1)
	replay(t, q, []journal.Change[uint64, int]{{Key: 0, Value: 1}})

	cases := map[string]journal.Change[uint64, int]{
		"set when full":      {Key: 1, Value: 2},
		"delete not at head": {Key: 5, Deleted: true},
	}
	for name, c := range cases {
		if err := q.Apply(c); !errors.Is(err, journal.ErrInvalidChange) {
			t.Errorf("%s: err = %v; want ErrInvalidChange", name, err)
		}
	}
}

func TestGraphJournalKeepsAddOrientation(t *testing.T) {
	g := NewGraph[string, int]()
	changes := record(g)

	g.AddEdge("a", "b", 1)
	g.AddEdge("b", "a", 9) // exists: reports nothing
	g.AddEdge("c", "a", 2)
	g.RemoveEdge("b", "a")
	g.AddEdge("b", "d", 3)
	g.RemoveNode("a")

	want := []journal.Change[EdgeKey[string], int]{
		{Key: EdgeKey[string]{"a", "b"}, Value: 1},
		{Key: EdgeKey[string]{"c", "a"}, Value: 2},
		{Key: EdgeKey[string]{"a", "b"}, Deleted: true},
		{Key: EdgeKey[string]{"b", "d"}, Value: 3},
		{Key: EdgeKey[string]{"c", "a"}, Deleted: true},
	}
	if !slices.Equal(*changes, want) {
		t.Fatalf("changes = %+v; want %+v", *changes, want)
	}

	copied := NewGraph[string, int]()
	replay(t, copied, *changes)
	if got := copied.Edges("d"); !maps.Equal(got, map[string]int{"b": 3}) {
		t.Errorf("replayed edges of d = %v; want map[b:3]", got)
	}
	if got := copied.Edges("a"); got != nil {
		t.Errorf("replayed edges of a = %v; want none", got)
	}
}

func TestGraphJournalSelfLoop(t *testing.T) {
	g := NewGraph[string, int]()
	changes := record(g)

	g.AddEdge("a", "a", 1)
	g.RemoveNode("a")

	want := []journal.Change[EdgeKey[string], int]{
		{Key: EdgeKey[string]{"a", "a"}, Value: 1},
		{Key: EdgeKey[string]{"a", "a"}, Deleted: true},
	}
	if !slices.Equal(*changes, want) {
		t.Errorf("changes = %+v; want %+v", *changes, want)
	}
}

func TestGraphApplyRejectsInvalid(t *testing.T) {
	g := NewGraph[string, int]()
	if err := g.Apply(journal.Change[EdgeKey[string], int]{Key: EdgeKey[string]{"a", "b"}, Deleted: true}); !errors.Is(err, journal.ErrInvalidChange) {
		t.Errorf("delete missing: err = %v; want ErrInvalidChange", err)
	}
}

func TestGraphSetEdgeKeepsAddOrientation(t *testing.T) {
	g := NewGraph[string, int]()
	changes := record(g)

	g.AddEdge("a", "b", 1)
	g.SetEdge("b", "a", 2)
	g.SetEdge("c", "d", 3)
	g.RemoveEdge("b", "a")

	want := []journal.Change[EdgeKey[string], int]{
		{Key: EdgeKey[string]{"a", "b"}, Value: 1},
		{Key: EdgeKey[string]{"a", "b"}, Value: 2},
		{Key: EdgeKey[string]{"c", "d"}, Value: 3},
		{Key: EdgeKey[string]{"a", "b"}, Deleted: true},
	}
	if !slices.Equal(*changes, want) {
		t.Fatalf("changes = %+v; want %+v", *changes, want)
	}

	copied := NewGraph[string, int]()
	replay(t, copied, (*changes)[:2])
	if got, _ := copied.Edge("a", "b"); got != 2 {
		t.Errorf("replayed a-b = %d; want 2", got)
	}
}

func TestGraphApplySetReplaces(t *testing.T) {
	g := NewGraph[string, int]()
	g.AddEdge("a", "b", 1)

	if err := g.Apply(journal.Change[EdgeKey[string], int]{Key: EdgeKey[string]{"b", "a"}, Value: 2}); err != nil {
		t.Fatalf("set existing: %v", err)
	}

	var keys []EdgeKey[string]
	for k := range g.All() {
		keys = append(keys, k)
	}
	if got, _ := g.Edge("a", "b"); got != 2 || !slices.Equal(keys, []EdgeKey[string]{{"a", "b"}}) {
		t.Errorf("a-b = %d, keys %v; want 2, [{a b}]", got, keys)
	}
}

func TestDiGraphJournal(t *testing.T) {
	dg := NewDiGraph[string, int]()
	changes := record(dg)

	dg.AddEdge("a", "b", 1)
	dg.AddEdge("c", "a", 2)
	dg.AddEdge("a", "a", 3)
	dg.AddEdge("b", "c", 4)
	dg.RemoveNode("a")

	copied := NewDiGraph[string, int]()
	replay(t, copied, *changes)

	if got := copied.Out("b"); !maps.Equal(got, map[string]int{"c": 4}) {
		t.Errorf("replayed Out(b) = %v; want map[c:4]", got)
	}
	if got := copied.Out("a"); got != nil {
		t.Errorf("replayed Out(a) = %v; want none", got)
	}

	var deletes int
	for _, c := range *changes {
		if c.Deleted {
			deletes++
		}
	}
	if deletes != 3 {
		t.Errorf("RemoveNode reported %d deletes; want 3 (a->b, c->a, a->a once)", deletes)
	}
}

func TestDiGraphSetEdge(t *testing.T) {
	dg := NewDiGraph[string, int]()
	changes := record(dg)

	dg.SetEdge("a", "b", 1)
	dg.SetEdge("a", "b", 2)

	want := []journal.Change[EdgeKey[string], int]{
		{Key: EdgeKey[string]{"a", "b"}, Value: 1},
		{Key: EdgeKey[string]{"a", "b"}, Value: 2},
	}
	if !slices.Equal(*changes, want) {
		t.Fatalf("changes = %+v; want %+v", *changes, want)
	}

	copied := NewDiGraph[string, int]()
	replay(t, copied, *changes)
	if got := copied.In("b"); !maps.Equal(got, map[string]int{"a": 2}) {
		t.Errorf("replayed In(b) = %v; want map[a:2]", got)
	}
}

func TestDiGraphApplyRejectsInvalid(t *testing.T) {
	dg := NewDiGraph[string, int]()
	if err := dg.Apply(journal.Change[EdgeKey[string], int]{Key: EdgeKey[string]{"a", "b"}, Deleted: true}); !errors.Is(err, journal.ErrInvalidChange) {
		t.Errorf("delete missing: err = %v; want ErrInvalidChange", err)
	}
}

func TestTrieJournal(t *testing.T) {
	tr := NewTrie(nil)
	changes := record(tr)

	tr.Insert("go")
	tr.Insert("go") // already there: reports nothing
	tr.Insert("gopher")

	want := []journal.Change[string, struct{}]{{Key: "go"}, {Key: "gopher"}}
	if !slices.Equal(*changes, want) {
		t.Fatalf("changes = %+v; want %+v", *changes, want)
	}

	copied := NewTrie(nil)
	replay(t, copied, *changes)
	if !copied.Search("go") || !copied.Search("gopher") || copied.Search("goph") {
		t.Error("replayed trie has the wrong words")
	}

	if err := copied.Apply(journal.Change[string, struct{}]{Key: "go", Deleted: true}); !errors.Is(err, journal.ErrInvalidChange) {
		t.Errorf("delete: err = %v; want ErrInvalidChange", err)
	}
	if err := copied.Apply(journal.Change[string, struct{}]{Key: "go"}); !errors.Is(err, journal.ErrInvalidChange) {
		t.Errorf("set existing: err = %v; want ErrInvalidChange", err)
	}
}
