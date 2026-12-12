package multiplex

import (
	"errors"
	"time"
)

const HeartbeatWriteTimeout = 10 * time.Second

var ErrHeartbeatWriteTimeout = errors.New(
	"heartbeat transmission timeout",
)

func (e *Engine) HeartbeatStatus() HeartbeatStatus {
	return e.router.heartbeat.Status()
}

// failHeartbeat preserves the failure cause before
// closing the transport and releasing pending writes.
func (e *Engine) failHeartbeat(err error) {
	if e.session.ctx.Err() != nil {
		return
	}

	e.mu.Lock()

	if e.err == nil {
		e.err = err
	}

	e.mu.Unlock()

	e.Close()
}

func (e *Engine) sendHeartbeat() error {
	h := e.router.heartbeat

	ping, err := h.Begin()
	if err != nil {
		return err
	}

	result := make(chan error, 1)

	go func() {
		result <- e.writer.Write(ping)
	}()

	timer := time.NewTimer(HeartbeatWriteTimeout)
	defer timer.Stop()

	select {
	case <-e.session.Done():
		return ErrSessionClosed

	case <-timer.C:
		return ErrHeartbeatWriteTimeout

	case err := <-result:
		if err != nil {
			return err
		}

		return h.MarkSent(ping)
	}
}

func (e *Engine) heartbeatLoop() {
	ticker := time.NewTicker(HeartbeatInterval)
	defer ticker.Stop()

	h := e.router.heartbeat

	for {
		select {
		case <-e.session.Done():
			return

		case <-ticker.C:
			if e.session.ctx.Err() != nil {
				return
			}

			if err := e.sendHeartbeat(); err != nil {
				e.failHeartbeat(err)
				return
			}

			timer := time.NewTimer(HeartbeatTimeout)

			select {
			case <-e.session.Done():
				timer.Stop()
				return

			case <-timer.C:
				if err := h.Check(time.Now()); err != nil {
					e.failHeartbeat(err)
					return
				}
			}
		}
	}
}
