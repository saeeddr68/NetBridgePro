package trafficstats

import (
	"net"
	"sync/atomic"
)

type Counters struct {
	sent         atomic.Uint64
	received     atomic.Uint64
	active       atomic.Uint64
	started      atomic.Uint64
	completed    atomic.Uint64
	failed       atomic.Uint64
	errorClasses [errorClassCount]atomic.Uint64
}

type Snapshot struct {
	SentBytes        uint64
	ReceivedBytes    uint64
	ActiveStreams    uint64
	StartedStreams   uint64
	CompletedStreams uint64
	FailedStreams    uint64
	ErrorReset       uint64
	ErrorTimeout     uint64
	ErrorCancelled   uint64
	ErrorClosed      uint64
	ErrorOther       uint64
}

func (c *Counters) Snapshot() Snapshot {
	return Snapshot{
		SentBytes:        c.sent.Load(),
		ReceivedBytes:    c.received.Load(),
		ActiveStreams:    c.active.Load(),
		StartedStreams:   c.started.Load(),
		CompletedStreams: c.completed.Load(),
		FailedStreams:    c.failed.Load(),
		ErrorReset:       c.errorClasses[ErrorReset].Load(),
		ErrorTimeout:     c.errorClasses[ErrorTimeout].Load(),
		ErrorCancelled:   c.errorClasses[ErrorCancelled].Load(),
		ErrorClosed:      c.errorClasses[ErrorClosed].Load(),
		ErrorOther:       c.errorClasses[ErrorOther].Load(),
	}
}

type countedConn struct {
	net.Conn
	counters *Counters
}

func (c *countedConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)

	if n > 0 {
		c.counters.sent.Add(uint64(n))
	}

	return n, err
}

func (c *countedConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)

	if n > 0 {
		c.counters.received.Add(uint64(n))
	}

	return n, err
}

type countedHalfCloseConn struct {
	*countedConn
	half interface {
		CloseWrite() error
	}
}

func (c *countedHalfCloseConn) CloseWrite() error {
	return c.half.CloseWrite()
}

func (c *Counters) Wrap(conn net.Conn) net.Conn {
	wrapped := &countedConn{
		Conn:     conn,
		counters: c,
	}

	if half, ok := conn.(interface {
		CloseWrite() error
	}); ok {
		return &countedHalfCloseConn{
			countedConn: wrapped,
			half:        half,
		}
	}

	return wrapped
}

func (c *Counters) Track(
	conn net.Conn,
	relay func(net.Conn) error,
) (err error) {
	c.started.Add(1)
	c.active.Add(1)

	success := false

	defer func() {
		if success {
			c.completed.Add(1)
		} else {
			c.failed.Add(1)
			c.errorClasses[ClassifyError(err)].Add(1)
		}

		c.active.Add(^uint64(0))
	}()

	err = relay(c.Wrap(conn))
	success = err == nil

	return err
}
