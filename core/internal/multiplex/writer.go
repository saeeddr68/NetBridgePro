package multiplex

import (
	"errors"
	"net"
	"sync"
	"time"

	"netbridgepro/internal/protocol"
)

const (
	MaxStreamsPerSession = 128
	DefaultSessions      = 4
	MaxDataFrameSize     = 16 * 1024
	InitialStreamWindow  = 256 * 1024
	FrameWriteTimeout    = 30 * time.Second
)

var ErrWriterClosed = errors.New("multiplex writer closed")

type FrameWriter struct {
	conn      net.Conn
	mu        sync.Mutex
	scheduler *frameScheduler
	changed   chan struct{}
	done      chan struct{}
	closed    bool

	closeOnce sync.Once
	closeErr  error
}

func NewFrameWriter(conn net.Conn) (*FrameWriter, error) {
	if conn == nil {
		return nil, errors.New("connection required")
	}

	w := &FrameWriter{
		conn:      conn,
		scheduler: newFrameScheduler(),
		done:      make(chan struct{}),
	}

	go w.run()

	return w, nil
}

// notifyLocked requires w.mu to be held.
func (w *FrameWriter) notifyLocked() {
	if w.changed != nil {
		close(w.changed)
		w.changed = nil
	}
}

// waitLocked requires w.mu to be held.
func (w *FrameWriter) waitLocked() <-chan struct{} {
	if w.changed == nil {
		w.changed = make(chan struct{})
	}
	return w.changed
}

// Write returns only after the frame is written
// or the transport fails.
func (w *FrameWriter) Write(frame protocol.Frame) error {
	if err := frame.Validate(); err != nil {
		return err
	}

	item := scheduledFrame{
		frame:  frame,
		result: make(chan error, 1),
	}

	for {
		w.mu.Lock()

		if w.closed {
			w.mu.Unlock()
			return ErrWriterClosed
		}

		err := w.scheduler.enqueue(item)

		if err == nil {
			w.notifyLocked()
			w.mu.Unlock()

			return <-item.result
		}

		if !errors.Is(err, ErrSchedulerFull) {
			w.mu.Unlock()
			return err
		}

		changed := w.waitLocked()
		w.mu.Unlock()

		<-changed
	}
}

func (w *FrameWriter) run() {
	defer close(w.done)

	for {
		w.mu.Lock()

		if w.closed {
			w.mu.Unlock()
			return
		}

		item, ok := w.scheduler.next()

		if !ok {
			changed := w.waitLocked()
			w.mu.Unlock()

			<-changed
			continue
		}

		w.notifyLocked()
		w.mu.Unlock()

		err := w.conn.SetWriteDeadline(
			time.Now().Add(FrameWriteTimeout),
		)

		if err == nil {
			err = protocol.WriteFrame(
				w.conn, item.frame,
			)
		}

		if err != nil {
			w.shutdown()
			item.result <- err
			return
		}

		item.result <- nil
	}
}

func (w *FrameWriter) shutdown() {
	w.closeOnce.Do(func() {
		w.mu.Lock()

		w.closed = true
		pending := w.scheduler.close()
		w.notifyLocked()

		w.mu.Unlock()

		w.closeErr = w.conn.Close()

		for _, item := range pending {
			item.result <- ErrWriterClosed
		}
	})
}

func (w *FrameWriter) Close() error {
	w.shutdown()
	<-w.done

	return w.closeErr
}
