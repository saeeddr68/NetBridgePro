package main

import (
	"context"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

type muxFaultLink struct {
	incoming net.Conn
	outgoing net.Conn
}

func (l *muxFaultLink) close() {
	l.incoming.Close()
	l.outgoing.Close()
}

type muxFaultProxy struct {
	listener net.Listener
	target   string
	ctx      context.Context
	cancel   context.CancelFunc

	mu      sync.Mutex
	links   map[uint64]*muxFaultLink
	nextID  uint64
	blocked bool

	workers   sync.WaitGroup
	closeOnce sync.Once
}

func newMuxFaultProxy(
	t *testing.T,
	target string,
) *muxFaultProxy {
	t.Helper()

	listener := muxRuntimeListener(t)

	ctx, cancel := context.WithCancel(
		context.Background(),
	)

	p := &muxFaultProxy{
		listener: listener,
		target:   target,
		ctx:      ctx,
		cancel:   cancel,
		links:    make(map[uint64]*muxFaultLink),
	}

	p.workers.Add(1)
	go p.run()

	t.Cleanup(p.Close)

	return p
}

func (p *muxFaultProxy) Address() string {
	return p.listener.Addr().String()
}

func (p *muxFaultProxy) run() {
	defer p.workers.Done()

	for {
		incoming, err := p.listener.Accept()

		if err != nil {
			return
		}

		p.workers.Add(1)

		go func(conn net.Conn) {
			defer p.workers.Done()
			defer conn.Close()

			p.forward(conn)
		}(incoming)
	}
}

func (p *muxFaultProxy) forward(incoming net.Conn) {
	p.mu.Lock()
	blocked := p.blocked
	p.mu.Unlock()

	if blocked || p.ctx.Err() != nil {
		return
	}

	dialer := net.Dialer{
		Timeout: 3 * time.Second,
	}

	outgoing, err := dialer.DialContext(
		p.ctx, "tcp", p.target,
	)

	if err != nil {
		return
	}

	link := &muxFaultLink{
		incoming: incoming,
		outgoing: outgoing,
	}

	defer link.close()

	p.mu.Lock()

	if p.blocked || p.ctx.Err() != nil {
		p.mu.Unlock()
		return
	}

	p.nextID++
	id := p.nextID
	p.links[id] = link

	p.mu.Unlock()

	defer func() {
		p.mu.Lock()
		delete(p.links, id)
		p.mu.Unlock()
	}()

	stop := context.AfterFunc(
		p.ctx, link.close,
	)
	defer stop()

	done := make(chan struct{}, 2)

	go func() {
		io.Copy(outgoing, incoming)
		link.close()
		done <- struct{}{}
	}()

	go func() {
		io.Copy(incoming, outgoing)
		link.close()
		done <- struct{}{}
	}()

	<-done
	<-done
}

func (p *muxFaultProxy) Count() int {
	p.mu.Lock()
	defer p.mu.Unlock()

	return len(p.links)
}

func (p *muxFaultProxy) IDs() []uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()

	ids := make([]uint64, 0, len(p.links))

	for id := range p.links {
		ids = append(ids, id)
	}

	return ids
}

func (p *muxFaultProxy) SetBlocked(blocked bool) {
	p.mu.Lock()
	p.blocked = blocked
	p.mu.Unlock()
}

func (p *muxFaultProxy) CutOne() (uint64, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	for id, link := range p.links {
		link.close()
		return id, true
	}

	return 0, false
}

func (p *muxFaultProxy) CutAll() {
	p.mu.Lock()
	defer p.mu.Unlock()

	for _, link := range p.links {
		link.close()
	}
}

func (p *muxFaultProxy) Close() {
	p.closeOnce.Do(func() {
		p.cancel()
		p.listener.Close()
		p.CutAll()
		p.workers.Wait()
	})
}

func TestMuxFaultProxyLifecycle(t *testing.T) {
	ctx, cancel := context.WithTimeout(
		context.Background(), 10*time.Second,
	)
	defer cancel()

	target := muxRuntimeListener(t)

	var workers sync.WaitGroup

	workers.Add(1)

	go func() {
		defer workers.Done()

		for {
			conn, err := target.Accept()

			if err != nil {
				return
			}

			workers.Add(1)

			go func(c net.Conn) {
				defer workers.Done()
				defer c.Close()

				c.SetDeadline(
					time.Now().Add(5 * time.Second),
				)

				io.Copy(c, c)
			}(conn)
		}
	}()

	defer func() {
		target.Close()
		workers.Wait()
	}()

	proxy := newMuxFaultProxy(
		t, target.Addr().String(),
	)

	defer proxy.Close()

	dial := func() net.Conn {
		t.Helper()

		conn, err := net.DialTimeout(
			"tcp", proxy.Address(),
			time.Second,
		)

		if err != nil {
			t.Fatal(err)
		}

		conn.SetDeadline(
			time.Now().Add(3 * time.Second),
		)

		t.Cleanup(func() {
			conn.Close()
		})

		return conn
	}

	for i := 0; i < 4; i++ {
		conn := dial()

		if _, err := conn.Write([]byte("test")); err != nil {
			t.Fatal(err)
		}

		data := make([]byte, 4)

		if _, err := io.ReadFull(conn, data); err != nil {
			t.Fatal(err)
		}

		if string(data) != "test" {
			t.Fatal("proxy payload mismatch")
		}
	}

	muxRuntimeWait(t, ctx, func() bool {
		return proxy.Count() == 4
	})

	t.Log("Four independent proxy links established")

	proxy.SetBlocked(true)

	removed, ok := proxy.CutOne()

	if !ok {
		t.Fatal("failed to cut link")
	}

	muxRuntimeWait(t, ctx, func() bool {
		return proxy.Count() == 3
	})

	for _, id := range proxy.IDs() {
		if id == removed {
			t.Fatal("cut link still registered")
		}
	}

	t.Log("One physical link removed; three preserved")

	rejected := dial()

	var b [1]byte

	n, err := rejected.Read(b[:])

	if n != 0 || err == nil {
		t.Fatal("blocked connection accepted")
	}

	if e, ok := err.(net.Error); ok && e.Timeout() {
		t.Fatal("blocked connection was not closed")
	}

	t.Log("Replacement connections temporarily blocked")

	proxy.SetBlocked(false)

	replacement := dial()

	if _, err := replacement.Write([]byte("new")); err != nil {
		t.Fatal(err)
	}

	data := make([]byte, 3)

	if _, err := io.ReadFull(replacement, data); err != nil {
		t.Fatal(err)
	}

	if string(data) != "new" {
		t.Fatal("replacement payload mismatch")
	}

	muxRuntimeWait(t, ctx, func() bool {
		return proxy.Count() == 4
	})

	t.Log("Replacement physical link established")

	proxy.SetBlocked(true)
	proxy.CutAll()

	muxRuntimeWait(t, ctx, func() bool {
		return proxy.Count() == 0
	})

	proxy.Close()

	t.Log("All proxy links and workers terminated")
}
