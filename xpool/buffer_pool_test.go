package xpool_test

import (
	"io"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/peng-qing/go_tools/xpool"
)

func TestBufferAppend(t *testing.T) {
	b := xpool.NewBufferPool().Get()
	defer b.Free()
	b.AppendByte('[')
	b.AppendBytes([]byte("go"))
	b.AppendString("] ")
	b.AppendInt(math.MinInt64)
	b.AppendByte(' ')
	b.AppendUint(math.MaxUint64)
	b.AppendByte(' ')
	b.AppendBool(false)
	b.AppendByte(' ')
	b.AppendFloat(1.25, 64)
	b.AppendByte(' ')
	b.AppendTime(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), time.RFC3339)
	want := "[go] -9223372036854775808 18446744073709551615 false 1.25 2026-01-02T03:04:05Z"
	if b.String() != want || string(b.Bytes()) != want || b.Len() != len(want) {
		t.Fatalf("buffer = %q, len=%d", b.Bytes(), b.Len())
	}
	b.Reset()
	if b.Len() != 0 || b.String() != "" {
		t.Fatal("Reset retained content")
	}
}

func TestBufferWriters(t *testing.T) {
	b := xpool.NewBufferPool().Get()
	defer b.Free()
	var w io.Writer = b
	var bw io.ByteWriter = b
	var sw io.StringWriter = b
	if n, err := w.Write(nil); n != 0 || err != nil {
		t.Fatalf("Write(nil) = %d, %v", n, err)
	}
	if n, err := w.Write([]byte("Go")); n != 2 || err != nil {
		t.Fatalf("Write = %d, %v", n, err)
	}
	if err := bw.WriteByte(':'); err != nil {
		t.Fatal(err)
	}
	if n, err := sw.WriteString("池"); n != len("池") || err != nil {
		t.Fatalf("WriteString = %d, %v", n, err)
	}
	if got := b.String(); got != "Go:池" {
		t.Fatalf("content = %q", got)
	}
}

func TestBufferTrimNewLine(t *testing.T) {
	b := xpool.NewBufferPool().Get()
	defer b.Free()
	for _, tc := range []struct{ in, want string }{{"", ""}, {"abc", "abc"}, {"a\nb", "a\nb"}, {"abc\n", "abc"}, {"abc\n\n", "abc\n"}, {"\n", ""}} {
		b.Reset()
		b.AppendString(tc.in)
		b.TrimNewLine()
		if got := b.String(); got != tc.want {
			t.Errorf("TrimNewLine(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestBufferPoolConcurrentCheckout(t *testing.T) {
	pool := xpool.NewBufferPool()
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			marker := byte(i + 1)
			for range 100 {
				b := pool.Get()
				if b.Len() != 0 {
					t.Errorf("checkout retained %d bytes", b.Len())
					b.Free()
					return
				}
				b.AppendByte(marker)
				if got := b.Bytes(); len(got) != 1 || got[0] != marker {
					t.Error("checked-out buffer content changed")
					b.Free()
					return
				}
				b.Free()
			}
		}()
	}
	close(start)
	wg.Wait()
}
