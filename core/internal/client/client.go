package client

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	randv2 "math/rand/v2"
	"net"
	"sync/atomic"
	"time"

	"netbridgepro/internal/mvpconfig"
	"netbridgepro/internal/protocol"
	"netbridgepro/internal/session"
)

const (
	HeartbeatInterval = 15 * time.Second
	HeartbeatTimeout  = 10 * time.Second
	DialTimeout       = 10 * time.Second
	MinBackoff        = time.Second
	MaxBackoff        = 30 * time.Second
	StableConnection  = 60 * time.Second
)

type Client struct {
	endpoint    *session.Endpoint
	targets     map[string]string
	remote      string
	running     atomic.Bool
	connected   atomic.Bool
	attempts    atomic.Uint64
	established atomic.Uint64
}

type Status struct {
	Connected   bool
	Attempts    uint64
	Established uint64
}

func New(c *mvpconfig.Config) (*Client, error) {
	if c == nil || c.Role != "client" {
		return nil, fmt.Errorf("client configuration required")
	}

	endpoint, err := session.NewEndpoint(c)
	if err != nil {
		return nil, err
	}

	targets := make(map[string]string)
	for _, m := range c.Mappings {
		if m.Protocol != "tcp" {
			return nil, fmt.Errorf("UDP forwarding not implemented")
		}
		targets[m.Name] = m.Target
	}
	return &Client{
		targets:  targets,
		endpoint: endpoint,
		remote:   c.Remote,
	}, nil
}

func (c *Client) Status() Status {
	return Status{
		Connected:   c.connected.Load(),
		Attempts:    c.attempts.Load(),
		Established: c.established.Load(),
	}
}

func nextBackoff(current time.Duration) time.Duration {
	if current < MinBackoff {
		return MinBackoff
	}

	if current >= MaxBackoff/2 {
		return MaxBackoff
	}

	return current * 2
}

func jitter(delay time.Duration) time.Duration {
	if delay <= 0 {
		return 0
	}

	half := delay / 2

	return half + time.Duration(
		randv2.Int64N(int64(delay-half)+1),
	)
}

func wait(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (c *Client) Run(ctx context.Context) error {
	if ctx == nil {
		return fmt.Errorf("context required")
	}

	if !c.running.CompareAndSwap(false, true) {
		return fmt.Errorf("client already running")
	}

	defer c.running.Store(false)
	defer c.connected.Store(false)

	backoff := MinBackoff

	for ctx.Err() == nil {
		c.attempts.Add(1)

		duration, _ := c.connectOnce(ctx)

		if ctx.Err() != nil {
			return nil
		}

		if duration >= StableConnection {
			backoff = MinBackoff
		}

		if !wait(ctx, jitter(backoff)) {
			return nil
		}

		backoff = nextBackoff(backoff)
	}

	return nil
}

func (c *Client) connectOnce(
	ctx context.Context,
) (time.Duration, error) {
	dialer := net.Dialer{
		Timeout:   DialTimeout,
		KeepAlive: 30 * time.Second,
	}

	raw, err := dialer.DialContext(ctx, "tcp", c.remote)
	if err != nil {
		return 0, err
	}

	defer raw.Close()

	stop := context.AfterFunc(ctx, func() {
		raw.Close()
	})
	defer stop()

	authenticated, err := c.endpoint.Establish(ctx, raw)
	if err != nil {
		return 0, err
	}

	started := time.Now()

	c.connected.Store(true)
	c.established.Add(1)

	defer c.connected.Store(false)

	err = heartbeatLoop(
		ctx,
		authenticated.Conn,
		HeartbeatInterval,
		HeartbeatTimeout,
	)

	return time.Since(started), err
}

func heartbeat(
	conn net.Conn,
	timeout time.Duration,
) error {
	payload := make([]byte, 16)

	if _, err := rand.Read(payload); err != nil {
		return err
	}

	if err := conn.SetDeadline(
		time.Now().Add(timeout),
	); err != nil {
		return err
	}

	if err := protocol.WriteFrame(
		conn,
		protocol.Frame{
			Type:    protocol.TypePing,
			Payload: payload,
		},
	); err != nil {
		return err
	}

	frame, err := protocol.ReadFrame(conn)
	if err != nil {
		return err
	}

	if frame.Type != protocol.TypePong ||
		!bytes.Equal(frame.Payload, payload) {
		return fmt.Errorf("invalid heartbeat response")
	}

	return conn.SetDeadline(time.Time{})
}

func heartbeatLoop(
	ctx context.Context,
	conn net.Conn,
	interval time.Duration,
	timeout time.Duration,
) error {
	if interval <= 0 || timeout <= 0 {
		return fmt.Errorf("invalid heartbeat timing")
	}

	for ctx.Err() == nil {
		if err := heartbeat(conn, timeout); err != nil {
			return err
		}

		if !wait(ctx, interval) {
			return nil
		}
	}

	return nil
}
