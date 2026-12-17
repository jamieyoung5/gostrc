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
// Changes are applied in memory, then written to the file by a background goroutine and synced to disk
// within about a second. Flush waits for every change so far to reach the disk. If a write fails, the
// change stays in memory, nothing more is logged, and the error is returned by Err, Flush, Compact and
// Close.
//
// The log is compacted in the background once it has doubled in size since it was last compacted.
package persist

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/jamieyoung5/gostrc/journal"
)

// ErrClosed is returned when using a Log after Close
var ErrClosed = errors.New("persist: log is closed")

// ErrLocked is returned by Open when another Log, in this process or another, has the file open.
// Files are only locked on Linux, macOS and the BSDs.
var ErrLocked = errors.New("persist: log is in use")

const (
	syncInterval = time.Second
	// maxPending is how many bytes of changes may wait to be written before changes block
	maxPending = 4 << 20
	// minCompactSize is the smallest log that is compacted automatically
	minCompactSize = 4 << 20
	// syncAll makes writeOut sync whatever it writes
	syncAll = math.MaxUint64
)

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

// WithSync makes every change reach the disk (fsync) before the method that made it returns, instead
// of being written in the background. This is much slower.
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

	// Locks are taken in the order compactMu, ioMu, mu.
	// compactMu allows one compaction at a time and keeps f open while one runs.
	compactMu sync.Mutex

	ioMu    sync.Mutex
	f       *os.File // nil once closed
	size    int64    // bytes of whole records in f
	written uint64   // number of records written to f
	synced  uint64   // number of records synced to disk
	failed  bool     // a write failed, so f may end in a partial record

	mu         sync.Mutex
	drained    sync.Cond // signalled when pending is taken to be written
	pending    []byte    // encoded records waiting to be written
	spare      []byte
	appended   uint64 // number of records added to pending
	err        error  // first error; once set, no more changes are logged
	closing    bool
	compacting bool
	compactAt  int64

	wake chan struct{}
	stop chan struct{}
	wg   sync.WaitGroup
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

	f, err := openLocked(path, cfg.perm)
	if err != nil {
		return nil, fmt.Errorf("persist: open: %w", err)
	}
	syncDir(filepath.Dir(path))

	l := &Log[K, V]{
		s:    s,
		path: path,
		cfg:  cfg,
		f:    f,
		wake: make(chan struct{}, 1),
		stop: make(chan struct{}),
	}
	l.drained.L = &l.mu

	if l.size, err = l.replay(); err != nil {
		_ = f.Close()
		return nil, err
	}
	l.compactAt = compactThreshold(l.size)

	l.wg.Add(1)
	go l.run()
	s.OnChange(l.append)

	return l, nil
}

// openLocked opens and locks the file at path, retrying if a compaction replaced the file in between
func openLocked(path string, perm os.FileMode) (*os.File, error) {
	for {
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_APPEND, perm)
		if err != nil {
			return nil, err
		}
		if err := lockFile(f); err != nil {
			_ = f.Close()
			return nil, err
		}

		opened, err := f.Stat()
		if err != nil {
			_ = f.Close()
			return nil, err
		}
		current, err := os.Stat(path)
		if err == nil && os.SameFile(opened, current) {
			return f, nil
		}
		_ = f.Close()
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
}

// replay applies every record in the file to s, removing an interrupted write at the end of the file.
// It returns the size of the file afterwards.
func (l *Log[K, V]) replay() (int64, error) {
	info, err := l.f.Stat()
	if err != nil {
		return 0, fmt.Errorf("persist: open: %w", err)
	}

	var n int
	end, err := scanRecords(l.f, info.Size(), func(payload []byte) error {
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
			return 0, fmt.Errorf("persist: remove interrupted write: %w", err)
		}
		if err := l.f.Sync(); err != nil {
			return 0, fmt.Errorf("persist: remove interrupted write: %w", err)
		}
	case err != nil:
		return 0, err
	}

	return end, nil
}

// append is registered with the structure's OnChange, so it runs under the structure's lock
func (l *Log[K, V]) append(c journal.Change[K, V]) {
	payload, err := l.cfg.codec.Marshal(c)

	l.mu.Lock()
	if l.err == nil && err != nil {
		l.err = fmt.Errorf("persist: encode: %w", err)
	}
	for l.err == nil && len(l.pending) > 0 && len(l.pending)+headerSize+len(payload) > maxPending {
		l.drained.Wait()
	}
	if l.err != nil {
		l.mu.Unlock()
		return
	}
	l.pending = appendRecord(l.pending, payload)
	l.appended++
	n := l.appended
	l.mu.Unlock()

	if l.cfg.sync {
		_ = l.writeOut(n)
		return
	}
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

// run writes changes as they arrive and syncs them a second after the first unsynced write
func (l *Log[K, V]) run() {
	defer l.wg.Done()

	var syncDue <-chan time.Time
	for {
		select {
		case <-l.stop:
			return
		case <-l.wake:
			_ = l.writeOut(0)
			if syncDue == nil {
				syncDue = time.After(syncInterval)
			}
		case <-syncDue:
			syncDue = nil
			_ = l.writeOut(syncAll)
		}
	}
}

// writeOut writes the pending changes to the file. If syncTo is not 0, it then syncs the file unless
// the first syncTo records are synced already.
// It returns ErrClosed after Close, or the error it ran into, which is also kept for Err.
func (l *Log[K, V]) writeOut(syncTo uint64) error {
	l.ioMu.Lock()
	defer l.ioMu.Unlock()

	if l.f == nil {
		return ErrClosed
	}
	if l.failed || (syncTo != 0 && l.synced >= syncTo) {
		return nil
	}

	l.mu.Lock()
	buf := l.pending
	l.pending, l.spare = l.spare, nil
	taken := l.appended
	l.drained.Broadcast()
	l.mu.Unlock()

	var err error
	if len(buf) > 0 {
		if _, err = l.f.Write(buf); err != nil {
			err = fmt.Errorf("persist: write: %w", err)
		} else {
			l.size += int64(len(buf))
			l.written = taken
		}
	}
	if err == nil && syncTo != 0 && l.synced < l.written {
		if err = l.f.Sync(); err != nil {
			err = fmt.Errorf("persist: sync: %w", err)
		} else {
			l.synced = l.written
		}
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	if err != nil {
		l.failed = true
		if l.err == nil {
			l.err = err
		}
		l.drained.Broadcast()
		return err
	}

	if cap(buf) <= maxPending {
		l.spare = buf[:0]
	}
	if l.size >= l.compactAt && !l.compacting && !l.closing {
		l.compacting = true
		l.wg.Add(1)
		go l.autoCompact()
	}
	return nil
}

// Err returns the first error that stopped changes from being written, if any
func (l *Log[K, V]) Err() error {
	l.mu.Lock()
	defer l.mu.Unlock()

	return l.err
}

// Flush writes every change made so far and waits for them to reach the disk
func (l *Log[K, V]) Flush() error {
	l.mu.Lock()
	n := l.appended
	l.mu.Unlock()

	if err := l.writeOut(max(n, 1)); err != nil {
		return err
	}
	return l.Err()
}

// Close stops recording changes, flushes the log to disk and closes it. It returns any error that
// stopped changes from being written earlier.
func (l *Log[K, V]) Close() error {
	l.mu.Lock()
	if l.closing {
		l.mu.Unlock()
		return ErrClosed
	}
	l.closing = true
	l.mu.Unlock()

	// Unsubscribe without holding a lock: append runs under the structure's lock and then takes l.mu,
	// so taking them in the other order here could deadlock.
	l.s.OnChange(nil)
	close(l.stop)
	l.wg.Wait()

	l.compactMu.Lock()
	defer l.compactMu.Unlock()

	_ = l.writeOut(syncAll)

	l.ioMu.Lock()
	closeErr := l.f.Close()
	l.f = nil
	l.ioMu.Unlock()

	return errors.Join(l.Err(), closeErr)
}

// syncDir makes a new or renamed file in dir durable. It is best effort: some platforms cannot sync
// directories.
func syncDir(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}
