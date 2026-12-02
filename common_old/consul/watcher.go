package consul

// import (
// 	"context"
// 	"sync"
// 	"sync/atomic"

// 	consulapi "github.com/hashicorp/consul/api"
// 	"github.com/hashicorp/consul/api/watch"
// 	"github.com/peng-qing/go_tools/common_old/container"
// )

// // watchID 生成器 进程内唯一
// var watchIDGenerator uint64

// // handle 订阅句柄
// type watchHandle struct {
// 	id   uint64              // 进程内唯一
// 	done chan container.None // 订阅退出后关闭
// 	err  error               // 仅在 done 后可读取
// 	stop func()              // 取消函数捕获
// }

// // Stop 停止当前订阅
// func (h *watchHandle) Stop() {
// 	h.stop()
// }

// // Done 返回当前订阅的完成通知
// func (h *watchHandle) Done() <-chan container.None {
// 	return h.done
// }

// // Wait 等待当前订阅及回调退出
// func (h *watchHandle) Wait() error {
// 	<-h.done
// 	return h.err
// }

// // sharedQuery 共享定义
// type sharedQuery struct {
// 	key         string                   // key 相同可以共享plan
// 	plan        *watch.Plan              // sdk plan
// 	ctx         context.Context          // 订阅生命周期
// 	ctxCancel   context.CancelCauseFunc  // 取消原因
// 	stopping    atomic.Bool              // 停止标记
// 	subscribers map[uint64]*subscription // 当前key所有的订阅
// 	latest      any                      // 最新监听快照
// }

// // stop 关闭
// func (q *sharedQuery) stop(cause error) {
// 	if !q.stopping.CompareAndSwap(false, true) {
// 		return
// 	}
// 	if q.ctxCancel != nil {
// 		q.ctxCancel(cause)
// 	}
// 	q.plan.Stop()
// }

// // publish 发布最新快照
// func (q *sharedQuery) publish(data any) {
// 	if q.stopping.Load() {
// 		return
// 	}
// 	q.latest = data
// 	for _, subscribe := range q.subscribers {
// 		subscribe.pending = data

// 	}
// }

// // subscription 标识一个订阅
// type subscription struct {
// 	id         uint64                  // 订阅唯一id 进程内唯一
// 	query      *sharedQuery            // 归属 query
// 	pending    any                     // 最新待处理状态
// 	ctx        context.Context         // 声明周期
// 	ctxCancel  context.CancelCauseFunc // 取消原因
// 	stopCancel func() bool             // 停止取消回调
// 	notify     chan container.None     // 容量1 仅唤醒
// 	handle     *WatchHandle            // 句柄
// 	handler    watchSnapshotHandler    // 处理函数
// }

// // detach 取消订阅注册 需要外层流程加锁保证并发安全
// func (s *subscription) detach() {
// 	if s.ctxCancel != nil {
// 		s.ctxCancel(ErrClosed)
// 	}
// 	s.pending = nil
// 	query := s.query
// 	if query == nil {
// 		return
// 	}
// 	s.query = nil
// 	delete(query.subscribers, s.id)
// 	if len(query.subscribers) <= 0 && !query.stopping.Load() {
// 		query.stop(ErrClosed)
// 	}
// }

// // watchManager 订阅管理器
// type watchManager struct {
// 	api           *consulapi.Client // 共享SDK Client
// 	ctx           context.Context
// 	ctxCancel     context.CancelCauseFunc
// 	mutex         sync.Mutex
// 	queries       map[string]*sharedQuery
// 	subscriptions map[uint64]*subscription
// }

// // newWatchManager 构造函数
// func newWatchManager(parent context.Context, api *consulapi.Client) *watchManager {
// 	if parent == nil {
// 		parent = context.Background()
// 	}
// 	ctx, ctxCancel := context.WithCancelCause(parent)
// 	return &watchManager{
// 		api:           api,
// 		ctx:           ctx,
// 		ctxCancel:     ctxCancel,
// 		queries:       make(map[string]*sharedQuery),
// 		subscriptions: make(map[uint64]*subscription),
// 	}
// }

// // close 关闭查询请求和订阅
// func (m *watchManager) close() {
// 	if m.ctxCancel != nil {
// 		m.ctxCancel(ErrClosed)
// 	}
// 	m.mutex.Lock()
// 	defer m.mutex.Unlock()

// 	for _, subscribe := range m.subscriptions {
// 		subscribe.detach()
// 	}

// 	for _, query := range m.queries {
// 		if query.stopping {
// 			continue
// 		}
// 		query.stop(ErrClosed)
// 	}
// }

// // subscribe 订阅
// func (m *watchManager) subscribe(ctx context.Context, key string, params map[string]any, handler watchSnapshotHandler) (WatchHandle, error) {
// 	if ctx == nil {
// 		ctx = context.Background()
// 	}
// 	m.mutex.Lock()
// 	defer m.mutex.Unlock()

// 	if cause := context.Cause(ctx); cause != nil {
// 		return nil, cause
// 	}
// 	if cause := context.Cause(m.ctx); cause != nil {
// 		return nil, cause
// 	}

// 	query, ok := m.queries[key]
// 	if !ok {
// 		plan, err := watch.Parse(params)
// 		if err != nil {
// 			return nil, err
// 		}
// 		ctx, ctxCancel := context.WithCancelCause(m.ctx)
// 		query = &sharedQuery{
// 			key:         key,
// 			plan:        plan,
// 			ctx:         ctx,
// 			ctxCancel:   ctxCancel,
// 			subscribers: make(map[uint64]*subscription),
// 		}
// 		plan.Handler = func(index uint64, data any) {
// 			// 按目标类型解码未Change
// 			snapshot, err := decodeWatchSnapshot(index, data)
// 			if err != nil {
// 				query.stop(err)
// 				return
// 			}
// 			m.mutex.Lock()
// 			defer m.mutex.Unlock()
// 			query.publish(snapshot)
// 		}
// 		m.observeWatchQueries(ctx, plan)
// 		m.queries[key] = query
// 	}

// 	return nil, nil
// }
