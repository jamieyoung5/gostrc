package gostrc

import (
	"maps"
	"sync"
)

// DiGraph is a directed graph of edges between nodes identified by K, each edge holding a value E.
// A node exists only while it has edges.
// https://en.wikipedia.org/wiki/Directed_graph
type DiGraph[K comparable, E any] struct {
	mu sync.Mutex

	outgoing map[K]map[K]E
	incoming map[K]map[K]E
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

// AddEdge adds an edge from one node to another, returning false if it already exists
func (dg *DiGraph[K, E]) AddEdge(from, to K, e E) bool {
	dg.mu.Lock()
	defer dg.mu.Unlock()

	if _, ok := dg.outgoing[from][to]; ok {
		return false
	}

	link(dg.outgoing, from, to, e)
	link(dg.incoming, to, from, e)

	return true
}

// RemoveEdge removes the edge from one node to another and returns it
func (dg *DiGraph[K, E]) RemoveEdge(from, to K) (E, bool) {
	dg.mu.Lock()
	defer dg.mu.Unlock()

	e, ok := dg.outgoing[from][to]
	if ok {
		unlink(dg.outgoing, from, to)
		unlink(dg.incoming, to, from)
	}

	return e, ok
}

// RemoveNode removes every edge to or from a node
func (dg *DiGraph[K, E]) RemoveNode(n K) {
	dg.mu.Lock()
	defer dg.mu.Unlock()

	for to := range dg.outgoing[n] {
		unlink(dg.incoming, to, n)
	}
	for from := range dg.incoming[n] {
		unlink(dg.outgoing, from, n)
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

func link[K comparable, E any](m map[K]map[K]E, a, b K, e E) {
	if m[a] == nil {
		m[a] = make(map[K]E)
	}
	m[a][b] = e
}

// unlink deletes m[a][b], dropping m[a] once it is empty
func unlink[K comparable, E any](m map[K]map[K]E, a, b K) {
	delete(m[a], b)
	if len(m[a]) == 0 {
		delete(m, a)
	}
}
