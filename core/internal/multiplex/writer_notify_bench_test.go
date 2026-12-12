package multiplex

import (
	"bytes"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"

	"netbridgepro/internal/protocol"
)

func BenchmarkWriterNotification(b *testing.B) {
	for _, size := range []int{64, 1024, 16384} {
		for _, streams := range []int{1, 16, 64} {
			name := fmt.Sprintf("Size%d/Streams%d", size, streams)

			b.Run(name, func(b *testing.B) {
				left, right := net.Pipe()

				writer, err := NewFrameWriter(left)
				if err != nil {
					left.Close()
					right.Close()
					b.Fatal(err)
				}

				defer writer.Close()
				defer right.Close()

				if err := right.SetDeadline(
					time.Now().Add(60 * time.Second),
				); err != nil {
					b.Fatal(err)
				}

				payload := bytes.Repeat([]byte{0x5a}, size)

				received := make(chan error, 1)
				failures := make(chan error, streams)

				var wg sync.WaitGroup

				b.ReportAllocs()
				b.SetBytes(int64(size))
				b.ResetTimer()

				go func() {
					counts := make([]int, streams)

					for i := 0; i < b.N; i++ {
						frame, err := protocol.ReadFrame(right)
						if err != nil {
							received <- err
							right.Close()
							return
						}

						if frame.Type != protocol.TypeData ||
							frame.StreamID == 0 ||
							frame.StreamID > uint32(streams) ||
							!bytes.Equal(frame.Payload, payload) {
							received <- fmt.Errorf("invalid frame")
							right.Close()
							return
						}

						counts[frame.StreamID-1]++
					}

					for id, count := range counts {
						expected := b.N / streams

						if id < b.N%streams {
							expected++
						}

						if count != expected {
							received <- fmt.Errorf(
								"stream %d count=%d expected=%d",
								id+1, count, expected,
							)
							return
						}
					}

					received <- nil
				}()

				for id := 0; id < streams; id++ {
					count := b.N / streams

					if id < b.N%streams {
						count++
					}

					wg.Add(1)

					go func(id uint32, count int) {
						defer wg.Done()

						frame := protocol.Frame{
							Type:     protocol.TypeData,
							StreamID: id,
							Payload:  payload,
						}

						for i := 0; i < count; i++ {
							if err := writer.Write(frame); err != nil {
								failures <- err
								right.Close()
								return
							}
						}
					}(uint32(id+1), count)
				}

				wg.Wait()
				err = <-received

				b.StopTimer()

				close(failures)

				for failure := range failures {
					b.Fatal(failure)
				}

				if err != nil {
					b.Fatal(err)
				}

				writer.mu.Lock()
				pending := writer.scheduler.count()
				writer.mu.Unlock()

				if pending != 0 {
					b.Fatal("pending frames remain")
				}
			})
		}
	}
}
