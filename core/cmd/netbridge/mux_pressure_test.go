package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"netbridgepro/internal/client"
	"netbridgepro/internal/server"
)

func TestMuxRuntimePressure(t *testing.T) {
	for _, count := range []int{128, 256, 512} {
		t.Run(fmt.Sprintf("Streams%d", count), func(t *testing.T) {
			runMuxPressure(t, count)
		})
	}
}

func runMuxPressure(t *testing.T, count int) {
	ctx, cancel := context.WithTimeout(
		context.Background(), 90*time.Second,
	)
	defer cancel()

	target := muxRuntimeListener(t)
	tunnel := muxRuntimeListener(t)
	public := muxRuntimeListener(t)

	targetPort := target.Addr().(*net.TCPAddr).Port
	tunnelPort := tunnel.Addr().(*net.TCPAddr).Port
	publicPort := public.Addr().(*net.TCPAddr).Port

	tunnelAddr := tunnel.Addr().String()
	publicAddr := public.Addr().String()

	var echoWG sync.WaitGroup

	echoWG.Add(1)

	go func() {
		defer echoWG.Done()

		for {
			conn, err := target.AcceptTCP()

			if err != nil {
				return
			}

			echoWG.Add(1)

			go func(c *net.TCPConn) {
				defer echoWG.Done()
				defer c.Close()

				stop := context.AfterFunc(ctx, func() {
					c.Close()
				})
				defer stop()

				c.SetDeadline(
					time.Now().Add(60 * time.Second),
				)

				io.Copy(c, c)
			}(conn)
		}
	}()

	defer func() {
		cancel()
		target.Close()
		echoWG.Wait()
	}()

	deployment := filepath.Join(
		t.TempDir(), "deployment",
	)

	if err := generateDeployment(
		net.ParseIP("127.0.0.1"),
		tunnelPort,
		publicPort,
		targetPort,
		deployment,
	); err != nil {
		t.Fatal(err)
	}

	sc, serverPath := muxRuntimeConfig(
		t, filepath.Join(deployment, "iran"),
	)

	cc, clientPath := muxRuntimeConfig(
		t, filepath.Join(deployment, "foreign"),
	)

	sc.Listen = tunnelAddr
	sc.Mappings[0].Listen = publicAddr
	cc.Remote = tunnelAddr

	muxRuntimeSave(t, sc, serverPath)
	muxRuntimeSave(t, cc, clientPath)

	iran, err := server.NewMux(sc)

	if err != nil {
		t.Fatal(err)
	}

	foreign, err := client.NewMux(cc)

	if err != nil {
		t.Fatal(err)
	}

	tunnel.Close()
	public.Close()

	serverDone := make(chan error, 1)
	clientDone := make(chan error, 1)

	go func() {
		serverDone <- iran.Run(ctx)
	}()

	go func() {
		clientDone <- foreign.Run(ctx)
	}()

	defer func() {
		cancel()

		for _, done := range []<-chan error{
			serverDone, clientDone,
		} {
			select {
			case err := <-done:
				if err != nil {
					t.Error(err)
				}
			case <-time.After(5 * time.Second):
				t.Error("Runtime shutdown timeout")
			}
		}
	}()

	muxRuntimeWait(t, ctx, func() bool {
		nodes := iran.Snapshot()

		return len(nodes) == 1 &&
			nodes[0].Manager.Sessions == 4 &&
			nodes[0].AdmissionAvailable == 512 &&
			foreign.Status().Online == 4
	})

	runtime.GC()

	var baseline runtime.MemStats
	runtime.ReadMemStats(&baseline)

	baselineGoroutines := runtime.NumGoroutine()

	t.Logf(
		"Baseline heap: %.2f MiB",
		float64(baseline.HeapAlloc)/1048576,
	)

	type resourcePeak struct {
		heap       uint64
		sys        uint64
		goroutines int
	}

	peak := resourcePeak{
		heap:       baseline.HeapAlloc,
		sys:        baseline.Sys,
		goroutines: baselineGoroutines,
	}

	sampleStop := make(chan struct{})
	sampleDone := make(chan struct{})

	go func() {
		defer close(sampleDone)

		ticker := time.NewTicker(
			20 * time.Millisecond,
		)
		defer ticker.Stop()

		for {
			var stats runtime.MemStats
			runtime.ReadMemStats(&stats)

			if stats.HeapAlloc > peak.heap {
				peak.heap = stats.HeapAlloc
			}

			if stats.Sys > peak.sys {
				peak.sys = stats.Sys
			}

			if n := runtime.NumGoroutine(); n > peak.goroutines {
				peak.goroutines = n
			}

			select {
			case <-sampleStop:
				return
			case <-ticker.C:
			}
		}
	}()

	var stopOnce sync.Once

	stopSampling := func() {
		stopOnce.Do(func() {
			close(sampleStop)
			<-sampleDone
		})
	}

	defer stopSampling()

	conns := make([]net.Conn, 0, count)

	defer func() {
		for _, conn := range conns {
			conn.Close()
		}
	}()

	openStarted := time.Now()
	lastDiagnostic := time.Time{}

	dialer := net.Dialer{
		Timeout: 5 * time.Second,
	}

	for i := 0; i < count; i++ {
		conn, err := dialer.DialContext(
			ctx, "tcp", publicAddr,
		)

		if err != nil {
			t.Fatalf("Connection %d: %v", i, err)
		}

		conns = append(conns, conn)

		conn.SetDeadline(
			time.Now().Add(60 * time.Second),
		)
	}

	muxRuntimeWait(t, ctx, func() bool {
		nodes := iran.Snapshot()

		ready := len(nodes) == 1 &&
			nodes[0].Manager.Active == count &&
			nodes[0].Reserved == 0 &&
			nodes[0].AdmissionAvailable == 512-count

		if !ready && time.Since(lastDiagnostic) >= 5*time.Second {
			lastDiagnostic = time.Now()

			t.Logf(
				"Admission diagnostic: expected=%d elapsed=%v client=%+v",
				count, time.Since(openStarted), foreign.Status(),
			)

			for _, node := range nodes {
				t.Logf(
					"Admission: active=%d reserved=%d available=%d sessions=%d",
					node.Manager.Active,
					node.Reserved,
					node.AdmissionAvailable,
					node.Manager.Sessions,
				)

				for _, detail := range node.Manager.Details {
					t.Logf(
						"Session %d: active=%d available=%d",
						detail.ID,
						detail.Active,
						detail.Available,
					)
				}
			}
		}

		return ready
	})

	t.Logf("Confirmed simultaneous streams: %d", count)

	t.Logf(
		"All streams established in: %v",
		time.Since(openStarted),
	)

	nodes := iran.Snapshot()

	for _, detail := range nodes[0].Manager.Details {
		t.Logf(
			"Session %d: active=%d available=%d",
			detail.ID,
			detail.Active,
			detail.Available,
		)
	}

	const payloadSize = 256 * 1024

	results := make(chan error, count)
	start := make(chan struct{})

	for i, conn := range conns {
		go func(index int, c net.Conn) {
			<-start

			results <- muxPressureTransfer(
				c, index, payloadSize,
			)
		}(i, conn)
	}

	transferStarted := time.Now()

	close(start)

	var failures []error

	for i := 0; i < count; i++ {
		if err := <-results; err != nil {
			failures = append(failures, err)
		}
	}

	elapsed := time.Since(transferStarted)

	if len(failures) != 0 {
		t.Fatalf(
			"Failed transfers: %d; first error: %v",
			len(failures), failures[0],
		)
	}

	total := int64(count) * payloadSize * 2

	t.Logf("Verified transfers: %d/%d", count, count)
	t.Logf("Exact bidirectional bytes: %d", total)
	t.Logf("Transfer elapsed: %v", elapsed)

	t.Logf(
		"Local TLS aggregate throughput: %.2f Mbps",
		float64(total)*8/elapsed.Seconds()/1000000,
	)

	for _, conn := range conns {
		conn.Close()
	}

	muxRuntimeWait(t, ctx, func() bool {
		nodes := iran.Snapshot()

		return len(nodes) == 1 &&
			nodes[0].Manager.Active == 0 &&
			nodes[0].Reserved == 0 &&
			nodes[0].AdmissionAvailable == 512
	})

	stopSampling()

	t.Logf(
		"Sampled peak heap: %.2f MiB",
		float64(peak.heap)/1048576,
	)

	t.Logf(
		"Sampled peak Go Sys memory: %.2f MiB",
		float64(peak.sys)/1048576,
	)

	t.Logf(
		"Sampled peak goroutines: %d",
		peak.goroutines,
	)

	runtime.GC()

	var after runtime.MemStats
	runtime.ReadMemStats(&after)

	t.Logf(
		"Heap after cleanup and GC: %.2f MiB",
		float64(after.HeapAlloc)/1048576,
	)

	t.Logf(
		"Goroutines baseline=%d after=%d",
		baselineGoroutines,
		runtime.NumGoroutine(),
	)

	t.Log("All stream capacity restored: 512")
}

const muxPressureChunkSize = 16 * 1024

// muxPressureByte binds the test data to both the stream
// identity and the absolute byte position.
func muxPressureByte(index, offset int) byte {
	x := uint64(index+1)*0x9e3779b97f4a7c15 ^
		uint64(offset/8)*0xbf58476d1ce4e5b9

	x ^= x >> 30
	x *= 0xbf58476d1ce4e5b9
	x ^= x >> 27
	x *= 0x94d049bb133111eb
	x ^= x >> 31

	return byte(x >> (uint(offset%8) * 8))
}

func muxPressureFill(dst []byte, index, offset int) {
	for i := range dst {
		dst[i] = muxPressureByte(index, offset+i)
	}
}

func muxPressureVerify(
	data []byte,
	index, offset int,
) error {
	for i, got := range data {
		want := muxPressureByte(index, offset+i)

		if got != want {
			return fmt.Errorf(
				"Stream %d payload mismatch at offset %d: got=%02x want=%02x",
				index, offset+i, got, want,
			)
		}
	}

	return nil
}

func muxPressureTransfer(
	conn net.Conn,
	index int,
	size int,
) error {
	defer conn.Close()

	if size < 0 {
		return fmt.Errorf("invalid payload size: %d", size)
	}

	writeDone := make(chan error, 1)

	go func() {
		err := muxPressureWrite(conn, index, size)

		if err != nil {
			conn.Close()
		}

		writeDone <- err
	}()

	readErr := muxPressureRead(conn, index, size)

	if readErr != nil {
		conn.Close()
	}

	writeErr := <-writeDone

	if readErr != nil {
		return readErr
	}

	if writeErr != nil {
		return writeErr
	}

	tcp, ok := conn.(*net.TCPConn)

	if !ok {
		return fmt.Errorf("TCP connection required")
	}

	if err := tcp.CloseWrite(); err != nil {
		return err
	}

	var b [1]byte

	if n, err := conn.Read(b[:]); n != 0 || err != io.EOF {
		return fmt.Errorf(
			"Stream %d half-close: n=%d err=%v",
			index, n, err,
		)
	}

	return nil
}

func muxPressureWrite(
	dst io.Writer,
	index, size int,
) error {
	buf := make([]byte, muxPressureChunkSize)

	for offset := 0; offset < size; {
		count := min(len(buf), size-offset)
		chunk := buf[:count]

		muxPressureFill(chunk, index, offset)

		for written := 0; written < count; {
			n, err := dst.Write(chunk[written:])

			if n < 0 || n > count-written {
				return fmt.Errorf("invalid write count: %d", n)
			}

			written += n

			if err != nil {
				return err
			}

			if n == 0 {
				return io.ErrNoProgress
			}
		}

		offset += count
	}

	return nil
}

func muxPressureRead(
	src io.Reader,
	index, size int,
) error {
	buf := make([]byte, muxPressureChunkSize)

	for offset := 0; offset < size; {
		count := min(len(buf), size-offset)
		chunk := buf[:count]

		if _, err := io.ReadFull(src, chunk); err != nil {
			return err
		}

		if err := muxPressureVerify(
			chunk, index, offset,
		); err != nil {
			return err
		}

		offset += count
	}

	return nil
}

func TestMuxPressureStreamingPattern(t *testing.T) {
	const size = muxPressureChunkSize*2 + 37

	data := make([]byte, size)
	muxPressureFill(data, 7, 0)

	if err := muxPressureVerify(data, 7, 0); err != nil {
		t.Fatal(err)
	}

	for offset := 0; offset < size; {
		count := min(997, size-offset)
		chunk := make([]byte, count)

		muxPressureFill(chunk, 7, offset)

		for i, got := range chunk {
			if got != data[offset+i] {
				t.Fatal("chunk boundary changed data")
			}
		}

		offset += count
	}

	if err := muxPressureVerify(data, 263, 0); err == nil {
		t.Fatal("cross-stream data accepted")
	}

	if err := muxPressureVerify(data, 7, 1); err == nil {
		t.Fatal("shifted payload accepted")
	}

	data[len(data)-1] ^= 0xff

	if err := muxPressureVerify(data, 7, 0); err == nil {
		t.Fatal("corrupted payload accepted")
	}

	t.Log("Stream identity, chunk boundaries and corruption detection: VERIFIED")
}

func TestMuxPressureStreamingIO(t *testing.T) {
	for _, size := range []int{
		0, 1, 17,
		muxPressureChunkSize - 1,
		muxPressureChunkSize,
		muxPressureChunkSize + 1,
		256 * 1024,
	} {
		r, w := io.Pipe()
		done := make(chan error, 1)

		go func() {
			err := muxPressureWrite(w, 511, size)
			w.CloseWithError(err)
			done <- err
		}()

		readErr := muxPressureRead(r, 511, size)
		r.Close()

		writeErr := <-done

		if readErr != nil || writeErr != nil {
			t.Fatalf(
				"size=%d read=%v write=%v",
				size, readErr, writeErr,
			)
		}
	}

	t.Log("Exact streaming transfer and partial final chunks: VERIFIED")
}
