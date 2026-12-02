package xscripts

import (
	"math"
	"sync/atomic"
	"time"
)

// EngineStats 引擎统计信息
type EngineStats struct {
	EngineType       string           // 引擎类型
	CallCount        int64            // 总调用次数
	ErrorCount       int64            // 错误次数
	TimeoutCount     int64            // 超时次数
	TotalElapsedTime int64            // 总耗时-纳秒
	AvgElapsedTime   int64            // 平均耗时-纳秒
	MaxElapsedTime   int64            // 最大耗时-纳秒
	MinElapsedTime   int64            // 最小耗时-纳秒
	ReloadCount      int64            // 热重载次数
	LastReloadAt     int64            // 最后一次重载时间时间戳
	ScriptFiles      []ScriptFileInfo // 已加载的脚本文件信息
	Metadata         map[string]any   // 扩展元数据
}

// ScriptFileInfo 脚本文件信息
type ScriptFileInfo struct {
	Path       string // 路径
	Size       int64  // 文件大小
	LoadAt     int64  // 加载时间时间戳
	CallCount  int64  // 调用次数
	ErrorCount int64  // 错误次数
	LastCallAt int64  // 最后一次调用时间时间戳
}

// EngineStatistics 引擎信息统计收集器
type EngineStatistics struct {
	engineType       EngineType   // 引擎类型
	callCount        atomic.Int64 // 调用次数
	errorCount       atomic.Int64 // 错误次数
	timeoutCount     atomic.Int64 // 超时次数
	totalElapsedTime atomic.Int64 // 总耗时-纳秒
	avgElapsedTime   atomic.Int64 // 平均耗时-纳秒
	maxElapsedTime   atomic.Int64 // 最大耗时-纳秒
	minElapsedTime   atomic.Int64 // 最小耗时-纳秒
	reloadCount      atomic.Int64 // 热重载次数
	lastReloadAt     atomic.Int64 // 最后一次重载时间时间戳
}

// NewEngineStatistics 引擎信息统计收集器 构造函数
func NewEngineStatistics(engine EngineType) *EngineStatistics {
	instance := &EngineStatistics{engineType: engine}

	instance.minElapsedTime.Store(math.MaxInt64) // 初始化为 int64 max

	return instance
}

// OnCall 记录调用
func (e *EngineStatistics) OnCall(elapsedTime time.Duration, err error) {
	e.callCount.Add(1)
	elapsedNs := elapsedTime.Nanoseconds()
	e.totalElapsedTime.Add(elapsedNs)

	if err != nil {
		e.errorCount.Add(1)
	}
	// cas 更新
	for {
		old := e.maxElapsedTime.Load()
		if elapsedNs <= old {
			break
		}
		if e.maxElapsedTime.CompareAndSwap(old, elapsedNs) {
			break
		}
	}

	for {
		old := e.minElapsedTime.Load()
		if elapsedNs >= old {
			break
		}
		if e.minElapsedTime.CompareAndSwap(old, elapsedNs) {
			break
		}
	}
}

// OnTimeout 记录超时
func (e *EngineStatistics) OnTimeout() {
	e.timeoutCount.Add(1)
}

// OnReload 记录重载
func (e *EngineStatistics) OnReload() {
	e.reloadCount.Add(1)
	e.lastReloadAt.Store(time.Now().UnixNano())
}

// Reset 重置统计信息
func (e *EngineStatistics) Reset() {
	e.callCount.Store(0)
	e.errorCount.Store(0)
	e.timeoutCount.Store(0)
	e.totalElapsedTime.Store(0)
	e.maxElapsedTime.Store(0)
	e.minElapsedTime.Store(math.MaxInt64)
	e.reloadCount.Store(0)
	e.lastReloadAt.Store(0)
}

// GetStats 统计信息快照
func (e *EngineStatistics) Snapshot() *EngineStats {
	callCnt := e.callCount.Load()
	totalElapsed := e.totalElapsedTime.Load()
	avgElapsed := int64(0)

	if callCnt > 0 {
		avgElapsed = totalElapsed / callCnt
	}

	minElapsed := e.minElapsedTime.Load()
	if minElapsed == math.MaxInt64 {
		minElapsed = 0
	}

	return &EngineStats{
		EngineType:       string(e.engineType),
		CallCount:        callCnt,
		ErrorCount:       e.errorCount.Load(),
		TimeoutCount:     e.timeoutCount.Load(),
		TotalElapsedTime: totalElapsed,
		AvgElapsedTime:   avgElapsed,
		MaxElapsedTime:   e.maxElapsedTime.Load(),
		MinElapsedTime:   minElapsed,
		ReloadCount:      e.reloadCount.Load(),
		LastReloadAt:     e.lastReloadAt.Load(),
	}
}
