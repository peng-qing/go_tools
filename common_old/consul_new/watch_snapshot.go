package consul

import (
	"context"
	"fmt"

	consulapi "github.com/hashicorp/consul/api"
)

// watchSnapshotHandler 是管理层统一的回调形式，any 中只能存放非 nil 的 Change 指针。
// 管理层不识别业务类型，由泛型适配器检查后直接交付共享只读快照。
type watchSnapshotHandler func(context.Context, any) error

// decodeWatchSnapshot 按目标 T 而非原始 data 决定快照种类。
// 原始 nil 也能正确表示缺失 Key、空 Prefix 或空 Service；返回快照始终非 nil。
// KV 直接引用 SDK 结果，服务转换为 ServiceInstance，不排序或逐订阅复制。
func decodeWatchSnapshot[T Change](index uint64, data any) (any, error) {
	var target T
	switch any(target).(type) {
	case *KeyChange:
		pair, ok := data.(*consulapi.KVPair)
		if data != nil && !ok {
			return nil, fmt.Errorf("consul: key watch expected *api.KVPair, got %T", data)
		}
		return &KeyChange{Index: index, Exists: pair != nil, Pair: pair}, nil
	case *PrefixChange:
		pairs, ok := data.(consulapi.KVPairs)
		if data != nil && !ok {
			return nil, fmt.Errorf("consul: prefix watch expected api.KVPairs, got %T", data)
		}
		return &PrefixChange{Index: index, Pairs: pairs}, nil
	case *ServiceChange:
		entries, ok := data.([]*consulapi.ServiceEntry)
		if data != nil && !ok {
			return nil, fmt.Errorf("consul: service watch expected []*api.ServiceEntry, got %T", data)
		}
		return &ServiceChange{Index: index, Instances: serviceInstances(entries)}, nil
	default:
		return nil, fmt.Errorf("consul: unsupported watch snapshot target %T", target)
	}
}

// adaptWatchSnapshotHandler 检查目标快照及 typed nil，不允许以空指针调用业务回调。
func adaptWatchSnapshotHandler[T Change](handler WatchHandler[T]) watchSnapshotHandler {
	return func(ctx context.Context, snapshot any) error {
		next, ok := snapshot.(T)
		if !ok || next == nil {
			var expected T
			return fmt.Errorf("consul: expected non-nil watch snapshot %T, got %T", expected, snapshot)
		}
		if handler == nil {
			return fmt.Errorf("consul: watch handler is nil")
		}
		return handler(ctx, next)
	}
}

// validWatchSnapshot 保护 manager 的 nil 哨兵，只允许三种非 nil 快照指针进入缓存。
func validWatchSnapshot(snapshot any) bool {
	switch value := snapshot.(type) {
	case *KeyChange:
		return value != nil
	case *PrefixChange:
		return value != nil
	case *ServiceChange:
		return value != nil
	default:
		return false
	}
}
