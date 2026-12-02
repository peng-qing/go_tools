package xpool_test

import (
	"testing"

	"github.com/peng-qing/go_tools/xpool"
)

// Only used by the single-goroutine observer tests.
type observer struct{ events map[string][]string }

func newObserver() *observer                  { return &observer{events: make(map[string][]string)} }
func (o *observer) record(event, name string) { o.events[event] = append(o.events[event], name) }
func (o *observer) OnPoolCreate(name string)  { o.record("create", name) }
func (o *observer) OnNew(name string)         { o.record("new", name) }
func (o *observer) OnGet(name string)         { o.record("get", name) }
func (o *observer) OnPut(name string)         { o.record("put", name) }
func (o *observer) OnPutNil(name string)      { o.record("nil", name) }
func (o *observer) check(t *testing.T, event, name string, count int) {
	t.Helper()
	got := o.events[event]
	if len(got) != count {
		t.Errorf("%s callbacks = %d, want %d", event, len(got), count)
	}
	for _, n := range got {
		if n != name {
			t.Errorf("%s name = %q, want %q", event, n, name)
		}
	}
}

func TestNewPoolNilFactory(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("NewPool accepted a nil factory")
		}
	}()
	xpool.NewPool[int](nil)
}

func TestPoolObserverLifecycle(t *testing.T) {
	obs := newObserver()
	allocations := 0
	p := xpool.NewPool(func() *int { allocations++; return new(int) }, nil, xpool.WithObserver[*int](obs), xpool.WithName[*int]("ints"))
	obs.check(t, "create", "ints", 1)
	if allocations != 0 {
		t.Fatalf("constructor called factory %d times", allocations)
	}
	// Both objects are checked out: neither Get can be a cache hit.
	a, b := p.Get(), p.Get()
	if a == nil || b == nil || a == b {
		t.Fatal("expected independent objects from factory")
	}
	p.Put(a)
	p.Put(b)
	p.Put(nil)
	c := p.Get()
	if c == nil {
		t.Fatal("Get returned nil")
	}
	p.Put(c)
	// sync.Pool can discard an entry. Compare OnNew against actual factory calls.
	obs.check(t, "new", "ints", allocations)
	obs.check(t, "get", "ints", 3)
	obs.check(t, "put", "ints", 3)
	obs.check(t, "nil", "ints", 1)
}

func TestPoolPutNilAndZero(t *testing.T) {
	t.Run("pointer", func(t *testing.T) {
		o := newObserver()
		p := xpool.NewPool(func() *int { return new(int) }, xpool.WithObserver[*int](o))
		p.Put(nil)
		p.Put(new(int))
		o.check(t, "nil", "", 1)
		o.check(t, "put", "", 1)
	})
	t.Run("nil interface", func(t *testing.T) {
		o := newObserver()
		p := xpool.NewPool(func() any { return 0 }, xpool.WithObserver[any](o))
		p.Put(nil)
		p.Put(0)
		p.Put([]byte{})
		o.check(t, "nil", "", 1)
		o.check(t, "put", "", 2)
	})
	t.Run("reusable slice", func(t *testing.T) {
		o := newObserver()
		p := xpool.NewPool(func() []byte { return make([]byte, 0, 16) }, xpool.WithObserver[[]byte](o))
		b := p.Get()
		if len(b) != 0 || cap(b) != 16 {
			t.Fatal("unexpected factory result")
		}
		p.Put(b)
		o.check(t, "put", "", 1)
		o.check(t, "nil", "", 0)
	})
}
