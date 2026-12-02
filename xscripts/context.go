package xscripts

import (
	"github.com/peng-qing/go_tools/xtime"
)

// ScriptContext 脚本执行上下文
type ScriptContext struct {
	// ActorID 唯一
	ActorID uint64
	// ActorType Actor 类型
	ActorType uint32
	// MsgID 消息ID
	MsgID uint32
	// 链路追踪 ID
	TraceID uint64
	// 认证ID
	AuthID uint64
	// MsgData 消息数据
	// 约定:
	// 	- 框架从网络消息构造 CallParams 时，MsgData 一律传入底层的 []byte（只读视图）
	//  - 业务/测试自行构造 CallParams 时，可以传入其他类型（map/struct 等），由各引擎自行解释
	//  - 引擎实现不得在原位修改来自框架的 []byte，避免与对象池/零拷贝语义冲突
	MsgData any
	// Owner Actor实例引用
	Owner any
	// NowMills 当前时间戳-毫秒
	NowMills int64
	// Metadata 自定义扩展元数据
	Metadata map[string]any
	// 归属对象池
	pool *ContextPool
}

// init 初始化脚本上下文
func (ctx *ScriptContext) init(actorId uint64, actorType uint32) {
	ctx.ActorID = actorId
	ctx.ActorType = actorType
	ctx.NowMills = xtime.XNowMillisecond()
}

// WithOwner 设置 Owner
func (ctx *ScriptContext) WithOwner(owner any) *ScriptContext {
	ctx.Owner = owner
	return ctx
}

// WithMessage 设置消息信息
func (ctx *ScriptContext) WithMessage(msgId uint32, authId uint64, msgData any) *ScriptContext {
	ctx.AuthID = authId
	ctx.MsgID = msgId
	ctx.MsgData = msgData
	return ctx
}

// WithTraceID 设置 TraceID
func (ctx *ScriptContext) WithTraceID(traceId uint64) *ScriptContext {
	ctx.TraceID = traceId
	return ctx
}

// WithMetadata 设置元数据
func (ctx *ScriptContext) WithMetadata(key string, val any) *ScriptContext {
	if ctx.Metadata == nil {
		ctx.Metadata = make(map[string]interface{})
	}
	ctx.Metadata[key] = val
	return ctx
}

// reset 重置 便于池化
func (ctx *ScriptContext) reset() {
	ctx.ActorID = 0
	ctx.ActorType = 0
	ctx.MsgID = 0
	ctx.AuthID = 0
	ctx.TraceID = 0
	ctx.NowMills = 0

	ctx.Owner = nil
	ctx.MsgData = nil
	ctx.Metadata = nil

	// 取消关联
	ctx.pool = nil
}

// Free 将对象放回对象池 池化对象请务必调用
func (ctx *ScriptContext) Free() {
	pool := ctx.pool
	ctx.reset()
	if pool != nil {
		pool.put(ctx)
	}
}
