package xcontainer_test

import (
	"cmp"
	"maps"
	"math"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"github.com/peng-qing/go_tools/xcontainer"
)

func assertSortedMapPanic(t *testing.T, f func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Error("expected panic")
		}
	}()
	f()
}

// Check both traversal directions, endpoints, lookups and snapshots after mutations.
func assertSortedMapState(t *testing.T, m *xcontainer.SortedMap[int, int], want map[int]int, compare func(int, int) int) {
	t.Helper()
	keys := make([]int, 0, len(want))
	for k := range want {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, compare)
	if m.Size() != len(want) || m.Empty() != (len(want) == 0) {
		t.Fatalf("size/empty mismatch: size=%d empty=%v want size=%d", m.Size(), m.Empty(), len(want))
	}
	if got := m.Keys(); !slices.Equal(got, keys) {
		t.Fatalf("Keys()=%v want %v", got, keys)
	}
	if got := m.MapElements(); !maps.Equal(got, want) {
		t.Fatalf("MapElements()=%v want %v", got, want)
	}
	values, entries := m.Values(), m.Entries()
	if len(values) != len(keys) || len(entries) != len(keys) {
		t.Fatal("snapshot length mismatch")
	}
	for i, k := range keys {
		v, ok := m.Get(k)
		if !ok || !m.Exists(k) || v != want[k] {
			t.Fatalf("lookup %d: (%d,%v) want %d", k, v, ok, want[k])
		}
		if values[i] != want[k] || entries[i] == nil || entries[i].Key != k || entries[i].Value != want[k] {
			t.Fatalf("snapshot mismatch at index %d", i)
		}
	}
	first, firstOK := m.First()
	last, lastOK := m.Last()
	if len(keys) == 0 {
		if first != nil || firstOK || last != nil || lastOK {
			t.Fatal("empty endpoints must be nil,false")
		}
	} else if !firstOK || !lastOK || first == nil || last == nil || first.Key != keys[0] || last.Key != keys[len(keys)-1] || first.Value != want[first.Key] || last.Value != want[last.Key] {
		t.Fatal("endpoint mismatch")
	}
	var forward, backward []int
	m.Range(func(k, v int) bool {
		if len(forward) >= len(keys) || v != want[k] {
			t.Fatal("invalid forward traversal or cycle")
		}
		forward = append(forward, k)
		return true
	})
	m.RangeReverse(func(k, v int) bool {
		if len(backward) >= len(keys) || v != want[k] {
			t.Fatal("invalid reverse traversal or cycle")
		}
		backward = append(backward, k)
		return true
	})
	if !slices.Equal(forward, keys) {
		t.Fatalf("forward=%v want %v", forward, keys)
	}
	slices.Reverse(keys)
	if !slices.Equal(backward, keys) {
		t.Fatalf("backward=%v want %v", backward, keys)
	}
}

func TestSortedMapBasicOperations(t *testing.T) {
	m := xcontainer.NewOrderedMap[int, int]()
	want := map[int]int{}
	assertSortedMapState(t, m, want, cmp.Compare[int])
	if v, ok := m.Get(99); ok || v != 0 || m.Exists(99) || m.Delete(99) {
		t.Fatal("missing key must not exist")
	}
	// Exercise empty, head, tail and middle insertion paths.
	for _, k := range []int{30, 10, 50, 20, 40, 0} {
		if !m.Insert(k, k*10) {
			t.Fatalf("Insert(%d) did not report new key", k)
		}
		want[k] = k * 10
		assertSortedMapState(t, m, want, cmp.Compare[int])
	}
	if m.Insert(20, 123) {
		t.Fatal("updating existing key must return false")
	}
	want[20] = 123
	assertSortedMapState(t, m, want, cmp.Compare[int])
	// Remove head, tail, middle and eventually the only remaining node.
	for _, k := range []int{0, 50, 20, 10, 40, 30} {
		if !m.Delete(k) || m.Delete(k) || m.Exists(k) {
			t.Fatalf("unexpected deletion result for %d", k)
		}
		if v, ok := m.Get(k); ok || v != 0 {
			t.Fatalf("deleted key %d remains readable", k)
		}
		delete(want, k)
		assertSortedMapState(t, m, want, cmp.Compare[int])
	}
	m.Insert(7, 70)
	assertSortedMapState(t, m, map[int]int{7: 70}, cmp.Compare[int])
}

func TestSortedMapConstructorsAndClear(t *testing.T) {
	assertSortedMapPanic(t, func() { xcontainer.NewSortedMap[int, int](nil) })
	type userID int64
	ids := xcontainer.NewOrderedMap[userID, string]()
	ids.Insert(2, "two")
	ids.Insert(1, "one")
	if !slices.Equal(ids.Keys(), []userID{1, 2}) {
		t.Fatal("named integer keys not ordered")
	}
	stringsMap := xcontainer.NewOrderedMap[string, int]()
	stringsMap.Insert("z", 1)
	stringsMap.Insert("a", 2)
	if !slices.Equal(stringsMap.Keys(), []string{"a", "z"}) {
		t.Fatal("string keys not ordered")
	}
	desc := func(a, b int) int { return cmp.Compare(b, a) }
	m := xcontainer.NewSortedMap[int, int](desc)
	for _, k := range []int{3, 1, 2} {
		m.Insert(k, k)
	}
	assertSortedMapState(t, m, map[int]int{1: 1, 2: 2, 3: 3}, desc)
	m.Clear()
	m.Clear()
	assertSortedMapState(t, m, map[int]int{}, desc)
	m.Insert(1, 10)
	m.Insert(2, 20)
	assertSortedMapState(t, m, map[int]int{1: 10, 2: 20}, desc)
}

func TestSortedMapEquivalentKeysStableOrder(t *testing.T) {
	// Equal comparison results do not imply map-key equality.
	// Include an upper boundary so equivalent keys are inserted in the middle,
	// rather than only testing the optimized append path.
	for _, input := range [][]string{
		{"Go", "go", "GO"},
		{"a", "z", "Go", "go", "GO"},
		{"Go", "z", "go", "GO"},
	} {
		t.Run(strings.Join(input, "_"), func(t *testing.T) {
			compare := func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) }
			m := xcontainer.NewSortedMap[string, int](compare)
			for i, k := range input {
				if !m.Insert(k, i) {
					t.Fatalf("distinct key %q treated as update", k)
				}
			}
			want := slices.Clone(input)
			slices.SortStableFunc(want, compare)
			if got := m.Keys(); !slices.Equal(got, want) {
				t.Fatalf("equivalent-key order=%v want %v", got, want)
			}
			if m.Insert("go", 99) || m.Size() != len(input) {
				t.Fatal("update changed size")
			}
			if !slices.Equal(m.Keys(), want) {
				t.Fatal("update changed order")
			}
			if !m.Delete("Go") || !m.Exists("go") || !m.Exists("GO") {
				t.Fatal("deletion must use exact key equality")
			}
		})
	}
}

func TestSortedMapStructKeys(t *testing.T) {
	type key struct{ Group, ID int }
	m := xcontainer.NewSortedMap[key, string](func(a, b key) int {
		if c := cmp.Compare(a.Group, b.Group); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	for _, k := range []key{{2, 1}, {1, 2}, {1, 1}} {
		m.Insert(k, "value")
	}
	if !slices.Equal(m.Keys(), []key{{1, 1}, {1, 2}, {2, 1}}) {
		t.Fatal("struct keys not ordered")
	}
	if v, ok := m.Get(key{1, 2}); !ok || v != "value" {
		t.Fatal("struct key lookup failed")
	}
}

func TestSortedMapSnapshotsIndependent(t *testing.T) {
	m := xcontainer.NewOrderedMap[int, int]()
	m.Insert(1, 10)
	m.Insert(2, 20)
	keys, values, entries, elements := m.Keys(), m.Values(), m.Entries(), m.MapElements()
	first, _ := m.First()
	last, _ := m.Last()
	keys[0], values[0] = 99, 99
	entries[0].Key, entries[0].Value = 99, 99
	first.Key, first.Value = 99, 99
	last.Key, last.Value = 99, 99
	delete(elements, 1)
	elements[2], elements[3] = 99, 30
	assertSortedMapState(t, m, map[int]int{1: 10, 2: 20}, cmp.Compare[int])
	old := m.Entries()
	m.Insert(1, 100)
	m.Delete(2)
	m.Clear()
	if len(old) != 2 || old[0].Value != 10 || old[1].Value != 20 {
		t.Fatal("container mutations changed an existing snapshot")
	}
}

func TestSortedMapTraversal(t *testing.T) {
	for _, empty := range []bool{true, false} {
		name := "populated"
		if empty {
			name = "empty"
		}
		t.Run(name, func(t *testing.T) {
			m := xcontainer.NewOrderedMap[int, int]()
			var want []int
			if !empty {
				for _, k := range []int{3, 1, 2} {
					m.Insert(k, k*10)
				}
				want = []int{1, 2, 3}
			}
			m.Range(nil)
			m.RangeReverse(nil)
			for _, reverse := range []bool{false, true} {
				sequence := m.Iter()
				expected := slices.Clone(want)
				if reverse {
					sequence = m.BackwardIter()
					slices.Reverse(expected)
				}
				// A sequence may be traversed again after a completed traversal.
				for repeat := 0; repeat < 2; repeat++ {
					var got []int
					for k, v := range sequence {
						if len(got) >= len(expected) || v != k*10 {
							t.Fatal("invalid iterator output")
						}
						got = append(got, k)
					}
					if !slices.Equal(got, expected) {
						t.Fatalf("iterator=%v want %v", got, expected)
					}
				}
				count := 0
				for k := range sequence {
					count++
					if k != expected[0] {
						t.Fatal("unexpected first key")
					}
					break
				}
				wantCount := 0
				if !empty {
					wantCount = 1
				}
				if count != wantCount {
					t.Fatalf("early break visited %d elements", count)
				}
				count = 0
				visit := m.Range
				if reverse {
					visit = m.RangeReverse
				}
				visit(func(k, v int) bool { count++; return false })
				if count != wantCount {
					t.Fatal("callback did not stop immediately")
				}
			}
		})
	}
}

func TestSortedMapRejectNaN(t *testing.T) {
	m := xcontainer.NewOrderedMap[float64, int]()
	m.Insert(1, 10)
	assertSortedMapPanic(t, func() { m.Insert(math.NaN(), 99) })
	if m.Size() != 1 || !slices.Equal(m.Keys(), []float64{1}) {
		t.Fatal("NaN insertion changed container")
	}
	m.Insert(math.Inf(-1), 1)
	m.Insert(math.Inf(1), 2)
	m.Insert(0, 3)
	if m.Insert(math.Copysign(0, -1), 4) {
		t.Fatal("signed zero should update the same map key")
	}
	if v, ok := m.Get(0); !ok || v != 4 {
		t.Fatal("signed zero update failed")
	}
	if !slices.Equal(m.Keys(), []float64{math.Inf(-1), 0, 1, math.Inf(1)}) {
		t.Fatal("float order mismatch")
	}
	type key struct{ Number float64 }
	compound := xcontainer.NewSortedMap[key, int](func(a, b key) int { return cmp.Compare(a.Number, b.Number) })
	assertSortedMapPanic(t, func() { compound.Insert(key{math.NaN()}, 1) })
	if !compound.Empty() {
		t.Fatal("compound NaN key was inserted")
	}
}

func TestSortedMapComparatorPanicLeavesStateUnchanged(t *testing.T) {
	for failAt := 1; failAt <= 4; failAt++ {
		calls, armed := 0, false
		m := xcontainer.NewSortedMap[int, int](func(a, b int) int {
			if armed {
				calls++
				if calls == failAt {
					panic("comparison failed")
				}
			}
			return cmp.Compare(a, b)
		})
		want := map[int]int{10: 10, 20: 20, 30: 30, 50: 50}
		for _, k := range []int{10, 20, 30, 50} {
			m.Insert(k, k)
		}
		armed = true
		assertSortedMapPanic(t, func() { m.Insert(25, 25) })
		armed = false
		if calls != failAt {
			t.Fatalf("comparison calls=%d want %d", calls, failAt)
		}
		assertSortedMapState(t, m, want, cmp.Compare[int])
		m.Insert(25, 25)
		want[25] = 25
		assertSortedMapState(t, m, want, cmp.Compare[int])
	}
}

func TestSortedMapRandomizedOperations(t *testing.T) {
	for _, descending := range []bool{false, true} {
		compare := cmp.Compare[int]
		if descending {
			compare = func(a, b int) int { return cmp.Compare(b, a) }
		}
		m := xcontainer.NewSortedMap[int, int](compare)
		want := make(map[int]int)
		rng := rand.New(rand.NewSource(20261202))
		for step := 0; step < 1000; step++ {
			key, value := rng.Intn(61)-30, rng.Intn(1000)
			switch rng.Intn(20) {
			case 0:
				m.Clear()
				clear(want)
			case 1, 2, 3, 4, 5, 6:
				_, exists := want[key]
				if m.Delete(key) != exists {
					t.Fatalf("step %d: Delete mismatch", step)
				}
				delete(want, key)
			default:
				_, exists := want[key]
				if m.Insert(key, value) != !exists {
					t.Fatalf("step %d: Insert mismatch", step)
				}
				want[key] = value
			}
			assertSortedMapState(t, m, want, compare)
		}
	}
}
