//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package persist_test

import (
	"errors"
	"testing"

	"github.com/jamieyoung5/gostrc"
	"github.com/jamieyoung5/gostrc/persist"
)

func TestSecondOpenIsLocked(t *testing.T) {
	path := logPath(t)

	s := gostrc.NewStack[int]()
	l, err := persist.Open(path, s)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	s.Push(1)

	if _, err := persist.Open(path, gostrc.NewStack[int]()); !errors.Is(err, persist.ErrLocked) {
		t.Errorf("second Open: err = %v; want ErrLocked", err)
	}

	// The compacted file must be locked too
	if err := l.Compact(); err != nil {
		t.Fatalf("Compact: %v", err)
	}
	if _, err := persist.Open(path, gostrc.NewStack[int]()); !errors.Is(err, persist.ErrLocked) {
		t.Errorf("Open after Compact: err = %v; want ErrLocked", err)
	}

	mustClose(t, l)
	l, err = persist.Open(path, gostrc.NewStack[int]())
	if err != nil {
		t.Fatalf("Open after Close: %v", err)
	}
	mustClose(t, l)
}
