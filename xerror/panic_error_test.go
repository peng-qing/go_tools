package xerror_test

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/peng-qing/go_tools/xerror"
)

type detailError struct{ code int }

func (e *detailError) Error() string { return fmt.Sprintf("detail: %d", e.code) }

// Keep a real business frame in the captured panic stack.
//
//go:noinline
func panicOrigin(value any) { panic(value) }

func capturePanic(value any) (err error) {
	defer func() {
		if value := recover(); value != nil {
			err = xerror.NewPanicError("worker.Run", value)
		}
	}()
	panicOrigin(value)
	return nil
}

func TestPanicErrorMessage(t *testing.T) {
	tests := []struct {
		name, action string
		value        any
		want         string
	}{
		{"action", "worker.Run", "failure", "panic in worker.Run: failure"},
		{"empty action", "", "failure", "panic: failure"},
		{"integer", "worker.Run", 42, "panic in worker.Run: 42"},
		{"nil value", "", nil, "panic: <nil>"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pe := xerror.NewPanicError(tt.action, tt.value)
			if got := pe.Error(); got != tt.want {
				t.Fatalf("Error() = %q, want %q", got, tt.want)
			}
			if pe.Action() != tt.action {
				t.Fatalf("Action() = %q", pe.Action())
			}
			if pe.Value() != tt.value {
				t.Fatalf("Value() = %#v, want %#v", pe.Value(), tt.value)
			}
		})
	}
}

func TestPanicErrorPreservesCause(t *testing.T) {
	cause := &detailError{code: 17}
	err := capturePanic(cause)
	var pe *xerror.PanicError
	if !errors.As(err, &pe) {
		t.Fatalf("error = %T, want PanicError", err)
	}
	if pe.Value() != cause || errors.Unwrap(pe) != cause {
		t.Fatal("original cause not preserved")
	}
	if !errors.Is(pe, cause) {
		t.Fatal("errors.Is cannot find cause")
	}
	var detail *detailError
	if !errors.As(pe, &detail) || detail != cause {
		t.Fatal("errors.As cannot find cause")
	}
	if xerror.NewPanicError("worker.Run", "failure").Unwrap() != nil {
		t.Fatal("non-error value should not unwrap")
	}
}

func TestPanicErrorThroughJoin(t *testing.T) {
	cause := errors.New("cause")
	original := capturePanic(cause)
	err := errors.Join(errors.New("other"), fmt.Errorf("component: %w", original))
	var pe *xerror.PanicError
	if !errors.As(err, &pe) || pe != original {
		t.Fatal("PanicError not found through wrapping and Join")
	}
	if !errors.Is(err, cause) {
		t.Fatal("cause not found through wrapping and Join")
	}
}

func TestPanicErrorStack(t *testing.T) {
	value := &struct{ ID int }{ID: 23}
	err := capturePanic(value)
	var pe *xerror.PanicError
	if !errors.As(err, &pe) {
		t.Fatal("missing PanicError")
	}
	if pe.Value() != value {
		t.Fatal("original pointer value not preserved")
	}
	before := pe.StackTrace()
	if !strings.Contains(before, "goroutine ") || !strings.Contains(before, ".panicOrigin(") {
		t.Fatalf("stack missing panic origin: %s", before)
	}
	stack := pe.Stack()
	if string(stack) != before {
		t.Fatal("Stack and StackTrace differ")
	}
	stack[0] ^= 0xff
	if pe.StackTrace() != before {
		t.Fatal("Stack exposed internal mutable bytes")
	}
	if fmt.Sprintf("%+v", pe) != pe.Error()+"\n"+before {
		t.Fatal("detailed format differs from captured stack or repeats message")
	}
	if pe.StackTrace() != before {
		t.Fatal("formatting changed captured stack")
	}
}

func TestPanicErrorFormat(t *testing.T) {
	pe := xerror.NewPanicError("worker.Run", "failure")
	message := pe.Error()
	for _, format := range []string{"%v", "%s", "%q", "%+q", "%80v", "%-80s", "%.5v", "%.5s"} {
		t.Run(format, func(t *testing.T) {
			if got, want := fmt.Sprintf(format, pe), fmt.Sprintf(format, message); got != want {
				t.Fatalf("format %s = %q, want %q", format, got, want)
			}
		})
	}
	// Use a dynamic verb so go vet does not reject this intentional diagnostic test.
	format := "%d"
	want := "%!d(*xerror.PanicError=" + message + ")"
	if got := fmt.Sprintf(format, pe); got != want {
		t.Fatalf("unsupported verb = %q, want %q", got, want)
	}
}

func TestPanicErrorNilAndZero(t *testing.T) {
	var pe *xerror.PanicError
	if pe.Error() != "<nil>" || pe.Action() != "" || pe.Value() != nil || pe.Unwrap() != nil || pe.Stack() != nil || pe.StackTrace() != "" {
		t.Fatal("unexpected nil receiver behavior")
	}
	if got := fmt.Sprintf("%+v", pe); got != "<nil>" {
		t.Fatalf("nil detailed format = %q", got)
	}
	var zero xerror.PanicError
	if zero.Error() != "panic: <nil>" || zero.Stack() != nil || zero.StackTrace() != "" || zero.Unwrap() != nil {
		t.Fatal("unexpected zero value behavior")
	}
	if got := fmt.Sprintf("%+v", &zero); got != zero.Error() {
		t.Fatalf("zero detailed format = %q", got)
	}
}

func TestPanicNil(t *testing.T) {
	// With the default modern Go behavior, panic(nil) becomes PanicNilError.
	// GODEBUG=panicnil=1 intentionally restores the historical behavior.
	var value any
	func() {
		defer func() { value = recover() }()
		panicOrigin(nil)
	}()
	if value == nil {
		t.Skip("legacy panicnil behavior enabled")
	}
	if _, ok := value.(*runtime.PanicNilError); !ok {
		t.Fatalf("panic(nil) value = %T", value)
	}
	pe := xerror.NewPanicError("worker.Run", value)
	var target *runtime.PanicNilError
	if !errors.As(pe, &target) {
		t.Fatal("panic(nil) cause not preserved")
	}
}
