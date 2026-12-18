package gostrc

import (
	"fmt"
	"iter"
	"sync"

	"github.com/jamieyoung5/gostrc/journal"
)

// EdgeKey identifies an edge in a Graph or DiGraph when reporting changes through journal.Journaled.
// For a Graph, From is the node that was passed first to AddEdge.
type EdgeKey[K comparable] struct {
	From, To K
}

// Graph is an undirected graph of edges between nodes identified by K, each edge holding a value E.
// There is at most one edge between two nodes, and a node exists only while it has edges.
// https://en.wikipedia.org/wiki/Graph_(discrete_mathematics)
//
// Graph implements journal.Journaled, keyed by EdgeKey. An edge is always reported with its nodes in
// the order they were given to AddEdge, whichever order they are given in when it is removed.
type Graph[K comparable, E any] struct {
	mu sync.Mutex

	edges map[K]map[K]undirectedEdge[K, E]
	hook  journal.Hook[EdgeKey[K], E]
}

// undirectedEdge is stored under both of its nodes and remembers which one it was added from,
// so it is reported under the same EdgeKey when it is added and when it is removed
type undirectedEdge[K comparable, E any] struct {
	from K
	val  E
}

func (ue undirectedEdge[K, E]) key(a, b K) EdgeKey[K] {
	if ue.from == a {
		return EdgeKey[K]{From: a, To: b}
	}
	return EdgeKey[K]{From: b, To: a}
}

func NewGraph[K comparable, E any]() *Graph[K, E] {
	return &Graph[K, E]{edges: make(map[K]map[K]undirectedEdge[K, E])}
}

// Edge returns the edge between two nodes
func (g *Graph[K, E]) Edge(a, b K) (E, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	e, ok := g.edges[a][b]
	return e.val, ok
}

// AddEdge adds an edge between two nodes, returning false if it already exists
func (g *Graph[K, E]) AddEdge(a, b K, e E) bool {
	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.edges[a][b]; ok {
		return false
	}

	g.addEdge(a, b, e)
	g.hook.Put(EdgeKey[K]{From: a, To: b}, e)

	return true
}

// SetEdge sets the edge between two nodes, replacing it if it exists
func (g *Graph[K, E]) SetEdge(a, b K, e E) {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.hook.Put(g.setEdge(a, b, e), e)
}

// RemoveEdge removes the edge between two nodes and returns it
func (g *Graph[K, E]) RemoveEdge(a, b K) (E, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	e, ok := g.edges[a][b]
	if ok {
		g.removeEdge(a, b)
		g.hook.Delete(e.key(a, b))
	}

	return e.val, ok
}

// RemoveNode removes every edge of a node and returns them, keyed by the node at the other end
func (g *Graph[K, E]) RemoveNode(n K) map[K]E {
	g.mu.Lock()
	defer g.mu.Unlock()

	removed := g.edges[n]
	delete(g.edges, n)

	for other, e := range removed {
		if other != n {
			unlink(g.edges, other, n)
		}
		g.hook.Delete(e.key(n, other))
	}

	return values(removed)
}

// Edges returns the edges of a node, keyed by the node at the other end
func (g *Graph[K, E]) Edges(n K) map[K]E {
	g.mu.Lock()
	defer g.mu.Unlock()

	return values(g.edges[n])
}

// All returns every edge, each once, keyed by its nodes in the order they were given to AddEdge.
// It iterates over a copy, so the loop may change the graph.
func (g *Graph[K, E]) All() iter.Seq2[EdgeKey[K], E] {
	g.mu.Lock()
	type edge struct {
		key EdgeKey[K]
		val E
	}
	var all []edge
	for a, edges := range g.edges {
		for b, e := range edges {
			if e.from == a {
				all = append(all, edge{EdgeKey[K]{From: a, To: b}, e.val})
			}
		}
	}
	g.mu.Unlock()

	return func(yield func(EdgeKey[K], E) bool) {
		for _, e := range all {
			if !yield(e.key, e.val) {
				return
			}
		}
	}
}

// OnChange implements journal.Journaled
func (g *Graph[K, E]) OnChange(f func(journal.Change[EdgeKey[K], E])) {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.hook.Subscribe(f)
}

// Apply implements journal.Journaled. A delete must be for an edge that exists.
func (g *Graph[K, E]) Apply(c journal.Change[EdgeKey[K], E]) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	a, b := c.Key.From, c.Key.To
	_, exists := g.edges[a][b]

	if c.Deleted {
		if !exists {
			return fmt.Errorf("%w: graph delete of missing edge %v-%v", journal.ErrInvalidChange, a, b)
		}
		g.removeEdge(a, b)
		return nil
	}

	g.setEdge(a, b, c.Value)

	return nil
}

// setEdge sets the edge between a and b and returns its key. An edge that exists keeps the
// orientation it was added with.
func (g *Graph[K, E]) setEdge(a, b K, e E) EdgeKey[K] {
	if old, ok := g.edges[a][b]; ok && old.from != a {
		a, b = b, a
	}
	g.addEdge(a, b, e)

	return EdgeKey[K]{From: a, To: b}
}

func (g *Graph[K, E]) addEdge(a, b K, e E) {
	ue := undirectedEdge[K, E]{from: a, val: e}
	link(g.edges, a, b, ue)
	link(g.edges, b, a, ue)
}

func (g *Graph[K, E]) removeEdge(a, b K) {
	unlink(g.edges, a, b)
	unlink(g.edges, b, a)
}

func values[K comparable, E any](m map[K]undirectedEdge[K, E]) map[K]E {
	if m == nil {
		return nil
	}

	out := make(map[K]E, len(m))
	for k, e := range m {
		out[k] = e.val
	}
	return out
}
