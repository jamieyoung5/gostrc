package gostrc_test

import (
	"maps"
	"testing"

	"github.com/jamieyoung5/gostrc"
)

func TestGraph_AddEdge(t *testing.T) {
	g := gostrc.NewGraph[string, int]()

	if !g.AddEdge("a", "b", 1) {
		t.Fatal("expected first add to succeed")
	}
	if g.AddEdge("b", "a", 2) {
		t.Error("expected reverse add to fail, it's the same edge")
	}

	if e, ok := g.Edge("a", "b"); !ok || e != 1 {
		t.Errorf("expected a-b = 1, got %d, %v", e, ok)
	}
	if e, ok := g.Edge("b", "a"); !ok || e != 1 {
		t.Errorf("expected b-a = 1, got %d, %v", e, ok)
	}
}

func TestGraph_Edges(t *testing.T) {
	g := gostrc.NewGraph[string, int]()
	g.AddEdge("a", "b", 1)
	g.AddEdge("c", "a", 2)

	if edges := g.Edges("a"); !maps.Equal(edges, map[string]int{"b": 1, "c": 2}) {
		t.Errorf("unexpected edges for a: %v", edges)
	}
	if edges := g.Edges("b"); !maps.Equal(edges, map[string]int{"a": 1}) {
		t.Errorf("unexpected edges for b: %v", edges)
	}
}

func TestGraph_RemoveEdge(t *testing.T) {
	g := gostrc.NewGraph[string, int]()
	g.AddEdge("a", "b", 1)

	if e, ok := g.RemoveEdge("b", "a"); !ok || e != 1 {
		t.Errorf("expected to remove b-a = 1, got %d, %v", e, ok)
	}
	if _, ok := g.RemoveEdge("a", "b"); ok {
		t.Error("expected second remove to fail")
	}
	if len(g.Edges("a")) != 0 || len(g.Edges("b")) != 0 {
		t.Error("expected no edges left")
	}
}

func TestGraph_RemoveNode(t *testing.T) {
	g := gostrc.NewGraph[string, int]()
	g.AddEdge("a", "b", 1)
	g.AddEdge("c", "a", 2)
	g.AddEdge("a", "a", 3)
	g.AddEdge("b", "c", 4)

	removed := g.RemoveNode("a")

	if !maps.Equal(removed, map[string]int{"b": 1, "c": 2, "a": 3}) {
		t.Errorf("unexpected removed edges: %v", removed)
	}
	if len(g.Edges("a")) != 0 {
		t.Error("expected a to have no edges")
	}
	if edges := g.Edges("b"); !maps.Equal(edges, map[string]int{"c": 4}) {
		t.Errorf("expected only b-c left on b, got %v", edges)
	}
	if edges := g.Edges("c"); !maps.Equal(edges, map[string]int{"b": 4}) {
		t.Errorf("expected only c-b left on c, got %v", edges)
	}
}

func TestGraph_SetEdge(t *testing.T) {
	g := gostrc.NewGraph[string, int]()
	g.SetEdge("a", "b", 1)
	g.SetEdge("b", "a", 2)

	if e, ok := g.Edge("a", "b"); !ok || e != 2 {
		t.Errorf("expected a-b = 2, got %d, %v", e, ok)
	}
	if edges := g.Edges("b"); !maps.Equal(edges, map[string]int{"a": 2}) {
		t.Errorf("unexpected edges for b: %v", edges)
	}
}

func TestGraph_All(t *testing.T) {
	g := gostrc.NewGraph[string, int]()
	g.AddEdge("a", "b", 1)
	g.AddEdge("c", "a", 2)
	g.AddEdge("d", "d", 3)

	got := make(map[gostrc.EdgeKey[string]]int)
	for k, e := range g.All() {
		got[k] = e
		g.RemoveEdge(k.From, k.To) // changing the graph while iterating is allowed
	}

	want := map[gostrc.EdgeKey[string]]int{{From: "a", To: "b"}: 1, {From: "c", To: "a"}: 2, {From: "d", To: "d"}: 3}
	if !maps.Equal(got, want) {
		t.Errorf("All() = %v; want %v", got, want)
	}
	if len(g.Edges("a")) != 0 {
		t.Error("expected every edge removed")
	}
}
