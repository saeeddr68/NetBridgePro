package multiplex

import (
	"context"
	"io"
	"testing"
	"time"
)

func TestBufferWraparound(t *testing.T) {
	b, err := NewStreamBuffer(8)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	ctx := context.Background()

	if _, err := b.Write([]byte("abcdef")); err != nil {
		t.Fatal(err)
	}

	first := make([]byte, 4)

	n, err := b.Read(ctx, first)
	if err != nil || n != 4 || string(first) != "abcd" {
		t.Fatal("incorrect first read")
	}

	if _, err := b.Write([]byte("ghijkl")); err != nil {
		t.Fatal(err)
	}

	if _, err := b.Write([]byte("x")); err != ErrBufferFull {
		t.Fatal("buffer overflow accepted")
	}

	result := make([]byte, 8)

	n, err = b.Read(ctx, result)

	if err != nil || n != 8 ||
		string(result) != "efghijkl" {
		t.Fatal("ring buffer ordering failure")
	}
}

func TestBufferFinish(t *testing.T) {
	b, err := NewStreamBuffer(1024)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	if _, err := b.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}

	b.Finish()

	if _, err := b.Write([]byte("x")); err != ErrBufferClosed {
		t.Fatal("write after finish accepted")
	}

	result := make([]byte, 5)

	n, err := b.Read(context.Background(), result)

	if err != nil || n != 5 || string(result) != "hello" {
		t.Fatal("pending data lost")
	}

	if _, err := b.Read(
		context.Background(), result,
	); err != io.EOF {
		t.Fatal("EOF not received")
	}

	if b.data != nil {
		t.Fatal("buffer memory retained")
	}
}

func TestBufferCancellation(t *testing.T) {
	b, err := NewStreamBuffer(1024)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	ctx, cancel := context.WithTimeout(
		context.Background(), 20*time.Millisecond,
	)
	defer cancel()

	_, err = b.Read(ctx, make([]byte, 1))

	if err != context.DeadlineExceeded {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestBufferClose(t *testing.T) {
	b, err := NewStreamBuffer(1024)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(
		context.Background(), time.Second,
	)
	defer cancel()

	result := make(chan error, 1)

	go func() {
		_, err := b.Read(ctx, make([]byte, 1))
		result <- err
	}()

	b.Close()

	if err := <-result; err != ErrBufferClosed {
		t.Fatalf("unexpected error: %v", err)
	}

	if b.Len() != 0 || b.data != nil {
		t.Fatal("buffer not cleared")
	}
}

func TestBufferLazyAllocation(t *testing.T) {
	b, err := NewStreamBuffer(InitialStreamWindow)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	if b.data != nil {
		t.Fatal("premature allocation")
	}

	if _, err := b.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}

	if len(b.data) != MaxDataFrameSize {
		t.Fatal("incorrect allocation")
	}
}

func TestBufferInvalidCapacity(t *testing.T) {
	for _, size := range []int{
		-1, 0, InitialStreamWindow + 1,
	} {
		if _, err := NewStreamBuffer(size); err == nil {
			t.Fatal("invalid capacity accepted")
		}
	}
}
