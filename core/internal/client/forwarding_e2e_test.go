package client

import (
	"bytes"
	"context"
	"io"
	"net"
	"testing"
	"time"

	"netbridgepro/internal/server"
)

func freeAddress(t *testing.T) string {
	t.Helper()

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	addr := l.Addr().String()
	l.Close()

	return addr
}

func TestForwardingEndToEnd(t *testing.T) {
	sc, cc := testConfigs(t)

	target, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()

	go func() {
		for {
			conn, err := target.Accept()
			if err != nil {
				return
			}

			go func(c net.Conn) {
				defer c.Close()
				c.SetDeadline(time.Now().Add(10 * time.Second))
				data, err := io.ReadAll(c)
				if err == nil {
					c.Write(data)
				}
			}(conn)
		}
	}()

	sc.Listen = freeAddress(t)
	sc.Mappings[0].Listen = freeAddress(t)
	sc.Mappings[0].Target = target.Addr().String()

	cc.Remote = sc.Listen
	cc.Mappings[0].Target = target.Addr().String()

	s, err := server.New(&sc)
	if err != nil {
		t.Fatal(err)
	}

	c, err := New(&cc)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(
		context.Background(), 30*time.Second,
	)
	defer cancel()

	serverDone := make(chan error, 1)
	clientDone := make(chan error, 1)

	go func() {
		serverDone <- s.Run(ctx)
	}()

	go func() {
		clientDone <- c.RunForwarding(ctx)
	}()

	deadline := time.Now().Add(15 * time.Second)

	for {
		_, sessions := s.Counts()

		if sessions >= 9 && c.Status().Connected {
			break
		}

		if time.Now().After(deadline) {
			t.Fatalf("workers not ready: %d sessions", sessions)
		}

		time.Sleep(100 * time.Millisecond)
	}

	t.Log("Authenticated reverse connections ready")

	for i := 0; i < 10; i++ {
		conn, err := net.DialTimeout(
			"tcp", sc.Mappings[0].Listen, 5*time.Second,
		)
		if err != nil {
			t.Fatal(err)
		}

		conn.SetDeadline(time.Now().Add(12 * time.Second))

		payload := bytes.Repeat(
			[]byte("NetBridge-Pro-E2E-"),
			16384,
		)

		_, err = io.Copy(conn, bytes.NewReader(payload))
		if err != nil {
			conn.Close()
			t.Fatal(err)
		}

		if err := conn.(*net.TCPConn).CloseWrite(); err != nil {
			conn.Close()
			t.Fatal(err)
		}

		response, err := io.ReadAll(conn)
		conn.Close()

		if err != nil {
			t.Fatal(err)
		}

		if !bytes.Equal(payload, response) {
			t.Fatal("forwarded data mismatch")
		}

		t.Logf(
			"Transfer %d/10: %d bytes verified",
			i+1, len(response),
		)
	}

	cancel()

	select {
	case err := <-clientDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("client shutdown timeout")
	}

	select {
	case err := <-serverDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("server shutdown timeout")
	}

	t.Log("END-TO-END ENCRYPTED TCP FORWARDING PASSED")
}
