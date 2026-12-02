package consul

import "errors"

var (
	ErrClosed       = errors.New("consul: client closed")             // Client 关闭
	ErrNotFound     = errors.New("consul: key not found")             // 目标Key未找到
	ErrWatchStopped = errors.New("consul: watch stopped")             // 订阅已经取消
	ErrWatchExited  = errors.New("consul: watch exited unexpectedly") // Plan 非预期结果
)
