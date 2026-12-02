package consul

import (
	"context"

	consulapi "github.com/hashicorp/consul/api"
)

// WatchHandler 同步处理一次监听通知，T 已包含指针，不额外添加 *T。
// change 始终非 nil，由同查询的订阅者共享，只读；KV 快照直接引用 SDK 查询结果，不提供缓存隔离。
// 返回列表保持 SDK 顺序但不保证跨查询稳定，空切片可以为 nil，KV 列表不主动过滤 nil 元素。
// 调用方可以保留快照引用，不得修改字段及任何嵌套的切片、map、字节数据或指针对象。
// 组件发布后也不再修改快照；后续状态创建新对象，不覆盖旧对象。
// 需要修改时，调用方自行复制所需数据。
// ctx 从调用方派生，保留值、截止时间和首次生效的取消原因。
// 同一 Client 内相同查询共享 Plan，每个订阅者独立串行执行回调。
// 慢回调期间只保留最新状态，不保证交付全部中间版本；新订阅可先收到缓存快照。
// 不同订阅可以并发调用同一个 handler，可能读取同一份只读快照。
// WatchHandle.Wait 只等待本订阅及其回调退出，不等待共享 Plan。
// 新订阅不等待已移除的旧 Plan 退出；同查询仅保留一个有效 Plan，旧 Plan 可异步结束。
// 返回错误或 panic 只结束当前订阅，handler 应自行响应取消。
// 禁止在 handler 中等待本订阅的 Done 或调用本订阅的 Wait。
type WatchHandler[T Change] func(ctx context.Context, change T) error

// Handler 保留旧的 Handler[KeyChange] 写法，与对应 WatchHandler[*KeyChange] 可赋值兼容。
// Deprecated: 新代码使用 WatchHandler[*KeyChange]、WatchHandler[*PrefixChange] 或 WatchHandler[*ServiceChange]。
type Handler[T any] = func(ctx context.Context, change *T) error

// KV 提供原始键值读写和监听，不负责配置解析、合并或缓存。
// 方法并发安全，nil context 按 Background 处理。
// 普通请求受调用方 context、RequestTimeout 和 Client.Close 控制。
// 写操作不自动重试，超时或取消不保证 Consul 未执行写入。
// 调用期间不得并发修改传入的可变数据。
type KV interface {
	// Get 查询单项配置，缺失返回 ErrNotFound。
	Get(ctx context.Context, key string) (*consulapi.KVPair, error)
	// List 查询前缀，允许空前缀，保留 ACL 过滤标记。
	List(ctx context.Context, prefix string) (*KVList, error)
	// Put 无条件创建或覆盖单项配置。
	Put(ctx context.Context, key string, value []byte) error
	// CAS 条件写入，ModifyIndex=0 仅创建缺失项，冲突返回 false,nil。
	CAS(ctx context.Context, pair consulapi.KVPair) (bool, error)
	// Delete 删除单个 Key，不递归，不存在视为成功。
	Delete(ctx context.Context, key string) error
	// WatchKey 异步创建独立订阅，成功不代表首次查询成功。
	WatchKey(ctx context.Context, key string, handler WatchHandler[*KeyChange]) (*WatchHandle, error)
	// WatchPrefix 异步监听非空前缀，成功不代表首次查询成功。
	WatchPrefix(ctx context.Context, prefix string, handler WatchHandler[*PrefixChange]) (*WatchHandle, error)
}

// Registrar 提供一次性注册和注销，方法并发安全，nil context 按 Background 处理。
// 不启动 TTL 心跳、注册恢复或自动注销任务。
// 写操作不自动重试，调用期间不得并发修改注册结构引用的数据。
type Registrar interface {
	// Register 注册到当前 Agent，完整替换已有健康检查。
	// Namespace 和 Partition 使用 Client 配置，不修改调用方结构。
	Register(ctx context.Context, registration *consulapi.AgentServiceRegistration) error
	// Deregister 从当前 Agent 注销服务。
	Deregister(ctx context.Context, serviceID string) error
}

// Discovery 提供服务查询和监听，不负责选服或负载均衡。
// 方法并发安全，nil context 按 Background 处理。
type Discovery interface {
	// GetService 查询可见匹配实例，保留 ACL 过滤标记。
	GetService(ctx context.Context, query *ServiceQuery) (*ServiceList, error)
	// WatchService 按服务名异步订阅，固定无标签过滤、只返回 passing 实例。
	// 同一 Client 同服务共享 Plan；成功只表示创建完成，不代表首次查询成功。
	WatchService(ctx context.Context, serviceName string, handler WatchHandler[*ServiceChange]) (*WatchHandle, error)
}
