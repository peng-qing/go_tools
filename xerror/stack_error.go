package xerror

import (
	"fmt"
	"io"
	"math"
	"runtime"
	"strings"
)

// 默认堆栈深度
const stackDepth = 32

var (
	_ error         = (*stackError)(nil)
	_ fmt.Formatter = (*stackError)(nil)
)

// stackError 为已有错误附加调用堆栈
// 不导出该类型, 支持Unwrap 返回原始错误
// 调用方通常只需要 WithStack、errors.Is、errors.As以及 fmt 的格式化功能
type stackError struct {
	cause error     // 原始错误
	pcs   []uintptr // 堆栈指针
}

// WithStack 每次调用都会为 err 捕获当前调用堆栈
// 堆栈从 WithStack 的调用者开始, err 为 nil 时返回 nil
func WithStack(err error) error {
	if err == nil {
		return nil
	}
	return &stackError{
		cause: err,
		pcs:   captureStack(0),
	}
}

// WithStackSkip 为 err 附加调用堆栈并额外跳过 skip 层调用
func WithStackSkip(err error, skip int) error {
	if err == nil {
		return nil
	}
	return &stackError{
		cause: err,
		pcs:   captureStack(skip),
	}
}

// captureStack 只能由 WithStack / WithStackSkip 直接调用
// 如果增加中间辅助函数需要同步调整固定跳帧数
func captureStack(skip int) []uintptr {
	// 0: runtime.Callers
	// 1: captureStack
	// 2: WithStack / WithStackSkip
	const baseSkip = 3
	if skip <= 0 || skip > math.MaxInt-baseSkip {
		skip = 0
	}
	pcs := make([]uintptr, stackDepth)
	n := runtime.Callers(baseSkip+skip, pcs)
	return pcs[:n]
}

// Error 保持原错误的普通文本表示, 不包含堆栈。
func (e *stackError) Error() string {
	return e.cause.Error()
}

// Unwrap 返回被包装的原错误
func (e *stackError) Unwrap() error {
	return e.cause
}

// StackTrace 返回当前包装层捕获的堆栈文本, 不包含错误消息和底层错误的堆栈
func (e *stackError) StackTrace() string {
	if len(e.pcs) == 0 {
		return ""
	}

	var builder strings.Builder
	e.writeStack(&builder)
	return builder.String()
}

// Format 实现 fmt.Formatter
func (e *stackError) Format(f fmt.State, verb rune) {
	switch verb {
	case 'v':
		if f.Flag('+') {
			// %+v: v：底层错误的详细输出, 再附加当前包装层的堆栈
			// 显式向底层传播 %+v, 不先输出 e.Error() 避免重复打印错误消息
			_, _ = fmt.Fprintf(f, "%+v", e.cause)
			if len(e.pcs) > 0 {
				_, _ = io.WriteString(f, "\n")
				e.writeStack(f)
			}
			return
		}
		// %v: 原错误消息
		_, _ = fmt.Fprintf(f, fmt.FormatString(f, verb), e.Error())
	case 's', 'q':
		// %s, %q: 原错误消息
		_, _ = fmt.Fprintf(f, fmt.FormatString(f, verb), e.Error())
	default:
		// 对不支持的格式动词 输出类似 fmt 的诊断信息
		_, _ = fmt.Fprintf(f, "%%!%c(*xerror.stackError=%s)", verb, e.Error())
	}
}

// writeStack 输出堆栈(不添加前导或结尾换行)
func (e *stackError) writeStack(w io.Writer) {
	if len(e.pcs) <= 0 {
		return
	}
	// 堆栈栈帧
	frames := runtime.CallersFrames(e.pcs)
	for index := 0; ; index++ {
		frame, more := frames.Next()
		if index > 0 {
			_, _ = io.WriteString(w, "\n")
		}
		// function
		//		/path/file.go:42
		_, _ = fmt.Fprintf(w, "%s\n\t%s:%d", frame.Function, frame.File, frame.Line)
		if !more {
			break
		}
	}
}
