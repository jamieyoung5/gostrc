package gostrc_test

import (
	"maps"
	"testing"

	"github.com/jamieyoung5/gostrc"
)

func TestDiGraph_AddEdge(t *testing.T) {
	g := gostrc.NewDiGraph[string, int]()

	if !g.AddEdge("a", "b", 1) {
		t.Fatal("expected first add to succeed")
	}
	if g.AddEdge("a", "b", 2) {
		t.Error("expected duplicate add to fail")
	}
	if !g.AddEdge("b", "a", 3) {
		t.Error("expected reverse edge to be separate")
	}

	if e, ok := g.Edge("a", "b"); !ok || e != 1 {
		t.Errorf("expected a->b = 1, got %d, %v", e, ok)
	}
	if e, ok := g.Edge("b", "a"); !ok || e != 3 {
		t.Errorf("expected b->a = 3, got %d, %v", e, ok)
	}
}

func TestDiGraph_InOut(t *testing.T) {
	g := gostrc.NewDiGraph[string, int]()
	g.AddEdge("a", "b", 1)
	g.AddEdge("a", "c", 2)
	g.AddEdge("c", "a", 3)

	if out := g.Out("a"); !maps.Equal(out, map[string]int{"b": 1, "c": 2}) {
		t.Errorf("unexpected out edges for a: %v", out)
	}
	if in := g.In("a"); !maps.Equal(in, map[string]int{"c": 3}) {
		t.Errorf("unexpected in edges for a: %v", in)
	}
	if in := g.In("b"); !maps.Equal(in, map[string]int{"a": 1}) {
		t.Errorf("unexpected in edges for b: %v", in)
	}
}

func TestDiGraph_RemoveEdge(t *testing.T) {
	g := gostrc.NewDiGraph[string, int]()
	g.AddEdge("a", "b", 1)

	if e, ok := g.RemoveEdge("a", "b"); !ok || e != 1 {
		t.Errorf("expected to remove a->b = 1, got %d, %v", e, ok)
	}
	if _, ok := g.RemoveEdge("a", "b"); ok {
		t.Error("expected second remove to fail")
	}
	if len(g.Out("a")) != 0 || len(g.In("b")) != 0 {
		t.Error("expected no edges left")
	}
	if !g.AddEdge("a", "b", 2) {
		t.Error("expected re-add after remove to succeed")
	}
}

func TestDiGraph_RemoveNode(t *testing.T) {
	g := gostrc.NewDiGraph[string, int]()
	g.AddEdge("a", "b", 1)
	g.AddEdge("c", "a", 2)
	g.AddEdge("a", "a", 3)
	g.AddEdge("b", "c", 4)

	g.RemoveNode("a")

	if len(g.Out("a")) != 0 || len(g.In("a")) != 0 {
		t.Error("expected a to have no edges")
	}
	if len(g.In("b")) != 0 || len(g.Out("c")) != 0 {
		t.Error("expected edges to a to be gone from the other side")
	}
	if _, ok := g.Edge("b", "c"); !ok {
		t.Error("expected unrelated edge b->c to remain")
	}
}

func TestDiGraph_SetEdge(t *testing.T) {
	dg := gostrc.NewDiGraph[string, int]()
	dg.SetEdge("a", "b", 1)
	dg.SetEdge("a", "b", 2)
	dg.SetEdge("b", "a", 3)

	if e, ok := dg.Edge("a", "b"); !ok || e != 2 {
		t.Errorf("expected a->b = 2, got %d, %v", e, ok)
	}
	if in := dg.In("b"); !maps.Equal(in, map[string]int{"a": 2}) {
		t.Errorf("unexpected In(b): %v", in)
	}
}

func TestDiGraph_All(t *testing.T) {
	dg := gostrc.NewDiGraph[string, int]()
	dg.AddEdge("a", "b", 1)
	dg.AddEdge("b", "a", 2)
	dg.AddEdge("c", "c", 3)

	got := make(map[gostrc.EdgeKey[string]]int)
	for k, e := range dg.All() {
		got[k] = e
		dg.RemoveEdge(k.From, k.To)
	}

	want := map[gostrc.EdgeKey[string]]int{{From: "a", To: "b"}: 1, {From: "b", To: "a"}: 2, {From: "c", To: "c"}: 3}
	if !maps.Equal(got, want) {
		t.Errorf("All() = %v; want %v", got, want)
	}
	if len(dg.Out("a")) != 0 || len(dg.In("a")) != 0 {
		t.Error("expected every edge removed")
	}
}
