package consul

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"runtime/debug"
	"sync"

	consulapi "github.com/hashicorp/consul/api"
	"github.com/hashicorp/consul/api/watch"
	"github.com/hashicorp/go-hclog"
)

// watchManager 只维护有效查询；每个查询拥有自己的订阅者。
// mu 保护查询、订阅关系和 pending，锁内不调用业务回调或日志。
type watchManager struct {
	api     *consulapi.Client
	logger  *slog.Logger
	ctx     context.Context // Client 的关闭信号，不创建额外管理 context
	mu      sync.Mutex
	closed  bool
	nextID  uint64
	queries map[string]*sharedQuery
}

func newWatchManager(parent context.Context, api *consulapi.Client, logger *slog.Logger) *watchManager {
	return &watchManager{api: api, logger: logger, ctx: parent, queries: make(map[string]*sharedQuery)}
}

// close 标记关闭并同步摘除全部订阅、请求停止 Plan，不等待业务回调。
func (m *watchManager) close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return
	}
	m.closed = true
	for _, query := range m.queries {
		for _, sub := range query.subscribers {
			m.removeSubscriptionLocked(sub, ErrClosed)
		}
	}
}

func (m *watchManager) allocateIDLocked() (uint64, error) {
	if m.nextID == ^uint64(0) {
		return 0, errors.New("consul: subscription ID exhausted")
	}
	m.nextID++
	return m.nextID, nil
}

// sharedQuery 的 latest 是发布后不再修改的快照，不持有额外 context。
type sharedQuery struct {
	key         string
	plan        *watch.Plan
	stopping    bool
	latest      any
	subscribers map[uint64]*subscription
}

type subscription struct {
	id         uint64
	query      *sharedQuery // query/pending/stopParent 由 manager.mu 保护
	pending    any
	ctx        context.Context
	cancel     context.CancelCauseFunc
	notify     chan struct{}
	stopParent func() bool // 仅撤销 parent 取消桥接，不负责显式 Stop
	handle     *WatchHandle
	handler    watchSnapshotHandler
}

// subscribe 的直线流程：查找/首次创建查询、登记订阅、解锁后启动任务。
func (m *watchManager) subscribe(parent context.Context, kind, target string, handler watchSnapshotHandler) (*WatchHandle, error) {
	if parent == nil {
		parent = context.Background()
	}
	m.mu.Lock()
	if m.closed || m.ctx.Err() != nil {
		m.mu.Unlock()
		return nil, ErrClosed
	}
	if cause := context.Cause(parent); cause != nil {
		m.mu.Unlock()
		return nil, cause
	}
	id, err := m.allocateIDLocked()
	if err != nil {
		m.mu.Unlock()
		return nil, err
	}
	key := kind + ":" + target
	query := m.queries[key]
	created := query == nil
	if created {
		query, err = m.newQueryLocked(kind, target)
		if err != nil {
			m.mu.Unlock()
			return nil, err
		}
		m.queries[key] = query
	}
	ctx, cancel := context.WithCancelCause(parent)
	handle := &WatchHandle{id: id, done: make(chan struct{})}
	sub := &subscription{id: id, query: query, ctx: ctx, cancel: cancel,
		notify: make(chan struct{}, 1), handle: handle, handler: handler}
	handle.stop = func() { m.removeSubscription(sub, ErrWatchStopped) }
	query.subscribers[id] = sub
	// 注册与赋值在锁内完成，已取消 parent 的回调也必须等锁后才能移除。
	sub.stopParent = context.AfterFunc(parent, func() { m.removeSubscription(sub, context.Cause(parent)) })
	if query.latest != nil {
		sub.pending = query.latest
		sub.notify <- struct{}{}
	}
	m.mu.Unlock()
	if created {
		go m.runQuery(query)
	}
	go m.runSubscriber(sub)
	return handle, nil
}

// newQueryLocked 集中维护三种监听的 SDK 参数和解码器，不接受任意参数组合。
func (m *watchManager) newQueryLocked(kind, target string) (*sharedQuery, error) {
	var params map[string]any
	var decode func(uint64, any) (any, error)
	switch kind {
	case "key":
		params = map[string]any{"type": "key", "key": target}
		decode = decodeWatchSnapshot[*KeyChange]
	case "keyprefix":
		params = map[string]any{"type": "keyprefix", "prefix": target}
		decode = decodeWatchSnapshot[*PrefixChange]
	case "service":
		params = map[string]any{"type": "service", "service": target, "passingonly": true}
		decode = decodeWatchSnapshot[*ServiceChange]
	default:
		return nil, fmt.Errorf("consul: unsupported watch kind %q", kind)
	}
	plan, err := watch.Parse(params)
	if err != nil {
		return nil, err
	}
	query := &sharedQuery{key: kind + ":" + target, plan: plan, subscribers: make(map[uint64]*subscription)}
	plan.Handler = func(index uint64, data any) {
		next, err := decode(index, data)
		if err == nil && !validWatchSnapshot(next) {
			err = fmt.Errorf("consul: decoder returned invalid watch snapshot %T", next)
		}
		if err != nil {
			m.endQuery(query, err)
			return
		}
		m.publish(query, next)
	}
	m.observeWatchQueries(plan)
	return query, nil
}

// removeSubscription 是 Stop、parent 取消、handler 结束的统一入口。
func (m *watchManager) removeSubscription(sub *subscription, cause error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.removeSubscriptionLocked(sub, cause)
}

// removeSubscriptionLocked 同步摘除并取消；即使业务回调阻塞，移除也能完成。
func (m *watchManager) removeSubscriptionLocked(sub *subscription, cause error) {
	if sub.query == nil {
		return
	}
	query := sub.query
	sub.query = nil
	sub.pending = nil
	sub.cancel(cause) // parent 已取消时，保留派生 context 的首个原因
	if sub.stopParent != nil {
		sub.stopParent()
		sub.stopParent = nil
	}
	delete(query.subscribers, sub.id)
	if len(query.subscribers) == 0 {
		query.stopping = true
		query.latest = nil
		if m.queries[query.key] == query {
			delete(m.queries, query.key)
		}
		query.plan.Stop()
	}
	// 最后清空控制回调：看到 nil 的并发 Stop 可确认移除已完成。
	// Stop 调用回调前释放 handle 锁，不与 manager 锁构成反向依赖。
	sub.handle.mu.Lock()
	sub.handle.stop = nil
	sub.handle.mu.Unlock()
}

// endQuery 结束某一代查询的全部订阅；旧查询不能移除同名的新查询。
func (m *watchManager) endQuery(query *sharedQuery, cause error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	// Client 先发布关闭再取消 HTTP；Run 可能先返回，仍应传播关闭原因。
	if closedCause := context.Cause(m.ctx); closedCause != nil {
		cause = closedCause
	}
	query.stopping = true
	if m.queries[query.key] == query {
		delete(m.queries, query.key)
	}
	for _, sub := range query.subscribers {
		m.removeSubscriptionLocked(sub, cause)
	}
	query.latest = nil
	query.plan.Stop()
}

// publish 只覆盖最新状态并唤醒，不调用业务代码。
func (m *watchManager) publish(query *sharedQuery, next any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if query.stopping || m.closed {
		return
	}
	query.latest = next
	for _, sub := range query.subscribers {
		sub.pending = next
		select {
		case sub.notify <- struct{}{}:
		default:
		}
	}
}

// runSubscriber 每个订阅固定一个 worker；只有它能发布完成结果。
func (m *watchManager) runSubscriber(sub *subscription) {
	var result error
	defer func() {
		if value := recover(); value != nil {
			result = &WatchPanicError{Value: value, Stack: debug.Stack()}
		}
		if result == nil {
			result = context.Cause(sub.ctx)
		}
		if result == nil {
			result = ErrWatchExited
		}
		m.removeSubscription(sub, result)
		sub.handler = nil
		sub.handle.err = context.Cause(sub.ctx)
		close(sub.handle.done)
	}()
	for {
		select {
		case <-sub.ctx.Done():
			return
		case <-sub.notify:
		}
		if sub.ctx.Err() != nil {
			return
		}
		m.mu.Lock()
		next := sub.pending
		sub.pending = nil
		m.mu.Unlock()
		if next == nil {
			continue
		}
		if result = callHandler(sub.ctx, next, sub.handler); result != nil {
			return
		}
	}
}

// runQuery 不重跑已停止的 Plan；退出统一结束该查询的订阅。
func (m *watchManager) runQuery(query *sharedQuery) {
	var result error
	defer func() {
		if value := recover(); value != nil {
			result = fmt.Errorf("consul: watch plan panic: %v\n%s", value, debug.Stack())
		}
		if result == nil {
			result = ErrWatchExited
		}
		m.endQuery(query, result)
		m.mu.Lock()
		query.subscribers = nil
		query.plan.Handler = nil
		query.plan.Watcher = nil
		m.mu.Unlock()
	}()
	result = query.plan.RunWithClientAndHclog(m.api, hclog.NewNullLogger())
}

func callHandler(ctx context.Context, next any, handler watchSnapshotHandler) (err error) {
	defer func() {
		if value := recover(); value != nil {
			err = &WatchPanicError{Value: value, Stack: debug.Stack()}
		}
	}()
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	return handler(ctx, next)
}

// observeWatchQueries 不改变官方查询和重试策略，不在 manager 锁内写日志。
func (m *watchManager) observeWatchQueries(plan *watch.Plan) {
	logger := m.logger
	if logger == nil {
		return
	}
	query := plan.Watcher
	failed := false
	plan.Watcher = func(plan *watch.Plan) (watch.BlockingParamVal, any, error) {
		index, data, err := query(plan)
		if plan.IsStopped() || m.ctx.Err() != nil {
			return index, data, err
		}
		if err != nil {
			failed = true
			logWatchQueryError(logger, m.ctx, plan.Type, err)
		} else if failed {
			failed = false
			logger.InfoContext(m.ctx, "consul watch query recovered", "kind", plan.Type)
		}
		return index, data, err
	}
}

// logWatchQueryError 只记录类别和状态码，不输出 URL、响应体或原始错误文本。
func logWatchQueryError(logger *slog.Logger, ctx context.Context, kind string, err error) {
	category, statusCode := "query", 0
	var statusErr consulapi.StatusError
	var networkErr net.Error
	switch {
	case errors.As(err, &statusErr):
		category, statusCode = "http_status", statusErr.Code
	case errors.Is(err, context.DeadlineExceeded):
		category = "timeout"
	case errors.As(err, &networkErr):
		category = "network"
		if networkErr.Timeout() {
			category = "timeout"
		}
	case errors.Is(err, context.Canceled):
		category = "canceled"
	}
	logger.WarnContext(ctx, "consul watch query failed; official plan will retry", "kind", kind, "category", category, "status_code", statusCode)
}
