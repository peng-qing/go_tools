package xscripts

import "time"

const (
	defaultScriptTimeout = 5 * time.Second // 默认执行超时
	defaultVMPoolSize    = 100             // 默认 VM 池大小
	defaultVMUseCount    = 1000            // 默认 VM 最多使用 1000 次
	defaultVMAge         = 5 * time.Minute // 默认 VM 最多存活 5 分钟
	defaultInstructions  = 1000000         // 默认开启时最大指令数
)

// EngineConfig 引擎配置
type EngineConfig struct {
	Type                         EngineType    // 引擎类型
	ScriptDir                    string        // 脚本目录
	Timeout                      time.Duration // 脚本执行超时时间(默认5秒)
	MaxMemory                    int64         // 最大内存限制 0表示不限制 (字节)
	EnableInstructionCount       bool          // 是否启用指令计数熔断 (Debug 模式)
	MaxInstructions              int64         // 最大指令数 需开启计数熔断有效
	VMPoolSize                   int           // VM 池大小 默认值 100
	MaxVMUseCount                int           // VM 最大使用次数(超出后淘汰, 0无限制, 默认1000)
	MaxVMAge                     time.Duration // VM 最大存活时间 (0 不限制, 默认5分钟)
	AllowRequireWithoutScriptDir bool          // Js 在 ScriptDir 为空时允许历史行为
}
