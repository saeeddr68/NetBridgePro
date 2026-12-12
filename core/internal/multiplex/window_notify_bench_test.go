package multiplex

import (
	"context"
	"fmt"
	"testing"
)

func BenchmarkWindowNotification(b *testing.B) {
	for _, size := range []uint32{
		64, 1024, 4096, 16384,
	} {
		b.Run(fmt.Sprintf("Size%d", size), func(b *testing.B) {
			w, err := NewFlowWindow(InitialStreamWindow)
			if err != nil {
				b.Fatal(err)
			}
			defer w.Close()

			ctx := context.Background()

			b.ReportAllocs()
			b.ResetTimer()

			for i := 0; i < b.N; i++ {
				if err := w.Acquire(ctx, size); err != nil {
					b.Fatal(err)
				}

				if err := w.Release(size); err != nil {
					b.Fatal(err)
				}
			}

			b.StopTimer()

			if w.Available() != InitialStreamWindow {
				b.Fatal("credit accounting mismatch")
			}
		})
	}
}
