package xpool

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
