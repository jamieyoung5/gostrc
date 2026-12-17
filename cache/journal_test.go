package cache

import (
	"errors"
	"slices"
	"testing"

	"github.com/jamieyoung5/gostrc/journal"
)

func TestSimpleJournal(t *testing.T) {
	sc := NewSimple[string, int]()
	var changes []journal.Change[string, int]
	sc.OnChange(func(c journal.Change[string, int]) { changes = append(changes, c) })

	sc.Set("a", 1)
	sc.SetIfAbsent("a", 2) // exists: reports nothing
	sc.SetIfAbsent("b", 2)
	sc.Remove("missing")                                  // reports nothing
	sc.RemoveIf("a", func(v int) bool { return v == 99 }) // reports nothing
	sc.RemoveIf("a", func(v int) bool { return v == 1 })
	sc.Set("c", 3)

	want := []journal.Change[string, int]{
		{Key: "a", Value: 1}, {Key: "b", Value: 2}, {Key: "a", Deleted: true}, {Key: "c", Value: 3},
	}
	if !slices.Equal(changes, want) {
		t.Fatalf("changes = %+v; want %+v", changes, want)
	}

	copied := NewSimple[string, int]()
	for _, c := range changes {
		if err := copied.Apply(c); err != nil {
			t.Fatalf("Apply(%+v): %v", c, err)
		}
	}
	if got := copied.Values(); !slices.Equal(slices.Sorted(slices.Values(got)), []int{2, 3}) {
		t.Errorf("replayed values = %v; want [2 3]", got)
	}

	changes = nil
	sc.RemoveAll()
	if len(changes) != 2 || !changes[0].Deleted || !changes[1].Deleted {
		t.Errorf("RemoveAll reported %+v; want a delete for b and c", changes)
	}
}

func TestSimpleJournalZeroValue(t *testing.T) {
	var sc Simple[string, int]
	if err := sc.Apply(journal.Change[string, int]{Key: "a", Value: 1}); err != nil {
		t.Fatalf("Apply on zero value: %v", err)
	}
	if err := sc.Apply(journal.Change[string, int]{Key: "missing", Deleted: true}); !errors.Is(err, journal.ErrInvalidChange) {
		t.Errorf("delete missing: err = %v; want ErrInvalidChange", err)
	}
}
