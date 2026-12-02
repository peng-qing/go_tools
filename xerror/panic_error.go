package xerror

import (
	"fmt"
	"io"
	"runtime/debug"
)

var (
	_ error         = (*PanicError)(nil)
	_ fmt.Formatter = (*PanicError)(nil)
)

// PanicError 表示在明确的隔离边界中恢复的 panic
// 会保留操作名称, recover 得到的原始值以及创建时当前 goroutine 的堆栈
//
// 应在恢复 panic 的 deferred 函数中调用 NewPanicError以便堆栈包含实际 panic 的调用路径
// PanicError 本身不负责 recover、日志记录或重试策略
//
// 格式化规则:
//
//	%s,%v: 简洁的 panic 消息，不包含堆栈
//	%+v: 简洁消息及捕获的堆栈
//	%q：带双引号的简洁消息
//
// 当原始 panic 值实现 error 时, 支持Unwrap 返回该错误
// 因此支持标准库 errors.Is 和 errors.As
//
// 构造后内部字段不再修, 但 value 返回的原始值可能包含指针or切片或其他可变对象其并发安全由调用方负责
type PanicError struct {
	action string // 行为
	value  any    // 原始值
	stack  []byte // 堆栈信息
}

// NewPanicError 创建一个 PanicError, 并捕获当前 goroutine 的堆栈
func NewPanicError(action string, value any) *PanicError {
	return &PanicError{
		action: action,
		value:  value,
		stack:  debug.Stack(),
	}
}

// Error 返回简洁的 panic 描述(不含堆栈)
func (e *PanicError) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.action == "" {
		// panic: unexpected state
		return fmt.Sprintf("panic: %v", e.value)
	}
	// panic in worker.DoSomething: unexpected state
	return fmt.Sprintf("panic in %s: %v", e.action, e.value)
}

// Unwrap 返回原始 panic 值所表示的 error
func (e *PanicError) Unwrap() error {
	if e == nil {
		return nil
	}
	cause, _ := e.value.(error)
	return cause
}

// Action 返回发生 panic 的操作名称
func (e *PanicError) Action() string {
	if e == nil {
		return ""
	}
	return e.action
}

// Value 返回 recover 得到的原始 panic 值
func (e *PanicError) Value() any {
	if e == nil {
		return nil
	}
	return e.value
}

// Stack 返回捕获的堆栈副本
func (e *PanicError) Stack() []byte {
	if e == nil || len(e.stack) <= 0 {
		return nil
	}
	stack := make([]byte, len(e.stack))
	copy(stack, e.stack)
	return stack
}

// StackTrace 返回捕获的堆栈文本
func (e *PanicError) StackTrace() string {
	if e == nil {
		return ""
	}
	return string(e.stack)
}

// Format 实现 fmt.Formatter
func (e *PanicError) Format(f fmt.State, verb rune) {
	switch verb {
	case 'v':
		if f.Flag('+') {
			// %+v：Error() 后附加捕获的堆栈
			_, _ = io.WriteString(f, e.Error())
			if e != nil && len(e.stack) > 0 {
				_, _ = io.WriteString(f, "\n")
				_, _ = f.Write(e.stack)
			}
			return
		}
		// %v: Error()
		_, _ = fmt.Fprintf(f, fmt.FormatString(f, verb), e.Error())
	case 's', 'q':
		// %s, %q: Error()
		_, _ = fmt.Fprintf(f, fmt.FormatString(f, verb), e.Error())
	default:
		// 对不支持的格式动词 输出类似 fmt 的诊断信息
		_, _ = fmt.Fprintf(f, "%%!%c(*xerror.PanicError=%s)", verb, e.Error())
	}
}
