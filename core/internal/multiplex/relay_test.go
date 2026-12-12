package multiplex

import (
	"bytes"
	"context"
	"io"
	"net"
	"testing"
	"time"
)

func relayTCPPair(t *testing.T) (
	*net.TCPConn, *net.TCPConn,
) {
	t.Helper()

	listener, err := net.Listen(
		"tcp", "127.0.0.1:0",
	)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	client, err := net.Dial(
		"tcp", listener.Addr().String(),
	)
	if err != nil {
		t.Fatal(err)
	}

	server, err := listener.Accept()
	if err != nil {
		client.Close()
		t.Fatal(err)
	}

	return client.(*net.TCPConn),
		server.(*net.TCPConn)
}

func TestRelayTCPBidirectional(t *testing.T) {
	ctx, cancel := context.WithTimeout(
		context.Background(), 10*time.Second,
	)
	defer cancel()

	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()

	a, err := NewSession(ctx, 128, true)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	b, err := NewSession(ctx, 128, false)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	sa, err := a.Allocate()
	if err != nil {
		t.Fatal(err)
	}

	sb, err := b.Register(sa.ID())
	if err != nil {
		t.Fatal(err)
	}

	if err := sa.Activate(); err != nil {
		t.Fatal(err)
	}

	if err := sb.Activate(); err != nil {
		t.Fatal(err)
	}

	wa, err := NewFrameWriter(left)
	if err != nil {
		t.Fatal(err)
	}

	wb, err := NewFrameWriter(right)
	if err != nil {
		t.Fatal(err)
	}

	user, localA := relayTCPPair(t)
	defer user.Close()
	defer localA.Close()

	target, localB := relayTCPPair(t)
	defer target.Close()
	defer localB.Close()

	deadline := time.Now().Add(8 * time.Second)

	user.SetDeadline(deadline)
	target.SetDeadline(deadline)

	opener, err := NewOpener(a, wa)
	if err != nil {
		t.Fatal(err)
	}

	acceptor, err := NewAcceptor(
		b, wb,
		map[string]string{
			"tcp-main": "127.0.0.1:9090",
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	routerA, err := NewRouter(a, wa, opener, nil)
	if err != nil {
		t.Fatal(err)
	}

	routerB, err := NewRouter(b, wb, nil, acceptor)
	if err != nil {
		t.Fatal(err)
	}

	go func() {
		defer a.Close()
		_ = ReadFrames(ctx, left, routerA.Handle)
	}()

	go func() {
		defer b.Close()
		_ = ReadFrames(ctx, right, routerB.Handle)
	}()

	results := make(chan error, 2)

	go func() {
		results <- RelayTCP(a, sa, wa, localA)
	}()

	go func() {
		results <- RelayTCP(b, sb, wb, localB)
	}()

	upload := bytes.Repeat(
		[]byte("netbridge-upload-"), 65536,
	)

	download := bytes.Repeat(
		[]byte("netbridge-download-"), 65536,
	)

	sent := make(chan error, 2)

	go func() {
		_, err := io.Copy(
			user, bytes.NewReader(upload),
		)
		if err == nil {
			err = user.CloseWrite()
		}
		sent <- err
	}()

	go func() {
		_, err := io.Copy(
			target, bytes.NewReader(download),
		)
		if err == nil {
			err = target.CloseWrite()
		}
		sent <- err
	}()

	type received struct {
		data []byte
		err  error
	}

	fromUser := make(chan received, 1)
	fromTarget := make(chan received, 1)

	go func() {
		data, err := io.ReadAll(target)
		fromUser <- received{data, err}
	}()

	go func() {
		data, err := io.ReadAll(user)
		fromTarget <- received{data, err}
	}()

	for i := 0; i < 2; i++ {
		if err := <-sent; err != nil {
			t.Fatal(err)
		}
	}

	u := <-fromUser
	d := <-fromTarget

	if u.err != nil || !bytes.Equal(u.data, upload) {
		t.Fatalf("upload mismatch: got=%d want=%d err=%v", len(u.data), len(upload), u.err)
	}

	if d.err != nil || !bytes.Equal(d.data, download) {
		t.Fatalf("download mismatch: got=%d want=%d err=%v", len(d.data), len(download), d.err)
	}

	for i := 0; i < 2; i++ {
		select {
		case err := <-results:
			if err != nil {
				t.Fatal(err)
			}

		case <-ctx.Done():
			t.Fatal("relay shutdown timed out")
		}
	}

	if a.Count() != 0 || b.Count() != 0 {
		t.Fatal("stream resources retained")
	}

	t.Logf(
		"Verified upload=%d download=%d bytes",
		len(upload), len(download),
	)
}
