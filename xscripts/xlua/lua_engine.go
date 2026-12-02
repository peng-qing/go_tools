package xlua

import (
	"sync/atomic"
	"time"

	"github.com/peng-qing/go_tools/xscripts"
	lua "github.com/yuin/gopher-lua"
)

// luaSnapshot 不可变lua脚本快照 发布后内容不可修改
type luaSnapshot struct {
	epoch     uint64                        // 代数 vm是否对应当前版本
	programs  map[string]*lua.FunctionProto // 规范化script绝对路径 => 编译产物
	loadOrder []string                      // 稳定的脚本顶层执行顺序 避免map无序遍历
}

// luaVM lua 带生命周期信息的 Lua 虚拟机实例
type luaVM struct {
	State     *lua.LState  // 底层lua虚拟机
	epoch     int64        // 所属代数 创建时记录
	useCount  atomic.Int64 // 调用次数
	createdAt time.Time    // 创建时间
}

// LuaEngine Lua 脚本引擎实现
type LuaEngine struct {
	engineConf *xscripts.EngineConfig     // 配置
	stats      *xscripts.EngineStatistics // 统计
}
