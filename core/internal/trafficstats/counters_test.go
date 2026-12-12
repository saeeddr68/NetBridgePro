package trafficstats

import (
	"bytes"
	"errors"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

func TestTrafficExactBytes(t *testing.T) {
	var counters Counters

	local, peer := net.Pipe()
	defer local.Close()
	defer peer.Close()

	local.SetDeadline(time.Now().Add(5 * time.Second))
	peer.SetDeadline(time.Now().Add(5 * time.Second))

	done := make(chan error, 1)

	go func() {
		done <- counters.Track(local, func(c net.Conn) error {
			buf := make([]byte, 5)

			if _, err := io.ReadFull(c, buf); err != nil {
				return err
			}

			if !bytes.Equal(buf, []byte("hello")) {
				return errors.New("payload mismatch")
			}

			_, err := c.Write([]byte("response"))
			return err
		})
	}()

	if _, err := peer.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}

	response := make([]byte, 8)

	if _, err := io.ReadFull(peer, response); err != nil {
		t.Fatal(err)
	}

	if err := <-done; err != nil {
		t.Fatal(err)
	}

	s := counters.Snapshot()

	if s.SentBytes != 5 ||
		s.ReceivedBytes != 8 ||
		s.ActiveStreams != 0 ||
		s.StartedStreams != 1 ||
		s.CompletedStreams != 1 ||
		s.FailedStreams != 0 {
		t.Fatalf("incorrect counters: %+v", s)
	}
}

func TestTrafficConcurrentStreams(t *testing.T) {
	var counters Counters
	var workers sync.WaitGroup

	const count = 128

	started := make(chan struct{}, count)
	release := make(chan struct{})

	for i := 0; i < count; i++ {
		workers.Add(1)

		go func() {
			defer workers.Done()

			local, peer := net.Pipe()
			defer local.Close()
			defer peer.Close()

			_ = counters.Track(local, func(net.Conn) error {
				started <- struct{}{}
				<-release
				return nil
			})
		}()
	}

	for i := 0; i < count; i++ {
		<-started
	}

	active := counters.Snapshot().ActiveStreams

	close(release)
	workers.Wait()

	if active != count {
		t.Fatalf("active streams: %d", active)
	}

	s := counters.Snapshot()

	if s.ActiveStreams != 0 ||
		s.StartedStreams != count ||
		s.CompletedStreams != count {
		t.Fatalf("incorrect lifecycle: %+v", s)
	}
}

func TestTrafficFailure(t *testing.T) {
	var counters Counters

	local, peer := net.Pipe()
	defer local.Close()
	defer peer.Close()

	expected := errors.New("relay failure")

	err := counters.Track(local, func(net.Conn) error {
		return expected
	})

	if !errors.Is(err, expected) {
		t.Fatal("relay error lost")
	}

	s := counters.Snapshot()

	if s.FailedStreams != 1 ||
		s.ActiveStreams != 0 ||
		s.CompletedStreams != 0 {
		t.Fatalf("incorrect failure counters: %+v", s)
	}
}

func TestTrafficHalfClose(t *testing.T) {
	var counters Counters

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	local, err := net.DialTimeout(
		"tcp", listener.Addr().String(), time.Second,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer local.Close()

	peer, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()

	peer.SetReadDeadline(time.Now().Add(time.Second))

	wrapped := counters.Wrap(local)

	half, ok := wrapped.(interface {
		CloseWrite() error
	})

	if !ok {
		t.Fatal("TCP half-close capability lost")
	}

	if err := half.CloseWrite(); err != nil {
		t.Fatal(err)
	}

	var b [1]byte

	if n, err := peer.Read(b[:]); n != 0 || err != io.EOF {
		t.Fatalf("half-close failed: %d %v", n, err)
	}
}

func TestTrafficUnsupportedHalfClose(t *testing.T) {
	var counters Counters

	local, peer := net.Pipe()
	defer local.Close()
	defer peer.Close()

	if _, ok := counters.Wrap(local).(interface {
		CloseWrite() error
	}); ok {
		t.Fatal("unsupported capability exposed")
	}
}
