package security

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"
)

const (
	DefaultReadTimeout     = 60 * time.Second
	DefaultWriteTimeout    = 30 * time.Second
	DefaultIdleTimeout     = 120 * time.Second
	DefaultKeepAlive       = 30 * time.Second
	DefaultShutdownTimeout = 5 * time.Second
)

var ErrIdleTimeout = errors.New("connection idle timeout")

type ConnectionOptions struct {
	ReadTimeout     time.Duration
	WriteTimeout    time.Duration
	IdleTimeout     time.Duration
	KeepAlive       time.Duration
	ShutdownTimeout time.Duration
}

func DefaultConnectionOptions() ConnectionOptions {
	return ConnectionOptions{
		ReadTimeout:     DefaultReadTimeout,
		WriteTimeout:    DefaultWriteTimeout,
		IdleTimeout:     DefaultIdleTimeout,
		KeepAlive:       DefaultKeepAlive,
		ShutdownTimeout: DefaultShutdownTimeout,
	}
}

func (o ConnectionOptions) Validate() error {
	values := []struct {
		name  string
		value time.Duration
	}{
		{"read timeout", o.ReadTimeout},
		{"write timeout", o.WriteTimeout},
		{"idle timeout", o.IdleTimeout},
		{"keepalive", o.KeepAlive},
		{"shutdown timeout", o.ShutdownTimeout},
	}

	for _, item := range values {
		if item.value <= 0 || item.value > 24*time.Hour {
			return fmt.Errorf("invalid %s", item.name)
		}
	}

	return nil
}

func ConfigureTCP(
	conn *net.TCPConn,
	interval time.Duration,
) error {
	if conn == nil || interval <= 0 {
		return fmt.Errorf("invalid TCP keepalive parameters")
	}

	if err := conn.SetKeepAlive(true); err != nil {
		return err
	}

	if err := conn.SetKeepAlivePeriod(interval); err != nil {
		return err
	}

	return conn.SetNoDelay(true)
}

type ManagedConnection struct {
	conn    net.Conn
	options ConnectionOptions

	mu      sync.Mutex
	readMu  sync.Mutex
	writeMu sync.Mutex

	lastActivity time.Time
	closed       bool
	cause        error

	closeOnce sync.Once
	closeErr  error

	done     chan struct{}
	stopped  chan struct{}
	activity chan struct{}
}

func NewManagedConnection(
	ctx context.Context,
	conn net.Conn,
	options ConnectionOptions,
) (*ManagedConnection, error) {
	if ctx == nil || conn == nil {
		return nil, fmt.Errorf("context and connection required")
	}

	if err := options.Validate(); err != nil {
		return nil, err
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	raw := conn

	if secure, ok := conn.(*tls.Conn); ok {
		raw = secure.NetConn()
	}

	if tcp, ok := raw.(*net.TCPConn); ok {
		if err := ConfigureTCP(
			tcp, options.KeepAlive,
		); err != nil {
			return nil, err
		}
	}

	m := &ManagedConnection{
		conn:         conn,
		options:      options,
		lastActivity: time.Now(),
		done:         make(chan struct{}),
		stopped:      make(chan struct{}),
		activity:     make(chan struct{}, 1),
	}

	go m.watch(ctx)

	return m, nil
}

func (m *ManagedConnection) watch(ctx context.Context) {
	defer close(m.stopped)

	timer := time.NewTimer(m.options.IdleTimeout)
	defer timer.Stop()

	for {
		select {
		case <-m.done:
			return

		case <-ctx.Done():
			m.closeWithCause(ctx.Err())
			return

		case <-m.activity:
			// Recalculate the remaining idle duration.

		case <-timer.C:
			// Recheck actual activity before closing.
		}

		m.mu.Lock()

		if m.closed {
			m.mu.Unlock()
			return
		}

		remaining := m.options.IdleTimeout -
			time.Since(m.lastActivity)

		if remaining <= 0 {
			m.closed = true
			m.cause = ErrIdleTimeout
			m.mu.Unlock()

			m.finishClose()
			return
		}

		m.mu.Unlock()

		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}

		timer.Reset(remaining)
	}
}

func (m *ManagedConnection) touch() {
	m.mu.Lock()

	if !m.closed {
		m.lastActivity = time.Now()
	}

	m.mu.Unlock()

	select {
	case m.activity <- struct{}{}:
	default:
	}
}

func (m *ManagedConnection) isClosed() bool {
	m.mu.Lock()
	defer m.mu.Unlock()

	return m.closed
}

func (m *ManagedConnection) Read(p []byte) (int, error) {
	m.readMu.Lock()
	defer m.readMu.Unlock()

	if m.isClosed() {
		return 0, net.ErrClosed
	}

	if err := m.conn.SetReadDeadline(
		time.Now().Add(m.options.ReadTimeout),
	); err != nil {
		m.closeWithCause(err)
		return 0, err
	}

	n, err := m.conn.Read(p)

	if n > 0 {
		m.touch()
	}

	if err != nil {
		m.closeWithCause(err)
	}

	return n, err
}

func (m *ManagedConnection) Write(p []byte) (int, error) {
	m.writeMu.Lock()
	defer m.writeMu.Unlock()

	if m.isClosed() {
		return 0, net.ErrClosed
	}

	if err := m.conn.SetWriteDeadline(
		time.Now().Add(m.options.WriteTimeout),
	); err != nil {
		m.closeWithCause(err)
		return 0, err
	}

	n, err := m.conn.Write(p)

	if n > 0 {
		m.touch()
	}

	if err != nil {
		m.closeWithCause(err)
	}

	return n, err
}

func (m *ManagedConnection) closeWithCause(cause error) error {
	m.mu.Lock()

	if !m.closed {
		m.closed = true
		m.cause = cause
	}

	m.mu.Unlock()

	return m.finishClose()
}

func (m *ManagedConnection) finishClose() error {
	m.closeOnce.Do(func() {
		close(m.done)

		if secure, ok := m.conn.(*tls.Conn); ok {
			// Abort the underlying transport immediately.
			// Graceful TLS shutdown is handled separately.
			m.closeErr = secure.NetConn().Close()
		} else {
			m.closeErr = m.conn.Close()
		}
	})

	return m.closeErr
}

func (m *ManagedConnection) Close() error {
	return m.closeWithCause(net.ErrClosed)
}

func (m *ManagedConnection) Done() <-chan struct{} {
	return m.done
}

func (m *ManagedConnection) Stopped() <-chan struct{} {
	return m.stopped
}

func (m *ManagedConnection) Cause() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	return m.cause
}

func (m *ManagedConnection) LocalAddr() net.Addr {
	return m.conn.LocalAddr()
}

func (m *ManagedConnection) RemoteAddr() net.Addr {
	return m.conn.RemoteAddr()
}

// Shutdown attempts a bounded TLS close notification.
// The caller must stop application writes before calling it.
func (m *ManagedConnection) Shutdown(ctx context.Context) error {
	if ctx == nil {
		return fmt.Errorf("shutdown context required")
	}

	shutdownCtx, cancel := context.WithTimeout(
		ctx, m.options.ShutdownTimeout,
	)
	defer cancel()

	if err := shutdownCtx.Err(); err != nil {
		m.closeWithCause(err)
		return err
	}

	deadline, _ := shutdownCtx.Deadline()

	if err := m.conn.SetDeadline(deadline); err != nil {
		m.closeWithCause(err)
		return err
	}

	stop := context.AfterFunc(shutdownCtx, func() {
		m.closeWithCause(shutdownCtx.Err())
	})
	defer stop()

	if secure, ok := m.conn.(*tls.Conn); ok {
		if err := secure.CloseWrite(); err != nil {
			m.closeWithCause(err)
			return err
		}
	}

	if err := shutdownCtx.Err(); err != nil {
		m.closeWithCause(err)
		return err
	}

	return m.Close()
}
