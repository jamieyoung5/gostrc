<div align="center">
    <h1>gostrc</h1>

[![Ci](https://github.com/jamieyoung5/gostrc/actions/workflows/ci.yaml/badge.svg)](https://github.com/jamieyoung5/gostrc/actions/workflows/ci.yaml)
[![codecov](https://codecov.io/gh/jamieyoung5/gostrc/graph/badge.svg?token=YOUR_TOKEN_ID)](https://codecov.io/gh/jamieyoung5/gostrc)
[![Go Report Card](https://goreportcard.com/badge/github.com/jamieyoung5/gostrc)](https://goreportcard.com/report/jamieyoung5/gostrc)
[![Go Reference](https://pkg.go.dev/badge/github.com/jamieyoung5/gostrc.svg)](https://pkg.go.dev/github.com/jamieyoung5/gostrc)

This repository is a compilation of various algorithm and data structure implementations in Go, developed during university or for personal projects.

</div>

## Implementations

This collection currently includes:

- **Dancing Links (Algorithm X):** An implementation of Knuth's Algorithm X using the Dancing Links (DLX) technique for solving exact cover problems. (Found in `dlx/dlx.go`, `dlx/column.go`)
- **Thread-Safe Stack:** A generic, concurrent-safe Stack implementation. (Found in `stack.go`)
- **Thread-Safe Circular Queue:** A generic, concurrent-safe, fixed-size circular queue. (Found in `circular_queue.go`)
- **Thread-Safe Trie:** Concurrent-safe trie implementation. (Found in `trie.go`)
- **Thread-Safe Directed Graph:** A generic, concurrent-safe directed graph with values on its edges, indexed by both outgoing and incoming edges. (Found in `directional_graph.go`)
- **Thread-Safe Graph:** A generic, concurrent-safe undirected graph with values on its edges. (Found in `graph.go`)
- **Thread-Safe Cache:** A generic map guarded by a mutex. (Found in `cache/simple.go`)
- **Slice Utilities:** A set of generic helper functions for common slice operations, such as:
    - `RandomSubset`
    - `Reverse`
    - `Equal`
    - `CountDuplicates`
    - `Counts` (Found in `sliceutil/sliceutil.go`)
- **String Utilities:** helper functions for common string related operations, such as:
    - `MaxLen`
    - `MaxVisibleLen`
    - `PadBlock`
    - `PadVisibleBlock`
    - `PadRows`
    - `PadVisibleRows`
    - `SideBySide` (Found in `strutil/strutil.go`)
- **Persistence:** Save any of the data structures above (except Dancing Links and the utilities) to an append-only log file and restore them from it, with compaction and crash recovery. (Found in `persist/`, built on the change events in `journal/`)

## Persistence

Every data structure reports its changes as `journal.Change` values (an entry being set or deleted) and can replay them. `persist` writes these to a file without knowing about any specific data structure:

```go
s := gostrc.NewStack[int]()

log, err := persist.Open("stack.log", s) // replays stack.log into s, then logs every change
if err != nil {
    return err
}
defer log.Close()

s.Push(1) // written to stack.log in the background, and on disk within about a second

log.Flush() // wait until every change so far is on disk
```

The log is compacted automatically as it grows, and locked while open so only one `Log` can use it.

Options: `persist.WithCodec(persist.Gob)` (JSON is the default), `persist.WithSync()` to fsync every change before the method that made it returns, `persist.WithPerm(0o600)`.

## Installation

```bash
go get github.com/jamieyoung5/gostrc
```
