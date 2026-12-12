package main

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"sync"
	"time"
)

type controlDuplexFrame struct {
	Kind     string                    `json:"kind"`
	Call     string                    `json:"call"`
	Request  *controlTransportRequest  `json:"request,omitempty"`
	Response *controlTransportResponse `json:"response,omitempty"`
}

type controlDuplex struct {
	conn      *tls.Conn
	handler   controlTransportHandler
	ctx       context.Context
	cancel    context.CancelFunc
	writeMu   sync.Mutex
	mu        sync.Mutex
	pending   map[string]chan controlTransportResponse
	inbound   chan struct{}
	closeOnce sync.Once
}

func newControlDuplex(
	ctx context.Context,
	raw net.Conn,
	cfg *tls.Config,
	server bool,
	handler controlTransportHandler,
) (*controlDuplex, error) {
	if raw == nil || cfg == nil || handler == nil {
		return nil, errors.New("invalid duplex settings")
	}

	var conn *tls.Conn
	if server {
		conn = tls.Server(raw, cfg)
	} else {
		conn = tls.Client(raw, cfg)
	}

	handshake, cancel := context.WithTimeout(
		ctx, controlTransportTimeout,
	)
	defer cancel()

	if err := conn.HandshakeContext(handshake); err != nil {
		raw.Close()
		return nil, err
	}

	state := conn.ConnectionState()

	if state.Version != tls.VersionTLS13 ||
		state.NegotiatedProtocol != controlTransportALPN ||
		len(state.VerifiedChains) == 0 {
		raw.Close()
		return nil, errors.New("unverified duplex session")
	}

	lifetime, stop := context.WithCancel(ctx)

	d := &controlDuplex{
		conn:    conn,
		handler: handler,
		ctx:     lifetime,
		cancel:  stop,
		pending: make(map[string]chan controlTransportResponse),
		inbound: make(chan struct{}, 1),
	}

	go d.readLoop()
	go d.heartbeatLoop()

	go func() {
		<-lifetime.Done()
		d.Close()
	}()

	return d, nil
}

func (d *controlDuplex) Close() {
	d.closeOnce.Do(func() {
		d.cancel()
		d.conn.NetConn().Close()
	})
}

func (d *controlDuplex) send(frame controlDuplexFrame) error {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	if err := d.ctx.Err(); err != nil {
		return err
	}

	if err := d.conn.SetWriteDeadline(
		time.Now().Add(controlTransportTimeout),
	); err != nil {
		d.Close()
		return err
	}

	if err := controlTransportWrite(d.conn, frame); err != nil {
		d.Close()
		return err
	}

	return nil
}

func (d *controlDuplex) readLoop() {
	defer d.Close()

	for {
		if err := d.conn.SetReadDeadline(
			time.Now().Add(controlHeartbeatTimeout),
		); err != nil {
			return
		}

		var frame controlDuplexFrame

		if err := controlTransportRead(d.conn, &frame); err != nil {
			return
		}

		if !controlJournalIDPattern.MatchString(frame.Call) {
			return
		}

		switch frame.Kind {
		case "heartbeat":
			if frame.Request != nil || frame.Response != nil {
				return
			}
			continue

		case "response":
			if frame.Response == nil || frame.Request != nil {
				return
			}

			d.mu.Lock()
			ch := d.pending[frame.Call]
			d.mu.Unlock()

			if ch == nil {
				return
			}

			select {
			case ch <- *frame.Response:
			default:
				return
			}

		case "request":
			if frame.Request == nil || frame.Response != nil {
				return
			}

			select {
			case d.inbound <- struct{}{}:
				go d.handle(frame)
			default:
				return
			}

		default:
			return
		}
	}
}

func (d *controlDuplex) handle(frame controlDuplexFrame) {
	released := false
	releaseInbound := func() {
		if !released {
			<-d.inbound
			released = true
		}
	}
	defer releaseInbound()

	ctx, cancel := context.WithTimeout(
		d.ctx, portProxyTimeout(frame.Request.Action),
	)
	defer cancel()

	req := *frame.Request

	response := controlTransportResponse{
		Version: 1,
		ID:      req.ID,
	}

	if err := controlTransportValidate(req); err != nil {
		response.Error = "invalid control request"
	} else if err := d.handler(controlResponseContext(ctx, &response), req); err != nil {
		response.Data = nil
		response.Error = "control operation failed"
	} else {
		response.OK = true
	}

	releaseInbound()
	_ = d.send(controlDuplexFrame{
		Kind:     "response",
		Call:     frame.Call,
		Response: &response,
	})
}

func (d *controlDuplex) Call(
	ctx context.Context,
	req controlTransportRequest,
) error {
	if err := controlTransportValidate(req); err != nil {
		return err
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	id, err := controlNewID()
	if err != nil {
		return err
	}

	response := make(chan controlTransportResponse, 1)

	d.mu.Lock()

	if len(d.pending) != 0 {
		d.mu.Unlock()
		return errors.New("control call already pending")
	}

	d.pending[id] = response
	d.mu.Unlock()

	defer func() {
		d.mu.Lock()
		delete(d.pending, id)
		d.mu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(
		ctx, portProxyTimeout(req.Action),
	)
	defer cancel()

	if err := d.send(controlDuplexFrame{
		Kind:    "request",
		Call:    id,
		Request: &req,
	}); err != nil {
		return err
	}

	select {
	case <-ctx.Done():
		d.Close()
		return ctx.Err()

	case <-d.ctx.Done():
		return errors.New("control session disconnected")

	case result := <-response:
		if result.Version != 1 || result.ID != req.ID {
			d.Close()
			return errors.New("control response mismatch")
		}

		if !result.OK {
			return errors.New("remote control operation rejected")
		}

		return controlAcceptResponseData(ctx, result.Data)
	}
}
