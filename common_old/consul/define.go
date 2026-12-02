package consul

import (
	"context"
	"errors"
	"fmt"

	consulapi "github.com/hashicorp/consul/api"
)

// QueryMeta 一次普通查询的元信息
type QueryMeta struct {
	Index       uint64 // 查询索引 不等同 KVPair.ModifyIndex
	FilterByACL bool   // 是否经过ACL 过滤
}

// KVList 一次前缀查询结果
type KVList struct {
	Pairs consulapi.KVPairs // 全部可见匹配项
	Meta  QueryMeta         // 查询元信息
}

// KeyChange 单个Key当前完整状态
type KeyChange struct {
	Index  uint64            // 查询索引
	Exists bool              // 配置项是否存在
	Pair   *consulapi.KVPair // 匹配项
}

// PrefixChange 前缀下全部可见配置的当前状态
type PrefixChange struct {
	Index uint64              // 查询索引
	Pairs []*consulapi.KVPair // 全部可见匹配项
}

// HealthCheck 服务实例关联的健康检查结果
type HealthCheck struct {
	ID        string // 检查 ID
	Name      string // 检查名称
	ServiceID string // 关联服务 ID
	Status    string // 当前健康状态
	Output    string // 诊断输出
}

// ServiceInstance 发现的实例
type ServiceInstance struct {
	ID         string            // 实例 ID
	Name       string            // 服务名称
	Node       string            // 所属节点
	Datacenter string            // 所属数据中心
	Endpoint   string            // host:port，支持 IPv6
	Tags       []string          // 服务标签
	Metadata   map[string]string // 业务元数据
	Checks     []*HealthCheck    // 健康检查结果
}

// ServiceQuery 服务发现条件。
type ServiceQuery struct {
	Name        string   // 服务名称
	Tags        []string // 同时匹配的标签，空切片表示不限制
	PassingOnly bool     // 只返回健康检查通过的实例
}

// ServiceList 服务查询结果。
type ServiceList struct {
	Instances []*ServiceInstance // 全部可见匹配实例
	Meta      QueryMeta          // 查询元信息
}

// ServiceChange 全部可见匹配实例的当前状态
type ServiceChange struct {
	Index     uint64             // 查询索引
	Instances []*ServiceInstance // 实例列表
}

// decodeWatchSnapshot 统一回调边界断言
func decodeWatchSnapshot(index uint64, data any) (any, error) {
	switch v := data.(type) {
	case *consulapi.KVPair:
		return &KeyChange{
			Index:  index,
			Exists: v != nil,
			Pair:   v,
		}, nil
	case consulapi.KVPairs:
		return &PrefixChange{
			Index: index,
			Pairs: v,
		}, nil
	case []*consulapi.ServiceEntry:
		return &ServiceChange{
			Index:     index,
			Instances: nil,
		}, nil
	default:
		return nil, fmt.Errorf("consul: unexpected watch data %T", data)
	}
}

// watchSnapshotHandler 订阅处理回调
type watchSnapshotHandler func(context.Context, any) error

// adaptWatchSnapshotHandler 适配订阅处理回调
func adaptWatchSnapshotHandler[T Change](handler WatchHandler[T]) watchSnapshotHandler {
	return func(ctx context.Context, snapshot any) error {
		if snapshot == nil {
			return errors.New("consul: unexpected nil watch snapshot")
		}
		v, ok := snapshot.(T)
		if !ok {
			return fmt.Errorf("consul: unexpected watch snapshot %T", snapshot)
		}
		return handler(ctx, v)
	}
}
