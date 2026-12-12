package trafficstats

import (
	"context"
	"errors"
	"fmt"
	"net"
	"syscall"
	"testing"
)

func TestPolishErrorClassification(t *testing.T) {
	cases := []struct {
		err  error
		want ErrorClass
	}{
		{syscall.ECONNRESET, ErrorReset},
		{syscall.EPIPE, ErrorReset},
		{context.DeadlineExceeded, ErrorTimeout},
		{context.Canceled, ErrorCancelled},
		{net.ErrClosed, ErrorClosed},
		{errors.New("unknown"), ErrorOther},
	}

	var c Counters

	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()

	for _, tc := range cases {
		wrapped := fmt.Errorf("relay: %w", tc.err)

		if ClassifyError(wrapped) != tc.want {
			t.Fatal("incorrect classification")
		}

		err := c.Track(left, func(net.Conn) error {
			return wrapped
		})

		if !errors.Is(err, tc.err) {
			t.Fatal("original error lost")
		}
	}

	s := c.Snapshot()

	if s.FailedStreams != 6 ||
		s.ErrorReset != 2 ||
		s.ErrorTimeout != 1 ||
		s.ErrorCancelled != 1 ||
		s.ErrorClosed != 1 ||
		s.ErrorOther != 1 ||
		s.ActiveStreams != 0 {
		t.Fatalf("incorrect counters: %+v", s)
	}
}
