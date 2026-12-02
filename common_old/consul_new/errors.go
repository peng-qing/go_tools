package consul

import (
	"errors"
	"fmt"
)

var (
	ErrClosed       = errors.New("consul: client closed")             // Client 已关闭
	ErrNotFound     = errors.New("consul: key not found")             // Get 查询的 Key 不存在
	ErrWatchStopped = errors.New("consul: watch stopped")             // 调用方通过句柄主动停止订阅
	ErrWatchExited  = errors.New("consul: watch exited unexpectedly") // Plan 非预期结束
)

// WatchPanicError 表示业务 handler 发生 panic，可通过 errors.As 获取详情。
type WatchPanicError struct {
	Value any    // recover 获取的 panic 值
	Stack []byte // panic 时复制的 goroutine 堆栈
}

// Error 返回 panic 诊断信息。
func (e *WatchPanicError) Error() string {
	return fmt.Sprintf("consul: watch handler panic: %v\n%s", e.Value, e.Stack)
}
