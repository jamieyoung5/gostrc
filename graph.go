package gostrc

import (
	"maps"
	"sync"
)

// Graph is an undirected graph of edges between nodes identified by K, each edge holding a value E.
// There is at most one edge between two nodes, and a node exists only while it has edges.
// https://en.wikipedia.org/wiki/Graph_(discrete_mathematics)
type Graph[K comparable, E any] struct {
	mu sync.Mutex

	edges map[K]map[K]E
}

func NewGraph[K comparable, E any]() *Graph[K, E] {
	return &Graph[K, E]{edges: make(map[K]map[K]E)}
}

// Edge returns the edge between two nodes
func (g *Graph[K, E]) Edge(a, b K) (E, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	e, ok := g.edges[a][b]
	return e, ok
}

// AddEdge adds an edge between two nodes, returning false if it already exists
func (g *Graph[K, E]) AddEdge(a, b K, e E) bool {
	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.edges[a][b]; ok {
		return false
	}

	link(g.edges, a, b, e)
	link(g.edges, b, a, e)

	return true
}

// RemoveEdge removes the edge between two nodes and returns it
func (g *Graph[K, E]) RemoveEdge(a, b K) (E, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	e, ok := g.edges[a][b]
	if ok {
		unlink(g.edges, a, b)
		unlink(g.edges, b, a)
	}

	return e, ok
}

// RemoveNode removes every edge of a node and returns them, keyed by the node at the other end
func (g *Graph[K, E]) RemoveNode(n K) map[K]E {
	g.mu.Lock()
	defer g.mu.Unlock()

	removed := g.edges[n]
	delete(g.edges, n)

	for other := range removed {
		if other != n {
			unlink(g.edges, other, n)
		}
	}

	return removed
}

// Edges returns the edges of a node, keyed by the node at the other end
func (g *Graph[K, E]) Edges(n K) map[K]E {
	g.mu.Lock()
	defer g.mu.Unlock()

	return maps.Clone(g.edges[n])
}
