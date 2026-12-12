package multiplex

import (
	"context"
	"errors"
	"net"
	"strconv"
	"time"

	"netbridgepro/internal/protocol"
)

const TargetDialTimeout = 5 * time.Second

var ErrControlQueueFull = errors.New("control queue full")

type AcceptedStream struct {
	Stream *Stream
	Conn   net.Conn
}

type Acceptor struct {
	session *Session
	writer  *FrameWriter
	targets map[string]string
	ready   chan AcceptedStream
	rejects chan protocol.Frame
	slots   chan struct{}
}

func NewAcceptor(
	session *Session,
	writer *FrameWriter,
	targets map[string]string,
) (*Acceptor, error) {
	if session == nil || writer == nil {
		return nil, errors.New("invalid acceptor parameters")
	}

	if session.initiator {
		return nil, ErrSessionRole
	}

	if len(targets) == 0 || len(targets) > 256 {
		return nil, ErrInvalidMapping
	}

	allowed := make(map[string]string, len(targets))

	for name, target := range targets {
		if !validMapping(name) {
			return nil, ErrInvalidMapping
		}

		host, port, err := net.SplitHostPort(target)
		if err != nil {
			return nil, err
		}

		ip := net.ParseIP(host)
		number, err := strconv.Atoi(port)

		if ip == nil || !ip.IsLoopback() ||
			err != nil || number < 1 ||
			number > 65535 {
			return nil, errors.New("invalid local target")
		}

		allowed[name] = target
	}

	a := &Acceptor{
		session: session,
		writer:  writer,
		targets: allowed,
		ready:   make(chan AcceptedStream),
		rejects: make(chan protocol.Frame, 128),
		slots:   make(chan struct{}, MaxStreamsPerSession),
	}

	go a.rejectLoop()

	return a, nil
}

func (a *Acceptor) Ready() <-chan AcceptedStream {
	return a.ready
}

func (a *Acceptor) failTransport() {
	a.session.Close()
	_ = a.writer.Close()
}

func (a *Acceptor) rejectLoop() {
	for {
		select {
		case <-a.session.Done():
			return

		case frame := <-a.rejects:
			if err := a.writer.Write(frame); err != nil {
				a.failTransport()
				return
			}
		}
	}
}

func (a *Acceptor) reject(id uint32) error {
	frame, err := ResetFrame(id)
	if err != nil {
		return err
	}

	select {
	case <-a.session.Done():
		return ErrSessionClosed

	case a.rejects <- frame:
		return nil

	default:
		return ErrControlQueueFull
	}
}

// Handle never performs a target dial or network write.
func (a *Acceptor) Handle(
	frame protocol.Frame,
) (bool, error) {
	if frame.Type != protocol.TypeOpen {
		return false, nil
	}

	mapping, err := ParseOpenRequest(frame)
	if err != nil {
		return true, err
	}

	stream, err := a.session.Register(frame.StreamID)
	if err != nil {
		if errors.Is(err, ErrStreamLimit) {
			return true, a.reject(frame.StreamID)
		}

		return true, err
	}

	target, ok := a.targets[mapping]
	if !ok {
		a.session.Remove(stream.ID())
		return true, a.reject(stream.ID())
	}

	select {
	case a.slots <- struct{}{}:
		go a.connect(stream, target)
		return true, nil

	default:
		a.session.Remove(stream.ID())
		return true, a.reject(stream.ID())
	}
}

func (a *Acceptor) connect(
	stream *Stream,
	target string,
) {
	defer func() { <-a.slots }()

	ctx, cancel := context.WithTimeout(
		stream.ctx, TargetDialTimeout,
	)
	defer cancel()

	dialer := net.Dialer{
		Timeout:   TargetDialTimeout,
		KeepAlive: 30 * time.Second,
	}

	conn, err := dialer.DialContext(ctx, "tcp", target)
	if err != nil {
		cancelled := stream.ctx.Err() != nil
		a.session.Remove(stream.ID())

		if !cancelled {
			if err := a.reject(stream.ID()); err != nil {
				a.failTransport()
			}
		}
		return
	}

	handedOff := false

	defer func() {
		if !handedOff {
			conn.Close()
			a.session.Remove(stream.ID())
		}
	}()

	if err := stream.Activate(); err != nil {
		return
	}

	ack, _ := OpenAcknowledgement(stream.ID())

	if err := a.writer.Write(ack); err != nil {
		a.failTransport()
		return
	}

	select {
	case <-stream.Done():
		return

	case <-a.session.Done():
		return

	case a.ready <- AcceptedStream{
		Stream: stream,
		Conn:   conn,
	}:
		handedOff = true
	}
}
