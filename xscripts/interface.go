package xscripts

import "context"

type EngineType string

const (
	EngineLua        EngineType = "lua"        // lua
	EngineJavascript EngineType = "javascript" // js
)

// ScriptEngine 脚本引擎统一接口
type ScriptEngine interface {
	// LoadScript 加载单个脚本
	LoadScript(path string) error
	// LoadScripts 批量加载脚本 保证原子
	LoadScripts(paths []string) error
	// ReloadScript 重新加载单个脚本(热更)
	ReloadScript(path string) error
	// ReloadAllScripts 重新加载所有脚本(热更)
	ReloadAllScripts() error
	// Call 执行脚本函数 支持超时中断
	Call(ctx context.Context, params *CallParams, funcName string, args ...any) (any, error)
	// GetStats 获取引擎统计信息
	GetStats() *EngineStats
	// GetType 获取引擎类型
	GetType() string
	// Close 关闭引擎并释放资源, 后续不可用
	Close() error
}

// CallParams Call 方法的参数
type CallParams struct {
	// ActorID Actor 唯一ID, 必填
	ActorID uint64
	// ActorType Actor 类型, 必填
	ActorType uint32
	// Owner Actor 实例引用, 可选
	Owner any
	// TraceID 链路追踪ID, 可选
	TraceID uint64
	// AuthID 认证ID, 可选
	AuthID uint64
	// MsgID 消息ID, 可选
	MsgID uint32
	// MsgData 消息数据, 可选
	// 约定:
	// 	- 框架从网络消息构造 CallParams 时，MsgData 一律传入底层的 []byte（只读视图）
	//  - 业务/测试自行构造 CallParams 时，可以传入其他类型（map/struct 等），由各引擎自行解释
	//  - 引擎实现不得在原位修改来自框架的 []byte，避免与对象池/零拷贝语义冲突
	MsgData any
	// Metadata 扩展元数据, 用于传递额外的业务数据, 可选
	Metadata map[string]any
}
