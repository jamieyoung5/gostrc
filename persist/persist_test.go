package persist_test

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/jamieyoung5/gostrc"
	"github.com/jamieyoung5/gostrc/cache"
	"github.com/jamieyoung5/gostrc/journal"
	"github.com/jamieyoung5/gostrc/persist"
)

func logPath(t *testing.T) string {
	return filepath.Join(t.TempDir(), "test.log")
}

func mustClose[K comparable, V any](t *testing.T, l *persist.Log[K, V]) {
	t.Helper()
	if err := l.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func drainStack[T any](s *gostrc.Stack[T]) []T {
	var out []T
	for !s.IsEmpty() {
		out = append(out, s.Pop())
	}
	return out
}

func TestReopenRestoresStack(t *testing.T) {
	path := logPath(t)

	s := gostrc.NewStack[string]()
	l, err := persist.Open(path, s)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	s.Push("a")
	s.Push("b")
	s.Push("c")
	s.Pop()
	mustClose(t, l)

	s.Push("after close") // not logged

	restored := gostrc.NewStack[string]()
	l, err = persist.Open(path, restored)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer mustClose(t, l)

	if got := drainStack(restored); !slices.Equal(got, []string{"b", "a"}) {
		t.Errorf("restored = %v; want [b a]", got)
	}
}

func TestReopenRestoresCacheWithGob(t *testing.T) {
	path := logPath(t)

	type point struct{ X, Y int }
	sc := cache.NewSimple[point, string]()
	l, err := persist.Open(path, sc, persist.WithCodec(persist.Gob), persist.WithSync())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	sc.Set(point{1, 2}, "a")
	sc.Set(point{3, 4}, "b")
	sc.Remove(point{1, 2})
	mustClose(t, l)

	restored := cache.NewSimple[point, string]()
	l, err = persist.Open(path, restored, persist.WithCodec(persist.Gob))
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer mustClose(t, l)

	if v, ok := restored.Get(point{3, 4}); !ok || v != "b" || restored.Len() != 1 {
		t.Errorf("restored has %d entries, Get({3 4}) = %q, %v; want 1 entry, b, true", restored.Len(), v, ok)
	}
}

func TestInterruptedWriteIsRemoved(t *testing.T) {
	path := logPath(t)

	s := gostrc.NewStack[int]()
	l, err := persist.Open(path, s)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	s.Push(1)
	s.Push(2)
	mustClose(t, l)

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	full := info.Size()

	// Cut the last record short, as if the process died mid-write
	if err := os.Truncate(path, full-3); err != nil {
		t.Fatal(err)
	}

	restored := gostrc.NewStack[int]()
	l, err = persist.Open(path, restored)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	restored.Push(3)
	mustClose(t, l)

	again := gostrc.NewStack[int]()
	l, err = persist.Open(path, again)
	if err != nil {
		t.Fatalf("reopen after recovery: %v", err)
	}
	defer mustClose(t, l)

	if got := drainStack(again); !slices.Equal(got, []int{3, 1}) {
		t.Errorf("restored = %v; want [3 1]", got)
	}
}

func TestCorruptRecordBeforeEndFails(t *testing.T) {
	path := logPath(t)

	s := gostrc.NewStack[int]()
	l, err := persist.Open(path, s)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	s.Push(1)
	s.Push(2)
	mustClose(t, l)

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data[13] ^= 0xff // inside the first record's payload
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := persist.Open(path, gostrc.NewStack[int]()); !errors.Is(err, persist.ErrCorrupt) {
		t.Errorf("Open: err = %v; want ErrCorrupt", err)
	}
}

func TestReplayIntoNonEmptyStructureFails(t *testing.T) {
	path := logPath(t)

	s := gostrc.NewStack[int]()
	l, err := persist.Open(path, s)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	s.Push(1)
	mustClose(t, l)

	notEmpty := gostrc.NewStack[int]()
	notEmpty.Push(5)
	if _, err := persist.Open(path, notEmpty); !errors.Is(err, journal.ErrInvalidChange) {
		t.Errorf("Open: err = %v; want ErrInvalidChange", err)
	}
}

func TestCompactQueue(t *testing.T) {
	path := logPath(t)

	q := gostrc.NewCircularQueue[int](3)
	l, err := persist.Open(path, q)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	for i := range 50 {
		q.Enqueue(i)
		if i >= 2 {
			q.Dequeue()
		}
	}

	if err := l.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	before, _ := os.Stat(path)
	if err := l.Compact(); err != nil {
		t.Fatalf("Compact: %v", err)
	}
	after, _ := os.Stat(path)
	if after.Size() >= before.Size() {
		t.Errorf("Compact did not shrink the log: %d -> %d bytes", before.Size(), after.Size())
	}

	// Changes after compacting go to the new file
	q.Dequeue()
	q.Enqueue(100)
	mustClose(t, l)

	restored := gostrc.NewCircularQueue[int](3)
	l, err = persist.Open(path, restored)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer mustClose(t, l)

	var got []int
	for {
		v, ok := restored.Dequeue()
		if !ok {
			break
		}
		got = append(got, v)
	}
	if !slices.Equal(got, []int{49, 100}) {
		t.Errorf("restored = %v; want [49 100]", got)
	}
}

func TestCompactStackKeepsOrder(t *testing.T) {
	path := logPath(t)

	s := gostrc.NewStack[string]()
	l, err := persist.Open(path, s)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	s.Push("a")
	s.Push("b")
	s.Pop()
	s.Pop()
	s.Push("c")
	s.Push("d")
	s.Push("e")
	s.Pop()
	if err := l.Compact(); err != nil {
		t.Fatalf("Compact: %v", err)
	}
	mustClose(t, l)

	restored := gostrc.NewStack[string]()
	l, err = persist.Open(path, restored)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer mustClose(t, l)

	if got := drainStack(restored); !slices.Equal(got, []string{"d", "c"}) {
		t.Errorf("restored = %v; want [d c]", got)
	}
}

func TestCompactGraph(t *testing.T) {
	path := logPath(t)

	g := gostrc.NewGraph[string, int]()
	l, err := persist.Open(path, g)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	g.AddEdge("a", "b", 1)
	g.RemoveEdge("b", "a") // reversed: must still cancel out the add
	g.AddEdge("b", "a", 2)
	g.AddEdge("a", "c", 3)
	g.RemoveNode("c")
	if err := l.Compact(); err != nil {
		t.Fatalf("Compact: %v", err)
	}
	mustClose(t, l)

	restored := gostrc.NewGraph[string, int]()
	l, err = persist.Open(path, restored)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer mustClose(t, l)

	if got := restored.Edges("a"); !maps.Equal(got, map[string]int{"b": 2}) {
		t.Errorf("restored edges of a = %v; want map[b:2]", got)
	}
}

func TestCompactGraphUpdates(t *testing.T) {
	path := logPath(t)

	g := gostrc.NewGraph[string, int]()
	l, err := persist.Open(path, g)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	g.AddEdge("a", "b", 1)
	for i := range 20 {
		g.SetEdge("b", "a", i)
	}
	g.SetEdge("c", "a", 7)
	if err := l.Compact(); err != nil {
		t.Fatalf("Compact: %v", err)
	}
	mustClose(t, l)

	restored := gostrc.NewGraph[string, int]()
	l, err = persist.Open(path, restored)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer mustClose(t, l)

	if got := restored.Edges("a"); !maps.Equal(got, map[string]int{"b": 19, "c": 7}) {
		t.Errorf("restored edges of a = %v; want map[b:19 c:7]", got)
	}
}

func TestCompactPreservesPermissions(t *testing.T) {
	path := logPath(t)

	s := gostrc.NewStack[int]()
	l, err := persist.Open(path, s, persist.WithPerm(0o600))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer mustClose(t, l)

	s.Push(1)
	if err := l.Compact(); err != nil {
		t.Fatalf("Compact: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("permissions after Compact = %o; want 600", perm)
	}
}

func TestEncodeErrorStopsLogging(t *testing.T) {
	path := logPath(t)

	sc := cache.NewSimple[string, func()]()
	l, err := persist.Open(path, sc)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	sc.Set("f", func() {}) // JSON cannot encode funcs
	if l.Err() == nil {
		t.Fatal("Err() = nil after an unencodable change")
	}
	if err := l.Compact(); err == nil {
		t.Error("Compact succeeded after a write error")
	}
	if err := l.Close(); err == nil {
		t.Error("Close did not report the write error")
	}
}

func TestCloseTwice(t *testing.T) {
	s := gostrc.NewStack[int]()
	l, err := persist.Open(logPath(t), s)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	mustClose(t, l)

	// A second Close must not unsubscribe a Log attached since
	l2, err := persist.Open(logPath(t), gostrc.NewStack[int]())
	if err != nil {
		t.Fatal(err)
	}
	defer mustClose(t, l2)

	if err := l.Close(); !errors.Is(err, persist.ErrClosed) {
		t.Errorf("second Close: err = %v; want ErrClosed", err)
	}
	if err := l.Compact(); !errors.Is(err, persist.ErrClosed) {
		t.Errorf("Compact after Close: err = %v; want ErrClosed", err)
	}
}

func TestConcurrentWritesWithCompaction(t *testing.T) {
	path := logPath(t)

	sc := cache.NewSimple[int, int]()
	l, err := persist.Open(path, sc)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	var wg sync.WaitGroup
	for w := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 200 {
				sc.Set(w*1000+i%20, i)
				if i%3 == 0 {
					sc.Remove(w*1000 + (i+7)%20)
				}
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 10 {
			if err := l.Compact(); err != nil {
				t.Errorf("Compact: %v", err)
			}
		}
	}()
	wg.Wait()
	mustClose(t, l)

	restored := cache.NewSimple[int, int]()
	l, err = persist.Open(path, restored)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer mustClose(t, l)

	if restored.Len() != sc.Len() {
		t.Fatalf("restored %d entries; want %d", restored.Len(), sc.Len())
	}
	for _, k := range keys(sc) {
		want, _ := sc.Get(k)
		if got, ok := restored.Get(k); !ok || got != want {
			t.Errorf("restored[%d] = %d, %v; want %d", k, got, ok, want)
		}
	}
}

func keys(sc *cache.Simple[int, int]) []int {
	var out []int
	for w := range 8 {
		for i := range 20 {
			if _, ok := sc.Get(w*1000 + i); ok {
				out = append(out, w*1000+i)
			}
		}
	}
	return out
}

func TestDamagedLengthFails(t *testing.T) {
	path := logPath(t)

	s := gostrc.NewStack[int]()
	l, err := persist.Open(path, s)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	s.Push(1)
	s.Push(2)
	s.Push(3)
	mustClose(t, l)

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data[0] = 0xff // the first record's length now reaches past the end of the file
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := persist.Open(path, gostrc.NewStack[int]()); !errors.Is(err, persist.ErrCorrupt) {
		t.Errorf("Open: err = %v; want ErrCorrupt", err)
	}
	if info, _ := os.Stat(path); info.Size() != int64(len(data)) {
		t.Errorf("log was truncated to %d bytes; want it left at %d", info.Size(), len(data))
	}
}

func TestZeroFilledTailIsRemoved(t *testing.T) {
	path := logPath(t)

	s := gostrc.NewStack[int]()
	l, err := persist.Open(path, s)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	s.Push(1)
	s.Push(2)
	mustClose(t, l)

	// Some filesystems leave zeros after a crash
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(make([]byte, 4096)); err != nil {
		t.Fatal(err)
	}
	f.Close()

	restored := gostrc.NewStack[int]()
	l, err = persist.Open(path, restored)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer mustClose(t, l)

	if got := drainStack(restored); !slices.Equal(got, []int{2, 1}) {
		t.Errorf("restored = %v; want [2 1]", got)
	}
}

func TestFlushWritesChanges(t *testing.T) {
	path := logPath(t)

	sc := cache.NewSimple[string, int]()
	l, err := persist.Open(path, sc)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer mustClose(t, l)

	sc.Set("a", 1)
	sc.Set("b", 2)
	if err := l.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	copyPath := logPath(t)
	if err := os.WriteFile(copyPath, data, 0o644); err != nil {
		t.Fatal(err)
	}

	restored := cache.NewSimple[string, int]()
	l2, err := persist.Open(copyPath, restored)
	if err != nil {
		t.Fatalf("open copy: %v", err)
	}
	defer mustClose(t, l2)

	if restored.Len() != 2 {
		t.Errorf("restored %d entries; want 2", restored.Len())
	}
}

func TestAutoCompact(t *testing.T) {
	path := logPath(t)

	sc := cache.NewSimple[string, string]()
	l, err := persist.Open(path, sc)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	// 5 MiB of overwrites passes the 4 MiB minimum once
	value := strings.Repeat("x", 64<<10)
	for i := range 80 {
		sc.Set("k", value+strconv.Itoa(i))
	}
	if err := l.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	mustClose(t, l)

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > 2<<20 {
		t.Errorf("log is %d bytes; want it compacted below 2 MiB", info.Size())
	}

	restored := cache.NewSimple[string, string]()
	l, err = persist.Open(path, restored)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer mustClose(t, l)

	if got, _ := restored.Get("k"); got != value+"79" || restored.Len() != 1 {
		t.Errorf("restored %d entries, last value ends %q; want 1 entry ending 79", restored.Len(), got[len(got)-2:])
	}
}

func TestOversizedChange(t *testing.T) {
	path := logPath(t)

	sc := cache.NewSimple[string, string]()
	l, err := persist.Open(path, sc)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	big := strings.Repeat("y", 6<<20)
	sc.Set("a", "small")
	sc.Set("b", big)
	sc.Set("c", "small")
	mustClose(t, l)

	restored := cache.NewSimple[string, string]()
	l, err = persist.Open(path, restored)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer mustClose(t, l)

	if got, _ := restored.Get("b"); got != big || restored.Len() != 3 {
		t.Errorf("restored %d entries, len(b) = %d; want 3 entries, %d", restored.Len(), len(got), len(big))
	}
}
