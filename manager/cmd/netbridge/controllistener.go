package main

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"sync"
	"time"
)

func controlListenerValidate(
	cfg *tls.Config,
) error {
	if cfg == nil ||
		cfg.InsecureSkipVerify ||
		cfg.MinVersion != tls.VersionTLS13 ||
		cfg.MaxVersion != tls.VersionTLS13 ||
		cfg.ClientAuth != tls.RequireAndVerifyClientCert ||
		cfg.ClientCAs == nil ||
		cfg.VerifyConnection == nil ||
		len(cfg.Certificates) == 0 ||
		len(cfg.NextProtos) != 1 ||
		cfg.NextProtos[0] != controlTransportALPN {
		return errors.New("unsafe control listener TLS settings")
	}

	return nil
}

func controlServeListener(
	ctx context.Context,
	listener net.Listener,
	cfg *tls.Config,
	handler controlTransportHandler,
	supervisor *controlSessionSupervisor,
) error {
	if listener == nil ||
		handler == nil ||
		supervisor == nil {
		return errors.New("invalid listener settings")
	}

	if err := controlListenerValidate(cfg); err != nil {
		return err
	}

	trusted := cfg.Clone()

	lifetime, cancel := context.WithCancel(ctx)

	var workers sync.WaitGroup

	// Limit simultaneous authentication attempts.
	slots := make(chan struct{}, 4)

	stop := context.AfterFunc(lifetime, func() {
		listener.Close()
		supervisor.Close()
	})

	defer func() {
		cancel()
		listener.Close()
		supervisor.Close()
		stop()
		workers.Wait()
	}()

	for {
		raw, err := listener.Accept()

		if err != nil {
			if lifetime.Err() != nil {
				return lifetime.Err()
			}

			return err
		}

		if lifetime.Err() != nil {
			raw.Close()
			return lifetime.Err()
		}

		if supervisor.Connected() {
			raw.Close()
			continue
		}

		select {
		case slots <- struct{}{}:
		default:
			raw.Close()
			continue
		}

		workers.Add(1)

		go func(conn net.Conn) {
			defer workers.Done()
			defer func() {
				<-slots
			}()

			if tcp, ok := conn.(*net.TCPConn); ok {
				_ = tcp.SetKeepAlive(true)
				_ = tcp.SetKeepAlivePeriod(
					15 * time.Second,
				)
			}

			closePending := context.AfterFunc(
				lifetime,
				func() {
					conn.Close()
				},
			)

			defer closePending()

			session, err := newControlDuplex(
				lifetime,
				conn,
				trusted.Clone(),
				true,
				handler,
			)

			if err != nil {
				conn.Close()
				return
			}

			if _, err := supervisor.Attach(
				session,
			); err != nil {
				session.Close()
				return
			}

			// The supervisor owns the authenticated session.
		}(raw)
	}
}
