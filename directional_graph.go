package gostrc

import (
	"fmt"
	"iter"
	"maps"
	"sync"

	"github.com/jamieyoung5/gostrc/journal"
)

// DiGraph is a directed graph of edges between nodes identified by K, each edge holding a value E.
// A node exists only while it has edges.
// https://en.wikipedia.org/wiki/Directed_graph
//
// DiGraph implements journal.Journaled, keyed by EdgeKey.
type DiGraph[K comparable, E any] struct {
	mu sync.Mutex

	outgoing map[K]map[K]E
	incoming map[K]map[K]E
	hook     journal.Hook[EdgeKey[K], E]
}

func NewDiGraph[K comparable, E any]() *DiGraph[K, E] {
	return &DiGraph[K, E]{
		outgoing: make(map[K]map[K]E),
		incoming: make(map[K]map[K]E),
	}
}

// Edge returns the edge from one node to another
func (dg *DiGraph[K, E]) Edge(from, to K) (E, bool) {
	dg.mu.Lock()
	defer dg.mu.Unlock()

	e, ok := dg.outgoing[from][to]
	return e, ok
}

// AddEdge adds an edge from one node to another, and returns false if it already exists
func (dg *DiGraph[K, E]) AddEdge(from, to K, e E) bool {
	dg.mu.Lock()
	defer dg.mu.Unlock()

	if _, ok := dg.outgoing[from][to]; ok {
		return false
	}

	dg.addEdge(from, to, e)
	dg.hook.Put(EdgeKey[K]{From: from, To: to}, e)

	return true
}

// SetEdge sets the edge from one node to another and replaces it if it exists
func (dg *DiGraph[K, E]) SetEdge(from, to K, e E) {
	dg.mu.Lock()
	defer dg.mu.Unlock()

	dg.addEdge(from, to, e)
	dg.hook.Put(EdgeKey[K]{From: from, To: to}, e)
}

// RemoveEdge removes the edge from one node to another and returns it
func (dg *DiGraph[K, E]) RemoveEdge(from, to K) (E, bool) {
	dg.mu.Lock()
	defer dg.mu.Unlock()

	e, ok := dg.outgoing[from][to]
	if ok {
		dg.removeEdge(from, to)
		dg.hook.Delete(EdgeKey[K]{From: from, To: to})
	}

	return e, ok
}

// RemoveNode removes every edge to or from a node
func (dg *DiGraph[K, E]) RemoveNode(n K) {
	dg.mu.Lock()
	defer dg.mu.Unlock()

	for to := range dg.outgoing[n] {
		unlink(dg.incoming, to, n)
		dg.hook.Delete(EdgeKey[K]{From: n, To: to})
	}
	for from := range dg.incoming[n] {
		unlink(dg.outgoing, from, n)
		if from != n {
			dg.hook.Delete(EdgeKey[K]{From: from, To: n})
		}
	}

	delete(dg.outgoing, n)
	delete(dg.incoming, n)
}

// Out returns the edges leaving a node, keyed by the node they go to
func (dg *DiGraph[K, E]) Out(n K) map[K]E {
	dg.mu.Lock()
	defer dg.mu.Unlock()

	return maps.Clone(dg.outgoing[n])
}

// In returns the edges arriving at a node, keyed by the node they come from
func (dg *DiGraph[K, E]) In(n K) map[K]E {
	dg.mu.Lock()
	defer dg.mu.Unlock()

	return maps.Clone(dg.incoming[n])
}

// All returns every edge, keyed by the nodes it goes from and to.
func (dg *DiGraph[K, E]) All() iter.Seq2[EdgeKey[K], E] {
	dg.mu.Lock()
	type edge struct {
		key EdgeKey[K]
		val E
	}
	var all []edge
	for from, edges := range dg.outgoing {
		for to, e := range edges {
			all = append(all, edge{EdgeKey[K]{From: from, To: to}, e})
		}
	}
	dg.mu.Unlock()

	return func(yield func(EdgeKey[K], E) bool) {
		for _, e := range all {
			if !yield(e.key, e.val) {
				return
			}
		}
	}
}

// OnChange implements journal.Journaled
func (dg *DiGraph[K, E]) OnChange(f func(journal.Change[EdgeKey[K], E])) {
	dg.mu.Lock()
	defer dg.mu.Unlock()

	dg.hook.Subscribe(f)
}

// Apply implements journal.Journaled. Note that a delete must be for an edge that exists.
func (dg *DiGraph[K, E]) Apply(c journal.Change[EdgeKey[K], E]) error {
	dg.mu.Lock()
	defer dg.mu.Unlock()

	from, to := c.Key.From, c.Key.To
	_, exists := dg.outgoing[from][to]

	if c.Deleted {
		if !exists {
			return fmt.Errorf("%w: digraph delete of missing edge %v->%v", journal.ErrInvalidChange, from, to)
		}
		dg.removeEdge(from, to)
		return nil
	}

	dg.addEdge(from, to, c.Value)

	return nil
}

func (dg *DiGraph[K, E]) addEdge(from, to K, e E) {
	link(dg.outgoing, from, to, e)
	link(dg.incoming, to, from, e)
}

func (dg *DiGraph[K, E]) removeEdge(from, to K) {
	unlink(dg.outgoing, from, to)
	unlink(dg.incoming, to, from)
}

func link[K comparable, E any](m map[K]map[K]E, a, b K, e E) {
	if m[a] == nil {
		m[a] = make(map[K]E)
	}
	m[a][b] = e
}

func unlink[K comparable, E any](m map[K]map[K]E, a, b K) {
	delete(m[a], b)
	if len(m[a]) == 0 {
		delete(m, a)
	}
}
