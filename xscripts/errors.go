package xscripts

import "errors"

var (
	// ErrScriptNotFound 脚本未找到
	ErrScriptNotFound = errors.New("xscripts: script not found")
	// ErrScriptCompile 脚本编译失败
	ErrScriptCompile = errors.New("xscripts: script compile failed")
	// ErrScriptTimeout 脚本执行超时
	ErrScriptTimeout = errors.New("xscripts: script execution timeout")
	// ErrScriptPanic 脚本执行 panic
	ErrScriptPanic = errors.New("xscripts: script execution panic")
	// ErrFunctionNotFound 函数未找到
	ErrFunctionNotFound = errors.New("xscripts: function not found")
	// ErrInvalidArgument 参数无效
	ErrInvalidArgument = errors.New("xscripts: invalid argument")
	// ErrEngineNotInitialized 引擎未初始化
	ErrEngineNotInitialized = errors.New("xscripts: engine not initialized")
)
