package persist

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/jamieyoung5/gostrc/journal"
)

func compactThreshold(size int64) int64 {
	return max(minCompactSize, 2*size)
}

// Compact rewrites the log so it holds only the latest set of each key that still exists, followed by
// any changes made while it ran. Changes are not blocked while it runs.
//
// The new log is written to a temporary file and renamed over the old one, so the log is never left
// half-written.
func (l *Log[K, V]) Compact() error {
	l.compactMu.Lock()
	defer l.compactMu.Unlock()

	l.mu.Lock()
	closing := l.closing
	l.mu.Unlock()
	if closing {
		return ErrClosed
	}

	return l.compact()
}

func (l *Log[K, V]) autoCompact() {
	defer l.wg.Done()

	l.compactMu.Lock()
	defer l.compactMu.Unlock()

	l.ioMu.Lock()
	size := l.size
	l.ioMu.Unlock()

	l.mu.Lock()
	due := !l.closing && size >= l.compactAt
	l.mu.Unlock()

	var err error
	if due {
		err = l.compact()
	}

	l.mu.Lock()
	l.compacting = false
	if err != nil {
		// Try again once the log has doubled
		l.compactAt = compactThreshold(size)
	}
	l.mu.Unlock()
}

// compact must be called with compactMu held and the log open
func (l *Log[K, V]) compact() error {
	if err := l.writeOut(0); err != nil {
		return err
	}
	if err := l.Err(); err != nil {
		return err
	}

	l.ioMu.Lock()
	old, start := l.f, l.size
	l.ioMu.Unlock()

	records, err := l.latest(old, start)
	if err != nil {
		return err
	}

	tmp, err := os.CreateTemp(filepath.Dir(l.path), filepath.Base(l.path)+".compact-*")
	if err != nil {
		return fmt.Errorf("persist: compact: %w", err)
	}
	done := false
	defer func() {
		if !done {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()

	var size int64
	w := bufio.NewWriterSize(tmp, 64<<10)
	var buf []byte
	for _, payload := range records {
		buf = appendRecord(buf[:0], payload)
		if _, err := w.Write(buf); err != nil {
			return fmt.Errorf("persist: compact: %w", err)
		}
		size += int64(len(buf))
	}
	if err := w.Flush(); err != nil {
		return fmt.Errorf("persist: compact: %w", err)
	}

	// Copy what was written since, first without blocking writes, then the rest with them blocked
	l.ioMu.Lock()
	mid := l.size
	l.ioMu.Unlock()
	if _, err := io.Copy(tmp, io.NewSectionReader(old, start, mid-start)); err != nil {
		return fmt.Errorf("persist: compact: %w", err)
	}
	size += mid - start

	l.ioMu.Lock()
	defer l.ioMu.Unlock()

	if l.failed {
		return l.Err()
	}
	if _, err := io.Copy(tmp, io.NewSectionReader(old, mid, l.size-mid)); err != nil {
		return fmt.Errorf("persist: compact: %w", err)
	}
	size += l.size - mid

	info, err := old.Stat()
	if err != nil {
		return fmt.Errorf("persist: compact: %w", err)
	}
	if err := tmp.Chmod(info.Mode().Perm()); err != nil {
		return fmt.Errorf("persist: compact: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("persist: compact: %w", err)
	}
	if err := lockFile(tmp); err != nil {
		return fmt.Errorf("persist: compact: %w", err)
	}
	if err := os.Rename(tmp.Name(), l.path); err != nil {
		return fmt.Errorf("persist: compact: %w", err)
	}
	done = true
	syncDir(filepath.Dir(l.path))

	_ = old.Close()
	l.f, l.size, l.synced = tmp, size, l.written

	l.mu.Lock()
	l.compactAt = compactThreshold(size)
	l.mu.Unlock()

	return nil
}

// latest returns the payload of the last set of each key that is not deleted afterwards, in the order
// those sets were written. Keeping that order means structures whose changes depend on order (e.g. a
// stack) can replay the result.
func (l *Log[K, V]) latest(f io.ReaderAt, size int64) ([][]byte, error) {
	type entry struct {
		index   int
		payload []byte // nil if the latest change deleted the key
	}
	latest := make(map[K]entry)

	var n int
	_, err := scanRecords(f, size, func(payload []byte) error {
		var c journal.Change[K, V]
		if err := l.cfg.codec.Unmarshal(payload, &c); err != nil {
			return fmt.Errorf("decode record %d: %w", n+1, err)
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
