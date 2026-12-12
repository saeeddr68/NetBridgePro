package forward

import (
	"bytes"
	"context"
	"crypto/rand"
	"io"
	"net"
	"testing"
	"time"

	"netbridgepro/internal/protocol"
)

func tcpPair(t *testing.T) (*net.TCPConn, *net.TCPConn) {
	t.Helper()

	listener, err := net.ListenTCP(
		"tcp",
		&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)},
	)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	a, err := net.DialTCP(
		"tcp", nil, listener.Addr().(*net.TCPAddr),
	)
	if err != nil {
		t.Fatal(err)
	}

	listener.SetDeadline(time.Now().Add(3 * time.Second))

	b, err := listener.AcceptTCP()
	if err != nil {
		a.Close()
		t.Fatal(err)
	}

	t.Cleanup(func() {
		a.Close()
		b.Close()
	})

	return a, b
}

func TestBidirectionalTransfer(t *testing.T) {
	user, left := tcpPair(t)
	right, target := tcpPair(t)
	tunnelA, tunnelB := tcpPair(t)

	ctx, cancel := context.WithTimeout(
		context.Background(), 10*time.Second,
	)
	defer cancel()

	done := make(chan error, 2)

	go func() {
		done <- Relay(ctx, left, tunnelA, 1)
	}()

	go func() {
		done <- Relay(ctx, right, tunnelB, 1)
	}()

	request := make([]byte, 1024*1024)
	response := make([]byte, 1024*1024)

	if _, err := rand.Read(request); err != nil {
		t.Fatal(err)
	}

	if _, err := rand.Read(response); err != nil {
		t.Fatal(err)
	}

	user.SetDeadline(time.Now().Add(8 * time.Second))
	target.SetDeadline(time.Now().Add(8 * time.Second))

	writes := make(chan error, 2)

	go func() {
		err := writeAll(user, request)
		if err == nil {
			err = user.CloseWrite()
		}
		writes <- err
	}()

	go func() {
		err := writeAll(target, response)
		if err == nil {
			err = target.CloseWrite()
		}
		writes <- err
	}()

	gotResponse, err := io.ReadAll(user)
	if err != nil {
		t.Fatal(err)
	}

	gotRequest, err := io.ReadAll(target)
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(request, gotRequest) {
		t.Fatal("request data corrupted")
	}

	if !bytes.Equal(response, gotResponse) {
		t.Fatal("response data corrupted")
	}

	for i := 0; i < 2; i++ {
		if err := <-writes; err != nil {
			t.Fatal(err)
		}
	}

	for i := 0; i < 2; i++ {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal("relay did not finish")
		}
	}
}

func TestHalfClose(t *testing.T) {
	user, left := tcpPair(t)
	right, target := tcpPair(t)
	a, b := tcpPair(t)

	ctx, cancel := context.WithTimeout(
		context.Background(), 5*time.Second,
	)
	defer cancel()

	done := make(chan error, 2)

	go func() {
		done <- Relay(ctx, left, a, 1)
	}()

	go func() {
		done <- Relay(ctx, right, b, 1)
	}()

	user.SetDeadline(time.Now().Add(4 * time.Second))
	target.SetDeadline(time.Now().Add(4 * time.Second))

	if err := writeAll(user, []byte("request")); err != nil {
		t.Fatal(err)
	}

	if err := user.CloseWrite(); err != nil {
		t.Fatal(err)
	}

	request, err := io.ReadAll(target)

	if err != nil || string(request) != "request" {
		t.Fatalf("request failed: %v", err)
	}

	if err := writeAll(target, []byte("response")); err != nil {
		t.Fatal(err)
	}

	if err := target.CloseWrite(); err != nil {
		t.Fatal(err)
	}

	response, err := io.ReadAll(user)

	if err != nil || string(response) != "response" {
		t.Fatalf("half-close response failed: %v", err)
	}

	for i := 0; i < 2; i++ {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal("relay shutdown timed out")
		}
	}
}

func TestInvalidFrame(t *testing.T) {
	frames := []protocol.Frame{
		{
			Type:     protocol.TypeData,
			StreamID: 2,
			Payload:  []byte("wrong stream"),
		},
		{
			Type:     protocol.TypeClose,
			StreamID: 1,
			Payload:  []byte("invalid close"),
		},
		{
			Type: protocol.TypePing,
		},
		{
			Type:     protocol.TypeData,
			StreamID: 1,
		},
	}

	for _, frame := range frames {
		user, local := tcpPair(t)
		a, b := tcpPair(t)

		ctx, cancel := context.WithTimeout(
			context.Background(), 3*time.Second,
		)

		done := make(chan error, 1)

		go func() {
			done <- Relay(ctx, local, a, 1)
		}()

		b.SetWriteDeadline(time.Now().Add(time.Second))

		if err := protocol.WriteFrame(b, frame); err != nil {
			cancel()
			t.Fatal(err)
		}

		select {
		case err := <-done:
			if err == nil {
				cancel()
				t.Fatal("invalid frame accepted")
			}
		case <-ctx.Done():
			cancel()
			t.Fatal("invalid frame not rejected")
		}

		cancel()
		user.Close()
		b.Close()
	}
}

func TestCancellation(t *testing.T) {
	_, local := tcpPair(t)
	a, _ := tcpPair(t)

	ctx, cancel := context.WithCancel(
		context.Background(),
	)

	done := make(chan error, 1)

	go func() {
		done <- Relay(ctx, local, a, 1)
	}()

	cancel()

	select {
	case err := <-done:
		if err != context.Canceled {
			t.Fatalf("unexpected error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("relay remained blocked")
	}
}

func TestInvalidParameters(t *testing.T) {
	if err := Relay(nil, nil, nil, 0); err == nil {
		t.Fatal("invalid parameters accepted")
	}

	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()

	if err := Relay(
		context.Background(), a, b, 1,
	); err == nil {
		t.Fatal("connection without half-close accepted")
	}
}
