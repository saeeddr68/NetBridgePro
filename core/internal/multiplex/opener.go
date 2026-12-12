package multiplex

import (
	"context"
	"errors"
	"sync"
	"time"

	"netbridgepro/internal/protocol"
)

const OpenTimeout = 10 * time.Second

var ErrOpenRejected = errors.New("stream open rejected")

type Opener struct {
	session *Session
	writer  *FrameWriter

	orderMu sync.Mutex
	mu      sync.Mutex
	pending map[uint32]chan error
}

func NewOpener(
	session *Session,
	writer *FrameWriter,
) (*Opener, error) {
	if session == nil || writer == nil {
		return nil, errors.New("invalid opener parameters")
	}

	if !session.initiator {
		return nil, ErrSessionRole
	}

	return &Opener{
		session: session,
		writer:  writer,
		pending: make(map[uint32]chan error),
	}, nil
}

func (o *Opener) Open(
	ctx context.Context,
	mapping string,
) (*Stream, error) {
	return o.openWithAllocator(ctx, mapping, o.session.Allocate)
}

func (o *Opener) openWithAllocator(
	ctx context.Context,
	mapping string,
	allocate func() (*Stream, error),
) (*Stream, error) {
	if ctx == nil {
		return nil, errors.New("context required")
	}

	if !validMapping(mapping) {
		return nil, ErrInvalidMapping
	}

	ctx, cancel := context.WithTimeout(ctx, OpenTimeout)
	defer cancel()

	o.orderMu.Lock()

	if err := ctx.Err(); err != nil {
		o.orderMu.Unlock()
		return nil, err
	}

	stream, err := allocate()
	if err != nil {
		o.orderMu.Unlock()
		return nil, err
	}

	id := stream.ID()
	result := make(chan error, 1)

	o.mu.Lock()
	o.pending[id] = result
	o.mu.Unlock()

	defer func() {
		o.mu.Lock()
		delete(o.pending, id)
		o.mu.Unlock()
	}()

	frame, err := OpenRequest(id, mapping)
	if err == nil {
		err = o.writer.Write(frame)
	}

	o.orderMu.Unlock()

	if err != nil {
		o.session.Remove(id)
		o.session.Close()
		return nil, err
	}

	select {
	case err := <-result:
		if err != nil {
			o.session.Remove(id)
			return nil, err
		}

		if ctx.Err() == nil && stream.ctx.Err() == nil {
			return stream, nil
		}

	case <-ctx.Done():

	case <-o.session.Done():
		o.session.Remove(id)
		return nil, ErrSessionClosed
	}

	o.session.Remove(id)

	reset, _ := ResetFrame(id)

	if err := o.writer.Write(reset); err != nil {
		o.session.Close()
		return nil, err
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	return nil, ErrStreamClosed
}

// Handle processes replies to pending Open requests.
// It does not write to the network.
func (o *Opener) Handle(
	frame protocol.Frame,
) (bool, error) {
	if frame.Type != protocol.TypeOpen &&
		frame.Type != protocol.TypeError {
		return false, nil
	}

	if err := frame.Validate(); err != nil {
		return true, err
	}

	if frame.StreamID == 0 {
		return false, nil
	}

	o.mu.Lock()
	defer o.mu.Unlock()

	result, ok := o.pending[frame.StreamID]
	if !ok {
		return false, nil
	}

	stream, ok := o.session.Lookup(frame.StreamID)
	if !ok {
		return true, nil
	}

	var err error

	switch frame.Type {
	case protocol.TypeOpen:
		err = stream.AcceptAcknowledgement(frame)

	case protocol.TypeError:
		stream.Reset()
		err = ErrOpenRejected
	}

	delete(o.pending, frame.StreamID)
	result <- err

	return true, nil
}
