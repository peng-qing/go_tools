package xscripts

import (
	"sync"
	"sync/atomic"

	"github.com/peng-qing/go_tools/xpool"
)

var (
	gInitOnce sync.Once                   // 初始化
	gCtxPool  atomic.Pointer[ContextPool] // 默认全局对象池
)

func init() {
	gInitOnce.Do(func() {
		ctxPool := NewContextPool()
		gCtxPool.Store(ctxPool)
	})
}

// ContextPool 脚本引擎上下文对象池
type ContextPool struct {
	p *xpool.Pool[*ScriptContext]
}

// NewContextPool 脚本引擎上下文对象池构造函数
func NewContextPool(opts ...xpool.Option[*ScriptContext]) *ContextPool {
	return &ContextPool{
		p: xpool.NewPool(func() *ScriptContext {
			return &ScriptContext{}
		}, opts...),
	}
}

// Get 从对象池获取上下文对象
func (p *ContextPool) Get(actorID uint64, actorType uint32) *ScriptContext {
	ctx := p.p.Get()
	ctx.pool = p
	ctx.init(actorID, actorType)
	return ctx
}

// put 私有化放回
func (p *ContextPool) put(ctx *ScriptContext) {
	p.p.Put(ctx)
}

// InitContextPoolWithOptions 使用可选项初始化全局对象池-进程初始化调用一次
func InitContextPoolWithOptions(opts ...xpool.Option[*ScriptContext]) {
	pool := &ContextPool{
		p: xpool.NewPool(func() *ScriptContext {
			return &ScriptContext{}
		}, opts...),
	}

	gCtxPool.Store(pool)
}

// GetContext 从全局对象池获取上下文对象
func GetContext(actorID uint64, actorType uint32) *ScriptContext {
	return gCtxPool.Load().Get(actorID, actorType)
}
