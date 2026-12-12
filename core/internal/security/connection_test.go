package security

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

func testConnectionOptions() ConnectionOptions {
	return ConnectionOptions{
		ReadTimeout:     2 * time.Second,
		WriteTimeout:    2 * time.Second,
		IdleTimeout:     3 * time.Second,
		KeepAlive:       time.Second,
		ShutdownTimeout: time.Second,
	}
}

func waitConnectionStopped(
	t *testing.T,
	conn *ManagedConnection,
) {
	t.Helper()

	select {
	case <-conn.Stopped():
	case <-time.After(3 * time.Second):
		t.Fatal("connection watcher did not stop")
	}
}

func TestConnectionOptions(t *testing.T) {
	if err := DefaultConnectionOptions().Validate(); err != nil {
		t.Fatal(err)
	}

	if err := (ConnectionOptions{}).Validate(); err == nil {
		t.Fatal("invalid options accepted")
	}

	options := DefaultConnectionOptions()
	options.IdleTimeout = 25 * time.Hour

	if err := options.Validate(); err == nil {
		t.Fatal("excessive timeout accepted")
	}
}

func TestManagedConnectionTransfer(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()

	conn, err := NewManagedConnection(
		context.Background(),
		a,
		testConnectionOptions(),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	payload := []byte("NetBridge lifecycle test")
	result := make(chan error, 1)

	go func() {
		received := make([]byte, len(payload))

		if _, err := io.ReadFull(b, received); err != nil {
			result <- err
			return
		}

		if !bytes.Equal(payload, received) {
			result <- errors.New("payload mismatch")
			return
		}

		_, err := b.Write(received)
		result <- err
	}()

	if _, err := conn.Write(payload); err != nil {
		t.Fatal(err)
	}

	received := make([]byte, len(payload))

	if _, err := io.ReadFull(conn, received); err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(payload, received) {
		t.Fatal("round-trip mismatch")
	}

	if err := <-result; err != nil {
		t.Fatal(err)
	}

	conn.Close()
	waitConnectionStopped(t, conn)
}

func TestManagedReadTimeout(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()

	options := testConnectionOptions()
	options.ReadTimeout = 100 * time.Millisecond

	conn, err := NewManagedConnection(
		context.Background(), a, options,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	_, err = conn.Read(make([]byte, 1))

	var timeout net.Error

	if !errors.As(err, &timeout) || !timeout.Timeout() {
		t.Fatalf("expected read timeout, got %v", err)
	}

	waitConnectionStopped(t, conn)
}

func TestManagedWriteTimeout(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()

	options := testConnectionOptions()
	options.WriteTimeout = 100 * time.Millisecond

	conn, err := NewManagedConnection(
		context.Background(), a, options,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	_, err = conn.Write([]byte("blocked write"))

	var timeout net.Error

	if !errors.As(err, &timeout) || !timeout.Timeout() {
		t.Fatalf("expected write timeout, got %v", err)
	}

	waitConnectionStopped(t, conn)
}

func TestManagedIdleTimeout(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()

	options := testConnectionOptions()
	options.IdleTimeout = 120 * time.Millisecond

	conn, err := NewManagedConnection(
		context.Background(), a, options,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	waitConnectionStopped(t, conn)

	if !errors.Is(conn.Cause(), ErrIdleTimeout) {
		t.Fatalf("unexpected close cause: %v", conn.Cause())
	}
}

func TestManagedActivityRefresh(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()

	options := testConnectionOptions()
	options.IdleTimeout = 500 * time.Millisecond

	conn, err := NewManagedConnection(
		context.Background(), a, options,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	result := make(chan error, 1)

	go func() {
		for i := 0; i < 8; i++ {
			time.Sleep(100 * time.Millisecond)

			if _, err := b.Write([]byte{1}); err != nil {
				result <- err
				return
			}
		}

		result <- nil
	}()

	for i := 0; i < 8; i++ {
		if _, err := io.ReadFull(
			conn, make([]byte, 1),
		); err != nil {
			t.Fatal(err)
		}
	}

	if err := <-result; err != nil {
		t.Fatal(err)
	}

	waitConnectionStopped(t, conn)

	if !errors.Is(conn.Cause(), ErrIdleTimeout) {
		t.Fatal("idle timeout did not follow activity")
	}
}

func TestManagedContextCancellation(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	conn, err := NewManagedConnection(
		ctx, a, testConnectionOptions(),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	result := make(chan error, 1)

	go func() {
		_, err := conn.Read(make([]byte, 1))
		result <- err
	}()

	cancel()

	waitConnectionStopped(t, conn)

	if !errors.Is(conn.Cause(), context.Canceled) {
		t.Fatal("incorrect cancellation cause")
	}

	select {
	case err := <-result:
		if err == nil {
			t.Fatal("blocked read was not interrupted")
		}

	case <-time.After(2 * time.Second):
		t.Fatal("blocked read leaked")
	}
}

func TestManagedConcurrentClose(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()

	conn, err := NewManagedConnection(
		context.Background(),
		a,
		testConnectionOptions(),
	)
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup

	for i := 0; i < 128; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()
			conn.Close()
		}()
	}

	wg.Wait()
	waitConnectionStopped(t, conn)

	if _, err := conn.Write([]byte{1}); !errors.Is(
		err, net.ErrClosed,
	) {
		t.Fatal("write after close accepted")
	}

	if _, err := conn.Read(make([]byte, 1)); !errors.Is(
		err, net.ErrClosed,
	) {
		t.Fatal("read after close accepted")
	}
}

func TestManagedRemoteDisconnect(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()

	conn, err := NewManagedConnection(
		context.Background(),
		a,
		testConnectionOptions(),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	b.Close()

	_, err = conn.Read(make([]byte, 1))

	if !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("expected EOF or closed pipe, got %v", err)
	}

	waitConnectionStopped(t, conn)
}

func TestManagedShutdown(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()

	conn, err := NewManagedConnection(
		context.Background(),
		a,
		testConnectionOptions(),
	)
	if err != nil {
		t.Fatal(err)
	}

	if err := conn.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}

	waitConnectionStopped(t, conn)
}

func TestManagedTCPKeepAlive(t *testing.T) {
	listener, err := net.Listen(
		"tcp", "127.0.0.1:0",
	)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	raw, err := net.Dial(
		"tcp", listener.Addr().String(),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()

	peer, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()

	conn, err := NewManagedConnection(
		context.Background(),
		raw,
		testConnectionOptions(),
	)
	if err != nil {
		t.Fatal(err)
	}

	if conn.LocalAddr() == nil || conn.RemoteAddr() == nil {
		t.Fatal("connection address unavailable")
	}

	conn.Close()
	waitConnectionStopped(t, conn)
}

func TestManagedResourceCleanup(t *testing.T) {
	for i := 0; i < 200; i++ {
		a, b := net.Pipe()

		conn, err := NewManagedConnection(
			context.Background(),
			a,
			testConnectionOptions(),
		)
		if err != nil {
			a.Close()
			b.Close()
			t.Fatal(err)
		}

		conn.Close()
		b.Close()

		waitConnectionStopped(t, conn)
	}

	t.Log("200 connection watchers stopped successfully")
}

func TestManagedInvalidInputs(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()

	if _, err := NewManagedConnection(
		nil, a, testConnectionOptions(),
	); err == nil {
		t.Fatal("nil context accepted")
	}

	if _, err := NewManagedConnection(
		context.Background(), nil,
		testConnectionOptions(),
	); err == nil {
		t.Fatal("nil connection accepted")
	}

	if _, err := NewManagedConnection(
		context.Background(), a,
		ConnectionOptions{},
	); err == nil {
		t.Fatal("invalid options accepted")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := NewManagedConnection(
		ctx, a, testConnectionOptions(),
	); err == nil {
		t.Fatal("canceled context accepted")
	}

	if err := ConfigureTCP(nil, time.Second); err == nil {
		t.Fatal("nil TCP connection accepted")
	}
}
