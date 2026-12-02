package xcontainer_test

import (
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/peng-qing/go_tools/xcontainer"
)

type intSyncSet = xcontainer.SyncSet[int]

func newSyncSet(values ...int) *intSyncSet {
	s := xcontainer.NewSyncSet[int]()
	s.Add(values...)
	return s
}

func checkSyncValues(t *testing.T, got []int, want ...int) {
	t.Helper()
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("values = %v, want %v", got, want)
	}
}

func TestSyncSetBasic(t *testing.T) {
	s := newSyncSet()
	if !s.Empty() || s.Count() != 0 {
		t.Fatal("constructor returned nonempty set")
	}
	s.Push(1)
	s.Add(1, 2, 2, 3)
	s.Delete()
	s.Remove(9)
	if s.Empty() || s.Count() != 3 || !s.Contains(2) || s.Contains(9) {
		t.Fatal("unexpected membership after insertion")
	}
	snap := s.Values()
	s.Delete(1, 1, 9)
	s.Remove(2)
	checkSyncValues(t, snap, 1, 2, 3)
	checkSyncValues(t, s.Values(), 3)
	s.Clear()
	checkSyncValues(t, s.Values())
	s.Push(4)
	checkSyncValues(t, s.Values(), 4)
}

func TestSyncSetSnapshotTraversal(t *testing.T) {
	for _, method := range []string{"Iter", "ForEach", "Range"} {
		t.Run(method, func(t *testing.T) {
			s := newSyncSet(1, 2)
			seq := s.Iter()
			s.Push(3)
			seen := []int{}
			visit := func(v int) {
				if len(seen) == 0 {
					s.Clear()
					s.Push(99)
				}
				seen = append(seen, v)
			}
			// A regression that holds a read lock across visit must not hang the suite.
			done := make(chan struct{})
			go func() {
				defer close(done)
				switch method {
				case "Iter":
					for v := range seq {
						visit(v)
					}
				case "ForEach":
					s.ForEach(func(v int) bool { visit(v); return true })
				case "Range":
					s.Range(visit)
				}
			}()
			waitSyncSet(t, done)
			checkSyncValues(t, seen, 1, 2, 3)
			checkSyncValues(t, s.Values(), 99)
			checkSyncValues(t, slices.Collect(seq), 99)
		})
	}
	s := newSyncSet(1, 2, 3)
	calls := 0
	s.ForEach(func(int) bool { calls++; return false })
	if calls != 1 {
		t.Fatalf("ForEach called %d times", calls)
	}
	calls = 0
	for range s.Iter() {
		calls++
		break
	}
	if calls != 1 {
		t.Fatalf("Iter yielded %d times", calls)
	}
}

func TestSyncSetAlgebra(t *testing.T) {
	for _, tc := range []struct {
		name                string
		op                  func(*intSyncSet, *intSyncSet) *intSyncSet
		want, reverse, self []int
	}{
		{"Union", (*intSyncSet).Union, []int{1, 2, 3, 4}, []int{1, 2, 3, 4}, []int{1, 2, 3}},
		{"Intersect", (*intSyncSet).Intersect, []int{2}, []int{2}, []int{1, 2, 3}},
		{"Difference", (*intSyncSet).Difference, []int{1, 3}, []int{4}, nil},
		{"SymmetricDifference", (*intSyncSet).SymmetricDifference, []int{1, 3, 4}, []int{1, 3, 4}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := newSyncSet(1, 2, 3), newSyncSet(2, 4)
			for _, c := range []struct {
				x, y *intSyncSet
				want []int
			}{{a, b, tc.want}, {b, a, tc.reverse}, {a, a, tc.self}} {
				r := tc.op(c.x, c.y)
				checkSyncValues(t, r.Values(), c.want...)
				r.Push(99)
				r.Remove(2)
				checkSyncValues(t, a.Values(), 1, 2, 3)
				checkSyncValues(t, b.Values(), 2, 4)
			}
		})
	}
}

func TestSyncSetInPlace(t *testing.T) {
	a, b := newSyncSet(1, 2), newSyncSet(2, 3)
	a.Merge(nil)
	a.Merge(a)
	a.Subtract(nil)
	checkSyncValues(t, a.Values(), 1, 2)
	a.Merge(b)
	checkSyncValues(t, a.Values(), 1, 2, 3)
	a.Subtract(b)
	checkSyncValues(t, a.Values(), 1)
	checkSyncValues(t, b.Values(), 2, 3)
	a.Subtract(a)
	checkSyncValues(t, a.Values())
}

func waitSyncSet(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("SyncSet operations timed out (possible deadlock)")
	}
}

func runSyncSetWorkers(t *testing.T, workers ...func()) {
	t.Helper()
	var wg sync.WaitGroup
	start, done := make(chan struct{}), make(chan struct{})
	for _, work := range workers {
		wg.Add(1)
		go func() { defer wg.Done(); <-start; work() }()
	}
	close(start)
	go func() { wg.Wait(); close(done) }()
	waitSyncSet(t, done)
}

func TestSyncSetReciprocalMerge(t *testing.T) {
	a, b := newSyncSet(1), newSyncSet(2)
	runSyncSetWorkers(t, func() {
		for range 100 {
			a.Merge(b)
		}
	}, func() {
		for range 100 {
			b.Merge(a)
		}
	})
	checkSyncValues(t, a.Values(), 1, 2)
	checkSyncValues(t, b.Values(), 1, 2)
}

// Both address orders must exclude readers of the destination, not just
// readers of the lower-address set. Run with -race as well as without it.
func TestSyncSetAtomicDestination(t *testing.T) {
	for _, tc := range []struct {
		name  string
		op    func(*intSyncSet, *intSyncSet)
		merge bool
	}{
		{"Merge", (*intSyncSet).Merge, true}, {"Subtract", (*intSyncSet).Subtract, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := newSyncSet(), newSyncSet()
			for _, reverse := range []bool{false, true} {
				dst, src := a, b
				if reverse {
					dst, src = b, a
				}
				dst.Clear()
				src.Clear()
				batch := make([]int, 64)
				for i := range batch {
					batch[i] = i
				}
				src.Add(batch...)
				var partial int
				runSyncSetWorkers(t, func() {
					for range 100 {
						if tc.merge {
							dst.Clear()
						} else {
							dst.Add(batch...)
						}
						tc.op(dst, src)
					}
				}, func() {
					for range 1000 {
						if n := dst.Count(); n != 0 && n != len(batch) {
							partial = n
							return
						}
					}
				})
				if partial != 0 {
					t.Fatalf("reader saw partial update: %d of %d", partial, len(batch))
				}
			}
		})
	}
}
