package xerror

import (
	"errors"
	"fmt"
	"io"
	"math"
	"runtime"
	"strings"
	"testing"
)

func firstFrame(err error) runtime.Frame {
	se := err.(*stackError)
	if len(se.pcs) == 0 {
		return runtime.Frame{}
	}
	frame, _ := runtime.CallersFrames(se.pcs).Next()
	return frame
}

//go:noinline
func stackHelper(err error) error { return WithStackSkip(err, 1) }

func TestWithStackNil(t *testing.T) {
	if WithStack(nil) != nil {
		t.Fatal("WithStack(nil) must return nil")
	}
	for _, skip := range []int{-1, 0, 1, math.MaxInt} {
		if WithStackSkip(nil, skip) != nil {
			t.Fatalf("WithStackSkip(nil, %d) must return nil", skip)
		}
	}
}

func TestWithStackCaller(t *testing.T) {
	_, file, line, _ := runtime.Caller(0)
	err := WithStack(errors.New("failure"))
	frame := firstFrame(err)
	if !strings.HasSuffix(frame.Function, ".TestWithStackCaller") || frame.File != file || frame.Line != line+1 {
		t.Fatalf("first frame = %+v, want current function at %s:%d", frame, file, line+1)
	}
	if n := len(err.(*stackError).pcs); n == 0 || n > stackDepth {
		t.Fatalf("stack depth = %d", n)
	}
}

func TestWithStackSkip(t *testing.T) {
	for _, skip := range []int{0, -1, math.MinInt, math.MaxInt} {
		// The current API normalizes negative and overflowing skips to zero.
		err := WithStackSkip(errors.New("failure"), skip)
		if got := firstFrame(err).Function; !strings.HasSuffix(got, ".TestWithStackSkip") {
			t.Fatalf("skip %d: first frame = %q", skip, got)
		}
	}
	err := stackHelper(errors.New("failure"))
	if got := firstFrame(err).Function; !strings.HasSuffix(got, ".TestWithStackSkip") {
		t.Fatalf("helper was not skipped: %s", got)
	}

	cause := errors.New("failure")
	err = WithStackSkip(cause, 10000)
	if got := err.(*stackError).StackTrace(); got != "" {
		t.Fatalf("expected exhausted stack, got %q", got)
	}
	if !errors.Is(err, cause) {
		t.Fatal("empty stack must preserve cause")
	}
	if got := fmt.Sprintf("%+v", err); got != cause.Error() {
		t.Fatalf("empty stack format = %q", got)
	}
}

func TestWithStackCauseAndJoin(t *testing.T) {
	cause := &testCause{message: "failure"}
	wrapped := WithStack(cause)
	if wrapped.Error() != cause.Error() || errors.Unwrap(wrapped) != cause || !errors.Is(wrapped, cause) {
		t.Fatal("message or cause was not preserved")
	}
	err := errors.Join(errors.New("other"), fmt.Errorf("operation: %w", wrapped))
	var target *testCause
	if !errors.As(err, &target) || target != cause {
		t.Fatal("cause not found through Join")
	}
	var stack *stackError
	if !errors.As(err, &stack) || stack != wrapped {
		t.Fatal("stack wrapper not found through Join")
	}
}

type testCause struct{ message string }

func (e *testCause) Error() string { return e.message }

type diagnosticCause struct{}

func (*diagnosticCause) Error() string { return "plain cause" }
func (e *diagnosticCause) Format(state fmt.State, verb rune) {
	if verb == 'v' && state.Flag('+') {
		_, _ = io.WriteString(state, "detailed cause")
		return
	}
	_, _ = io.WriteString(state, e.Error())
}

func TestWithStackFormat(t *testing.T) {
	err := WithStack(errors.New("failure"))
	for _, format := range []string{"%v", "%s", "%q", "%+q", "%80v", "%-80s", "%.5s", "%.5v"} {
		if got, want := fmt.Sprintf(format, err), fmt.Sprintf(format, err.Error()); got != want {
			t.Fatalf("format %s = %q, want %q", format, got, want)
		}
	}
	se := err.(*stackError)
	stack := se.StackTrace()
	if !strings.HasPrefix(stack, firstFrame(err).Function+"\n\t") || strings.HasSuffix(stack, "\n") {
		t.Fatalf("invalid stack format: %q", stack)
	}
	if got, want := fmt.Sprintf("%+v", err), "failure\n"+stack; got != want {
		t.Fatalf("detailed format = %q, want %q", got, want)
	}
	format := "%d"
	if got, want := fmt.Sprintf(format, err), "%!d(*xerror.stackError=failure)"; got != want {
		t.Fatalf("unsupported verb = %q, want %q", got, want)
	}
}

func TestWithStackPropagatesDetailedFormat(t *testing.T) {
	err := WithStack(&diagnosticCause{})
	want := "detailed cause\n" + err.(*stackError).StackTrace()
	if got := fmt.Sprintf("%+v", err); got != want {
		t.Fatalf("detailed cause not propagated: %q", got)
	}
}

func TestWithStackRepeatedCapture(t *testing.T) {
	cause := errors.New("failure")
	inner := WithStack(cause)
	outer := WithStack(inner)
	if outer == inner || errors.Unwrap(outer) != inner {
		t.Fatal("each invocation must create a wrapper")
	}
	want := fmt.Sprintf("%+v", inner) + "\n" + outer.(*stackError).StackTrace()
	if got := fmt.Sprintf("%+v", outer); got != want {
		t.Fatal("nested stacks not preserved")
	}
	if !errors.Is(outer, cause) {
		t.Fatal("nested wrappers lost cause")
	}
}

func TestWithStackAroundPanicError(t *testing.T) {
	cause := errors.New("failure")
	pe := NewPanicError("worker.Run", cause)
	err := WithStack(pe)
	var target *PanicError
	if !errors.As(err, &target) || target != pe || !errors.Is(err, cause) {
		t.Fatal("panic details lost")
	}
	want := fmt.Sprintf("%+v", pe) + "\n" + err.(*stackError).StackTrace()
	if got := fmt.Sprintf("%+v", err); got != want {
		t.Fatal("panic detailed format not propagated")
	}
}

func TestStandardWrappingDoesNotPropagateDetailedFormat(t *testing.T) {
	inner := WithStack(errors.New("failure"))
	wrapped := fmt.Errorf("operation: %w", inner)
	if got := fmt.Sprintf("%+v", wrapped); got != wrapped.Error() {
		t.Fatal("unexpected standard wrapping behavior")
	}
	if !errors.Is(wrapped, errors.Unwrap(inner)) {
		t.Fatal("standard wrapper lost cause")
	}
}
