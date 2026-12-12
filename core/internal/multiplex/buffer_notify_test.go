package multiplex

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"
)

func TestBufferNotificationWakeup(t *testing.T) {
	for _, action := range []string{
		"write", "finish", "close",
	} {
		t.Run(action, func(t *testing.T) {
			b, err := NewStreamBuffer(1024)
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()

			ctx, cancel := context.WithTimeout(
				context.Background(), 2*time.Second,
			)
			defer cancel()

			type result struct {
				n    int
				data byte
				err  error
			}

			done := make(chan result, 1)

			go func() {
				var p [1]byte
				n, err := b.Read(ctx, p[:])
				done <- result{n, p[0], err}
			}()

			ticker := time.NewTicker(time.Millisecond)
			defer ticker.Stop()

			for {
				b.mu.Lock()
				waiting := b.changed != nil
				b.mu.Unlock()

				if waiting {
					break
				}

				select {
				case <-ctx.Done():
					t.Fatal("reader did not register")
				case <-ticker.C:
				}
			}

			switch action {
			case "write":
				if _, err := b.Write([]byte{42}); err != nil {
					t.Fatal(err)
				}
			case "finish":
				b.Finish()
			case "close":
				b.Close()
			}

			select {
			case r := <-done:
				switch action {
				case "write":
					if r.err != nil || r.n != 1 || r.data != 42 {
						t.Fatalf("invalid data result: %+v", r)
					}
				case "finish":
					if !errors.Is(r.err, io.EOF) {
						t.Fatalf("expected EOF: %v", r.err)
					}
				case "close":
					if !errors.Is(r.err, ErrBufferClosed) {
						t.Fatalf("expected close: %v", r.err)
					}
				}
			case <-ctx.Done():
				t.Fatal("reader wakeup timeout")
			}
		})
	}
}

func TestBufferNotificationRepeatedTransfer(t *testing.T) {
	b, err := NewStreamBuffer(InitialStreamWindow)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	ctx, cancel := context.WithTimeout(
		context.Background(), 5*time.Second,
	)
	defer cancel()

	input := make([]byte, 4096)
	output := make([]byte, len(input))

	for i := 0; i < 2048; i++ {
		for j := range input {
			input[j] = byte((i + j) % 251)
		}

		n, err := b.Write(input)
		if err != nil || n != len(input) {
			t.Fatalf("write failed: %d %v", n, err)
		}

		n, err = b.Read(ctx, output)
		if err != nil || n != len(output) {
			t.Fatalf("read failed: %d %v", n, err)
		}

		if !bytes.Equal(input, output) {
			t.Fatal("data corruption")
		}
	}

	if b.Len() != 0 {
		t.Fatal("buffer not empty")
	}
}

func BenchmarkBufferNotification(b *testing.B) {
	for _, size := range []int{
		64, 512, 1024, 4096, 16384,
	} {
		b.Run(fmt.Sprintf("Size%d", size), func(b *testing.B) {
			buffer, err := NewStreamBuffer(InitialStreamWindow)
			if err != nil {
				b.Fatal(err)
			}
			defer buffer.Close()

			ctx := context.Background()
			input := bytes.Repeat([]byte{0x5a}, size)
			output := make([]byte, size)

			if _, err := buffer.Write(input); err != nil {
				b.Fatal(err)
			}

			if _, err := buffer.Read(ctx, output); err != nil {
				b.Fatal(err)
			}

			b.ReportAllocs()
			b.SetBytes(int64(size))
			b.ResetTimer()

			for i := 0; i < b.N; i++ {
				input[0] = byte(i)

				n, err := buffer.Write(input)
				if err != nil || n != size {
					b.Fatalf("write: %d %v", n, err)
				}

				n, err = buffer.Read(ctx, output)
				if err != nil || n != size {
					b.Fatalf("read: %d %v", n, err)
				}

				if !bytes.Equal(input, output) {
					b.Fatal("data mismatch")
				}
			}

			b.StopTimer()

			if buffer.Len() != 0 {
				b.Fatal("pending data")
			}
		})
	}
}
