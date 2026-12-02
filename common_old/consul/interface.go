package consul

import (
	"context"

	consulapi "github.com/hashicorp/consul/api"
	"github.com/peng-qing/go_tools/common_old/container"
)

type Change interface {
	*KeyChange | *PrefixChange | *ServiceChange
}

// 监听回调
type WatchHandler[T Change] func(context.Context, T) error

// WatchHandle 监听回调句柄 规范接口
type WatchHandle interface {
	// ID 唯一标识
	ID() uint64
	// Stop 幂等请求停止当前订阅
	Stop()
	// Done 完成通知
	Done() <-chan container.None
	// Wait 等待异步订阅完全退出 返回最终原因
	Wait() error
}

// KVProvider 提供原始键值读写和监听
type KVProvider interface {
	// Get 查询单项配置
	Get(ctx context.Context, key string) (*consulapi.KVPair, error)
	// List 查询前缀
	List(ctx context.Context, prefix string) (*KVList, error)
	// Put 创建或覆盖单项配置
	Put(ctx context.Context, key string, value []byte) error
	// CAS 条件写入，ModifyIndex=0 仅创建缺失项，冲突返回 false
	CAS(ctx context.Context, pair *consulapi.KVPair) (bool, error)
	// Delete 删除单个 Key
	Delete(ctx context.Context, key string) error
	// WatchKey 异步创建独立订阅
	WatchKey(ctx context.Context, key string, handler WatchHandler[*KeyChange]) (WatchHandle, error)
	// WatchPrefix 异步监听非空前缀
	WatchPrefix(ctx context.Context, prefix string, handler WatchHandler[*PrefixChange]) (WatchHandle, error)
}

// Registrar 提供一次性注册和注销
type Registar interface {
	// Register 注册到当前 Agent
	Register(ctx context.Context, registration *consulapi.AgentServiceRegistration) error
	// Deregister 从当前 Agent 注销服务
	Deregister(ctx context.Context, serviceID string) error
}

// Discovery 提供服务查询和监听
type Discovery interface {
	//  GetService 查询可见匹配实例
	GetService(ctx context.Context, query *ServiceQuery) (*ServiceList, error)
	// WatchService 异步创建独立订阅
	WatchService(ctx context.Context, query *ServiceQuery, handler WatchHandler[*ServiceChange]) (WatchHandle, error)
}
