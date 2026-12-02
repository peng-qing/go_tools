package xpool

import (
	"reflect"
	"sync"
)

// 基于 sync.Pool 的泛型对象池
type Pool[T any] struct {
	name             string       // 标识
	pool             sync.Pool    // 底层 sync.Pool
	discardTypedZero bool         // T 为指针类型时,typed nil 不入池,避免污染 sync.Pool
	observer         PoolObserver // 注册观察者
}

// NewPool 创建一个对象池
func NewPool[T any](fn func() T, opts ...Option[T]) *Pool[T] {
	if fn == nil {
		panic("[xpool] NewPool fn is nil")
	}
	instance := &Pool[T]{
		// 指针类型
		discardTypedZero: reflect.TypeFor[T]().Kind() == reflect.Ptr,
	}
	instance.pool = sync.Pool{
		New: func() any {
			if obs := instance.observer; obs != nil {
				obs.OnNew(instance.name)
			}
			return fn()
		},
	}

	for _, optFunc := range opts {
		if optFunc != nil {
			optFunc(instance)
		}
	}

	if instance.observer != nil {
		instance.observer.OnPoolCreate(instance.name)
	}

	return instance
}

// Get 对象池获取一个对象
func (p *Pool[T]) Get() T {
	if p.observer != nil {
		p.observer.OnGet(p.name)
	}

	return p.pool.Get().(T)
}

// Put 返回对象池
func (p *Pool[T]) Put(element T) {
	v := any(element)
	if v == nil || (p.discardTypedZero && isTypedNil(v)) {
		if p.observer != nil {
			p.observer.OnPutNil(p.name)
		}
		return
	}
	if p.observer != nil {
		p.observer.OnPut(p.name)
	}

	p.pool.Put(element)
}

// isTypedNil 判断接口中是否装着 nil 指针、切片等带类型的 nil 值
func isTypedNil(v any) bool {
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Chan, reflect.Func, reflect.Map, reflect.Pointer, reflect.Slice:
		return rv.IsNil()
	case reflect.UnsafePointer:
		return rv.IsZero()
	default:
		return false
	}
}
