package trafficstats

import (
	"context"
	"errors"
	"io"
	"net"
	"syscall"
)

type ErrorClass uint8

const (
	ErrorReset ErrorClass = iota
	ErrorTimeout
	ErrorCancelled
	ErrorClosed
	ErrorOther
	errorClassCount
)

func ClassifyError(err error) ErrorClass {
	switch {
	case errors.Is(err, context.Canceled):
		return ErrorCancelled
	case errors.Is(err, context.DeadlineExceeded):
		return ErrorTimeout
	case errors.Is(err, syscall.ECONNRESET),
		errors.Is(err, syscall.EPIPE),
		errors.Is(err, syscall.ECONNABORTED):
		return ErrorReset
	case errors.Is(err, net.ErrClosed),
		errors.Is(err, io.EOF),
		errors.Is(err, io.ErrClosedPipe):
		return ErrorClosed
	}

	var timeout net.Error

	if errors.As(err, &timeout) && timeout.Timeout() {
		return ErrorTimeout
	}

	return ErrorOther
}
