// Package persist saves a data structure's changes to an append-only log file and restores the
// structure from that file.
//
// It works with anything that implements journal.Journaled and knows nothing about specific data
// structures:
//
//	s := gostrc.NewStack[int]()
//	log, err := persist.Open("stack.log", s)
//	if err != nil { ... }
//	defer log.Close()
//
//	s.Push(1) // written to stack.log
//
// Changes are written after they are applied in memory (write-behind). If a write fails, the change
// stays in memory, nothing more is logged, and the error is returned by Err, Compact and Close.
package persist

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/jamieyoung5/gostrc/journal"
)

// ErrClosed is returned when using a Log after Close
var ErrClosed = errors.New("persist: log is closed")

// Option configures Open
type Option func(*config)

type config struct {
	codec Codec
	sync  bool
	perm  os.FileMode
}

// WithCodec sets how records are encoded. The default is JSON. A log must always be opened with the
// codec it was written with.
func WithCodec(c Codec) Option {
	return func(cfg *config) { cfg.codec = c }
}

// WithSync makes every write wait for the change to reach the disk (fsync). This is much slower, but
// a change is not lost in a power failure once the method that made it has returned.
// Without it, changes reach the operating system immediately and the disk shortly afterwards.
func WithSync() Option {
	return func(cfg *config) { cfg.sync = true }
}

// WithPerm sets the permissions of a newly created log file. The default is 0644.
func WithPerm(perm os.FileMode) Option {
	return func(cfg *config) { cfg.perm = perm }
}

// Log records the changes of one data structure to a file
type Log[K comparable, V any] struct {
	s    journal.Journaled[K, V]
	path string
	cfg  config

	mu      sync.Mutex
	f       *os.File // nil once closed
	closing bool
	err     error // first write error; once set, nothing more is written
}

// Open replays the log at path into s, then records every later change to s in that file.
// The file is created if it does not exist.
//
// s should be empty, e.g. freshly constructed: the log describes the whole structure, and replaying it
// on top of existing elements fails. If a change in the log cannot be applied, Open returns the error
// and s is left with the changes before it applied.
//
// Only one Log may be attached to a structure at a time, because it uses the structure's OnChange.
func Open[K comparable, V any](path string, s journal.Journaled[K, V], opts ...Option) (*Log[K, V], error) {
	cfg := config{codec: JSON, perm: 0o644}
	for _, opt := range opts {
		opt(&cfg)
	}

	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_APPEND, cfg.perm)
	if err != nil {
		return nil, fmt.Errorf("persist: open: %w", err)
	}

	l := &Log[K, V]{s: s, path: path, cfg: cfg, f: f}
	if err := l.replay(); err != nil {
		_ = f.Close()
		return nil, err
	}

	s.OnChange(l.append)

	return l, nil
}

// replay applies every record in the file to s, removing an interrupted write at the end of the file
func (l *Log[K, V]) replay() error {
	info, err := l.f.Stat()
	if err != nil {
		return fmt.Errorf("persist: open: %w", err)
	}

	var n int
	end, err := scanRecords(io.NewSectionReader(l.f, 0, info.Size()), info.Size(), func(payload []byte) error {
		n++
		var c journal.Change[K, V]
		if err := l.cfg.codec.Unmarshal(payload, &c); err != nil {
			return fmt.Errorf("persist: decode record %d: %w", n, err)
		}
		if err := l.s.Apply(c); err != nil {
			return fmt.Errorf("persist: replay record %d: %w", n, err)
		}
		return nil
	})

	switch {
	case errors.Is(err, errTorn):
		if err := l.f.Truncate(end); err != nil {
			return fmt.Errorf("persist: remove interrupted write: %w", err)
		}
		if err := l.f.Sync(); err != nil {
			return fmt.Errorf("persist: remove interrupted write: %w", err)
		}
		return nil
	case err != nil:
		return err
	}

	return nil
}

// append is registered with the structure's OnChange, so it runs under the structure's lock
func (l *Log[K, V]) append(c journal.Change[K, V]) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.f == nil || l.err != nil {
		return
	}

	payload, err := l.cfg.codec.Marshal(c)
	if err != nil {
		l.err = fmt.Errorf("persist: encode: %w", err)
		return
	}
	if _, err := l.f.Write(encodeRecord(payload)); err != nil {
		l.err = fmt.Errorf("persist: write: %w", err)
		return
	}
	if l.cfg.sync {
		if err := l.f.Sync(); err != nil {
			l.err = fmt.Errorf("persist: sync: %w", err)
		}
	}
}

// Err returns the first error that stopped changes from being written, if any
func (l *Log[K, V]) Err() error {
	l.mu.Lock()
	defer l.mu.Unlock()

	return l.err
}

// Compact rewrites the log so it holds only the latest set of each key that still exists, dropping
// overwritten and deleted entries. Changes made to the structure while it runs wait for it to finish.
//
// The new log is written to a temporary file and renamed over the old one, so the log is never left
// half-written.
func (l *Log[K, V]) Compact() error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.f == nil || l.closing {
		return ErrClosed
	}
	if l.err != nil {
		return l.err
	}

	info, err := l.f.Stat()
	if err != nil {
		return fmt.Errorf("persist: compact: %w", err)
	}
	records, err := l.latest(info.Size())
	if err != nil {
		return err
	}

	tmp, err := os.CreateTemp(filepath.Dir(l.path), filepath.Base(l.path)+".compact-*")
	if err != nil {
		return fmt.Errorf("persist: compact: %w", err)
	}
	if err := writeAll(tmp, records, info.Mode().Perm()); err != nil {
		_ = os.Remove(tmp.Name())
		return fmt.Errorf("persist: compact: %w", err)
	}

	if err := os.Rename(tmp.Name(), l.path); err != nil {
		_ = os.Remove(tmp.Name())
		return fmt.Errorf("persist: compact: %w", err)
	}
	syncDir(filepath.Dir(l.path))

	// The old handle still points at the replaced file, so later writes must go to the new one.
	f, err := os.OpenFile(l.path, os.O_RDWR|os.O_APPEND, 0)
	if err != nil {
		l.err = fmt.Errorf("persist: compact: reopen: %w", err)
		return l.err
	}
	_ = l.f.Close()
	l.f = f

	return nil
}

// latest returns the encoded record of the last set of each key that is not deleted afterwards,
// in the order those sets were written. Keeping that order means structures whose changes depend
// on order (e.g. a stack) can replay the result.
func (l *Log[K, V]) latest(size int64) ([][]byte, error) {
	type entry struct {
		index   int
		payload []byte // nil if the latest change deleted the key
	}
	latest := make(map[K]entry)

	var n int
	_, err := scanRecords(io.NewSectionReader(l.f, 0, size), size, func(payload []byte) error {
		var c journal.Change[K, V]
		if err := l.cfg.codec.Unmarshal(payload, &c); err != nil {
			return fmt.Errorf("persist: compact: decode record %d: %w", n+1, err)
		}
		if c.Deleted {
			payload = nil
		}
		latest[c.Key] = entry{index: n, payload: payload}
		n++
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("persist: compact: %w", err)
	}

	entries := make([]entry, 0, len(latest))
	for _, e := range latest {
		if e.payload != nil {
			entries = append(entries, e)
		}
	}
	slices.SortFunc(entries, func(a, b entry) int { return a.index - b.index })

	records := make([][]byte, len(entries))
	for i, e := range entries {
		records[i] = e.payload
	}
	return records, nil
}

func writeAll(f *os.File, records [][]byte, perm os.FileMode) error {
	for _, payload := range records {
		if _, err := f.Write(encodeRecord(payload)); err != nil {
			_ = f.Close()
			return err
		}
	}
	if err := f.Chmod(perm); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// syncDir makes a rename in dir durable. It is best effort: some platforms cannot sync directories.
func syncDir(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}

// Close stops recording changes, flushes the log to disk and closes it. It returns any error that
// stopped changes from being written earlier.
func (l *Log[K, V]) Close() error {
	l.mu.Lock()
	if l.f == nil || l.closing {
		l.mu.Unlock()
		return ErrClosed
	}
	l.closing = true
	l.mu.Unlock()

	// Unsubscribe without holding l.mu: append runs under the structure's lock and then takes l.mu,
	// so taking them in the other order here could deadlock.
	l.s.OnChange(nil)

	l.mu.Lock()
	defer l.mu.Unlock()

	syncErr := l.f.Sync()
	closeErr := l.f.Close()
	l.f = nil

	return errors.Join(l.err, syncErr, closeErr)
}
