package multiplex

import (
	"context"
	"fmt"
	"net"
	"testing"
)

func newAllocationBenchEngine(t testing.TB) *Engine {
	t.Helper()

	left, right := net.Pipe()

	engine, err := NewEngine(
		context.Background(),
		left,
		MaxStreamsPerSession,
		true,
		nil,
	)

	if err != nil {
		left.Close()
		right.Close()
		t.Fatal(err)
	}

	t.Cleanup(func() {
		right.Close()
		engine.Close()
		<-engine.Done()
	})

	return engine
}

func BenchmarkManagerSelection(b *testing.B) {
	for _, count := range []int{1, 2, 3, 4} {
		b.Run(fmt.Sprintf("MUX%d", count), func(b *testing.B) {
			manager, err := NewSessionManager(MaxManagedSessions)
			if err != nil {
				b.Fatal(err)
			}

			b.Cleanup(manager.Close)

			for i := 0; i < count; i++ {
				engine := newAllocationBenchEngine(b)

				if _, err := manager.Add(engine); err != nil {
					b.Fatal(err)
				}
			}

			if manager.Status().Sessions != count {
				b.Fatal("incorrect session count")
			}

			b.ReportAllocs()
			b.ResetTimer()

			for i := 0; i < b.N; i++ {
				id, engine, err := manager.Best()

				if err != nil || id == 0 || engine == nil {
					b.Fatalf("selection failed: %v", err)
				}
			}

			b.StopTimer()

			if manager.Reserved() != 0 {
				b.Fatal("unexpected reservation")
			}
		})
	}
}
