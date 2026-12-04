package xpool

import "sync/atomic"

// PoolObserver 池化对象对上层预留的观察接口(可选)
//   - 不依赖业务侧指标
//   - 仅旁路观测
type PoolObserver interface {
	// OnPoolCreate 创建池时调用
	OnPoolCreate(name string)
	// OnNew 池为空分配新对象时调用
	OnNew(name string)
	// OnGet 在Get被调用时触发
	OnGet(name string)
	// OnPut 在Put被调用时触发
	OnPut(name string)
	// OnPutNil 在 Put 遇到nil引用时触发(nil对象不会写入底层池, 和OnPut互斥)
	OnPutNil(name string)
}

// poolObserverRelay 是 PoolObserver 的转发中继
type poolObserverRelay struct{}

// OnPoolCreate 转发OnPoolCreate
func (poolObserverRelay) OnPoolCreate(name string) {
	if obs := GetPoolObserver(); obs != nil {
		obs.OnPoolCreate(name)
	}
}

// OnNew 转发OnNew
func (poolObserverRelay) OnNew(name string) {
	if obs := GetPoolObserver(); obs != nil {
		obs.OnNew(name)
	}
}

// OnGet 转发OnGet
func (poolObserverRelay) OnGet(name string) {
	if obs := GetPoolObserver(); obs != nil {
		obs.OnGet(name)
	}
}

// OnPut 转发OnPut
func (poolObserverRelay) OnPut(name string) {
	if obs := GetPoolObserver(); obs != nil {
		obs.OnPut(name)
	}
}

// OnPutNil 转发OnPutNil
func (poolObserverRelay) OnPutNil(name string) {
	if obs := GetPoolObserver(); obs != nil {
		obs.OnPutNil(name)
	}
}

var (
	// gProxy 全局Observer的转发层对象
	gProxy atomic.Pointer[observerProxy]
)

// observerProxy 全局观察者转发代理
type observerProxy struct {
	observer PoolObserver
}

// GetPoolObserver 获取当前实际的Observer
func GetPoolObserver() PoolObserver {
	proxy := gProxy.Load()
	if proxy != nil {
		return proxy.observer
	}
	return nil
}

// SetPoolObserver 设置当前实际Observer nil标识关闭
func SetPoolObserver(obs PoolObserver) {
	gProxy.Store(&observerProxy{observer: obs})
}

// NewObservedPool 创建一个使用默认观察者对象的对象池
func NewObservedPool[T any](fn func() T, opts ...Option[T]) *Pool[T] {
	opts = append(opts, WithObserver[T](&poolObserverRelay{}))
	return NewPool(fn, opts...)
}
