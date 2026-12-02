package consul

import (
	"context"
	"errors"
	"sync"
)

// WatchHandle 管理一个订阅者而不是共享 Plan，只能使用 Watch 返回的句柄，不可复制。
// ID、Stop、Done、Wait 可以并发调用。
type WatchHandle struct {
	id   uint64        // 当前 Client 内唯一的订阅 ID，创建后不可变
	done chan struct{} // 本订阅者及同步 handler 全部退出后关闭
	err  error         // 仅在 done 关闭后读取
	mu   sync.Mutex    // 保护停止回调，移除时解除对 manager 的引用
	stop func()        // 直接同步移除订阅；移除完成后清空
}

// ID 返回当前 Client 内唯一的非零订阅 ID，三类订阅共用、不复用。
// 不代表 Plan、Consul Index 或通知版本，不保证跨 Client 唯一。
func (h *WatchHandle) ID() uint64 { return h.id }

// Stop 幂等同步注销当前订阅者并请求取消，不影响其他订阅者，不等待回调。
// handler 可能在 Watch 返回之前开始，不要无同步读取尚未赋值的句柄。
func (h *WatchHandle) Stop() {
	h.mu.Lock()
	stop := h.stop
	h.mu.Unlock()
	if stop != nil {
		stop()
	}
}

// Done 返回当前订阅者的完成通知，不表示共享 Plan 已退出。
func (h *WatchHandle) Done() <-chan struct{} { return h.done }

// Wait 等待当前订阅者及同步 handler 退出，不等待共享 Plan。
// 禁止在本订阅自己的 handler 中调用。
func (h *WatchHandle) Wait() error { <-h.done; return h.err }

// WatchKey 异步订阅非空 Key，同 Client 同查询共享 Plan。
func (c *Client) WatchKey(ctx context.Context, key string, handler WatchHandler[*KeyChange]) (*WatchHandle, error) {
	if err := validateKey(key, false); err != nil {
		return nil, err
	}
	if handler == nil {
		return nil, errors.New("consul: watch handler is nil")
	}
	m := c.watchManager
	return m.subscribe(ctx, "key", key, adaptWatchSnapshotHandler(handler))
}

// WatchPrefix 异步订阅非空前缀，慢订阅者只消费尚未处理的最新状态。
func (c *Client) WatchPrefix(ctx context.Context, prefix string, handler WatchHandler[*PrefixChange]) (*WatchHandle, error) {
	if err := validateKey(prefix, false); err != nil {
		return nil, err
	}
	if handler == nil {
		return nil, errors.New("consul: watch handler is nil")
	}
	m := c.watchManager
	return m.subscribe(ctx, "keyprefix", prefix, adaptWatchSnapshotHandler(handler))
}

// WatchService 异步订阅服务，固定无标签过滤、只返回 passing 实例。
// 同一 Client 内相同服务名共享一个 Plan；过滤由 Consul 服务端执行。
func (c *Client) WatchService(ctx context.Context, serviceName string, handler WatchHandler[*ServiceChange]) (*WatchHandle, error) {
	if serviceName == "" {
		return nil, errors.New("consul: service name is empty")
	}
	if handler == nil {
		return nil, errors.New("consul: watch handler is nil")
	}
	m := c.watchManager
	return m.subscribe(ctx, "service", serviceName, adaptWatchSnapshotHandler(handler))
}
