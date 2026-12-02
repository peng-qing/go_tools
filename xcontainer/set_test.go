package xcontainer_test

import (
	"testing"

	"github.com/peng-qing/go_tools/xcontainer"
)

func makeSet[T comparable](values ...T) *xcontainer.Set[T] {
	s := xcontainer.NewSet[T]()
	s.Add(values...)
	return s
}

// assertSet compares contents without depending on map iteration order.
func assertSet[T comparable](t *testing.T, s *xcontainer.Set[T], want ...T) {
	t.Helper()
	expected := make(map[T]struct{}, len(want))
	for _, v := range want {
		expected[v] = struct{}{}
	}
	if s.Count() != len(expected) {
		t.Fatalf("Count() = %d, want %d; values=%v", s.Count(), len(expected), s.Values())
	}
	if s.Empty() != (len(expected) == 0) {
		t.Fatalf("Empty() = %v", s.Empty())
	}
	seen := make(map[T]struct{})
	for _, v := range s.Values() {
		if _, ok := expected[v]; !ok {
			t.Fatalf("unexpected value: %v", v)
		}
		if _, ok := seen[v]; ok {
			t.Fatalf("duplicate value: %v", v)
		}
		seen[v] = struct{}{}
	}
	if len(seen) != len(expected) {
		t.Fatalf("Values() = %v, want %v", seen, expected)
	}
	for v := range expected {
		if !s.Contains(v) {
			t.Fatalf("Contains(%v) = false", v)
		}
	}
}

func TestSetBasicOperations(t *testing.T) {
	s := xcontainer.NewSet[int]()
	assertSet(t, s)
	if s.Contains(99) {
		t.Fatal("new set contains an element")
	}
	s.Add()
	s.Delete()
	s.Remove(99)
	assertSet(t, s)
	s.Push(0)
	s.Push(0)
	assertSet(t, s, 0)
	s.Add(1, 2, 2, 3, 0)
	assertSet(t, s, 0, 1, 2, 3)
	s.Remove(2)
	s.Remove(99)
	if s.Contains(2) {
		t.Fatal("Remove did not delete element")
	}
	assertSet(t, s, 0, 1, 3)
	s.Delete(0, 1, 1, 99)
	assertSet(t, s, 3)
	s.Clear()
	s.Clear()
	assertSet(t, s)
	s.Push(4)
	s.Add(5)
	assertSet(t, s, 4, 5)
}

func TestSetComparableTypes(t *testing.T) {
	t.Run("strings", func(t *testing.T) { assertSet(t, makeSet("", "alpha", "alpha", "beta"), "", "alpha", "beta") })
	t.Run("structs", func(t *testing.T) {
		type key struct {
			ID   int
			Name string
		}
		a, b := key{1, "a"}, key{2, "b"}
		assertSet(t, makeSet(a, a, b), a, b)
	})
	t.Run("pointer identity", func(t *testing.T) {
		a, b := new(int), new(int)
		assertSet(t, makeSet(a, a, b, (*int)(nil)), a, b, (*int)(nil))
	})
}

func TestSetValuesIndependent(t *testing.T) {
	s := makeSet(1, 2, 3)
	values := s.Values()
	values[0] = 99
	assertSet(t, s, 1, 2, 3)
	s.Clear()
	if len(values) != 3 {
		t.Fatal("Clear changed returned slice")
	}
}

func TestSetTraversal(t *testing.T) {
	for _, name := range []string{"Iter", "ForEach", "Range"} {
		t.Run(name, func(t *testing.T) {
			for _, values := range [][]int{nil, {1, 2, 3}} {
				s := makeSet(values...)
				seen := makeSet[int]()
				calls := 0
				visit := func(v int) {
					calls++
					if seen.Contains(v) {
						t.Fatalf("duplicate visit: %d", v)
					}
					if !s.Contains(v) {
						t.Fatalf("unexpected visit: %d", v)
					}
					seen.Push(v)
				}
				switch name {
				case "Iter":
					for v := range s.Iter() {
						visit(v)
					}
				case "ForEach":
					s.ForEach(func(v int) bool { visit(v); return true })
				case "Range":
					s.Range(visit)
				}
				if calls != len(values) {
					t.Fatalf("calls=%d, want %d", calls, len(values))
				}
				assertSet(t, seen, values...)
			}
		})
	}
}

func TestSetTraversalEarlyStop(t *testing.T) {
	s := makeSet(1, 2, 3, 4)
	for _, limit := range []int{1, 2} {
		calls := 0
		for range s.Iter() {
			calls++
			if calls == limit {
				break
			}
		}
		if calls != limit {
			t.Fatalf("Iter calls=%d, want %d", calls, limit)
		}
		calls = 0
		s.ForEach(func(int) bool { calls++; return calls < limit })
		if calls != limit {
			t.Fatalf("ForEach calls=%d, want %d", calls, limit)
		}
	}
	// A returned sequence can be traversed again.
	seq := s.Iter()
	for i := 0; i < 2; i++ {
		calls := 0
		for range seq {
			calls++
		}
		if calls != 4 {
			t.Fatalf("iteration %d: calls=%d", i, calls)
		}
	}
	assertSet(t, s, 1, 2, 3, 4)
}

func TestSetMergeAndSubtract(t *testing.T) {
	s, other := makeSet(1, 2), makeSet(2, 3)
	s.Merge(other)
	assertSet(t, s, 1, 2, 3)
	assertSet(t, other, 2, 3)
	s.Merge(s)
	s.Merge(makeSet[int]())
	assertSet(t, s, 1, 2, 3)
	s.Subtract(nil)
	s.Subtract(makeSet[int]())
	assertSet(t, s, 1, 2, 3)
	s.Subtract(other)
	assertSet(t, s, 1)
	assertSet(t, other, 2, 3)
	s.Subtract(s)
	assertSet(t, s)
	s.Merge(other)
	assertSet(t, s, 2, 3)
}

func TestSetAlgebra(t *testing.T) {
	operations := []struct {
		name    string
		apply   func(*xcontainer.Set[int], *xcontainer.Set[int]) *xcontainer.Set[int]
		include func(bool, bool) bool
	}{
		{"Union", (*xcontainer.Set[int]).Union, func(a, b bool) bool { return a || b }},
		{"Intersect", (*xcontainer.Set[int]).Intersect, func(a, b bool) bool { return a && b }},
		{"Difference", (*xcontainer.Set[int]).Difference, func(a, b bool) bool { return a && !b }},
		{"SymmetricDifference", (*xcontainer.Set[int]).SymmetricDifference, func(a, b bool) bool { return a != b }},
	}
	// Exhaust all pairs of subsets of {0,1,2}; this covers empty, equal,
	// overlapping, disjoint and differently sized operands in both orders.
	for _, op := range operations {
		t.Run(op.name, func(t *testing.T) {
			for left := 0; left < 8; left++ {
				for right := 0; right < 8; right++ {
					a, b := makeSet[int](), makeSet[int]()
					var av, bv, want []int
					for v := 0; v < 3; v++ {
						inA, inB := left&(1<<v) != 0, right&(1<<v) != 0
						if inA {
							a.Push(v)
							av = append(av, v)
						}
						if inB {
							b.Push(v)
							bv = append(bv, v)
						}
						if op.include(inA, inB) {
							want = append(want, v)
						}
					}
					result := op.apply(a, b)
					if result == a || result == b {
						t.Fatal("operation returned an operand instead of an independent set")
					}
					assertSet(t, result, want...)
					assertSet(t, a, av...)
					assertSet(t, b, bv...)
					result.Push(99)
					result.Remove(0)
					assertSet(t, a, av...)
					assertSet(t, b, bv...)
					a.Push(100)
					b.Push(101)
					if result.Contains(100) || result.Contains(101) {
						t.Fatal("result aliases operand storage")
					}
				}
			}
			// Also pass the same pointer as both operands.
			s := makeSet(1, 2)
			result := op.apply(s, s)
			if op.include(true, true) {
				assertSet(t, result, 1, 2)
			} else {
				assertSet(t, result)
			}
			result.Push(99)
			assertSet(t, s, 1, 2)
		})
	}
}
