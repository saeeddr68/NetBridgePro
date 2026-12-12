package client

import (
	"context"
	"fmt"
	"net"
	"sync"
	"time"

	"netbridgepro/internal/forward"
	"netbridgepro/internal/pool"
	"netbridgepro/internal/protocol"
)

func (c *Client) RunForwarding(ctx context.Context) error {
	if ctx == nil {
		return fmt.Errorf("context required")
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var wg sync.WaitGroup

	for i := 0; i < pool.DefaultCapacity; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()

			backoff := MinBackoff

			for ctx.Err() == nil {
				started := time.Now()

				err := c.forwardOnce(ctx)

				if ctx.Err() != nil {
					return
				}

				if err == nil ||
					time.Since(started) >= StableConnection {
					backoff = MinBackoff
					continue
				}

				if !wait(ctx, jitter(backoff)) {
					return
				}

				backoff = nextBackoff(backoff)
			}
		}()
	}

	err := c.Run(ctx)
	cancel()
	wg.Wait()

	return err
}

func (c *Client) forwardOnce(ctx context.Context) error {
	dialer := net.Dialer{
		Timeout:   DialTimeout,
		KeepAlive: 30 * time.Second,
	}

	raw, err := dialer.DialContext(ctx, "tcp", c.remote)
	if err != nil {
		return err
	}
	defer raw.Close()

	stop := context.AfterFunc(ctx, func() {
		raw.Close()
	})
	defer stop()

	authenticated, err := c.endpoint.Establish(ctx, raw)
	if err != nil {
		return err
	}

	conn := authenticated.Conn

	if err := conn.SetDeadline(
		time.Now().Add(60 * time.Second),
	); err != nil {
		return err
	}

	err = protocol.WriteFrame(conn, protocol.Frame{
		Type:     protocol.TypeOpen,
		StreamID: 1,
		Payload:  []byte("worker-v1"),
	})
	if err != nil {
		return err
	}

	request, err := protocol.ReadFrame(conn)
	if err != nil {
		return err
	}

	if request.Type != protocol.TypeOpen ||
		request.StreamID != 1 ||
		len(request.Payload) == 0 ||
		len(request.Payload) > 64 {
		return fmt.Errorf("invalid forwarding request")
	}

	target, ok := c.targets[string(request.Payload)]
	if !ok {
		return fmt.Errorf("unknown mapping")
	}

	local, err := dialer.DialContext(ctx, "tcp", target)
	if err != nil {
		_ = protocol.WriteFrame(conn, protocol.Frame{
			Type:     protocol.TypeError,
			StreamID: 1,
		})
		return err
	}
	defer local.Close()

	err = protocol.WriteFrame(conn, protocol.Frame{
		Type:     protocol.TypeOpen,
		StreamID: 1,
	})
	if err != nil {
		return err
	}

	if err := conn.SetDeadline(time.Time{}); err != nil {
		return err
	}

	return forward.Relay(ctx, local, conn, 1)
}
