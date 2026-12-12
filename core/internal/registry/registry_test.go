package registry

import (
	"crypto/tls"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"

	"netbridgepro/internal/security"
	"netbridgepro/internal/session"
)

func testRegistry(t *testing.T, perNode, total int) *Registry {
	t.Helper()

	r, err := New(
		[]string{"germany-01", "finland-01", "turkey-01"},
		perNode,
		total,
	)

	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(r.Close)

	return r
}

func testSession(t *testing.T, node string) *session.Session {
	t.Helper()

	a, b := net.Pipe()

	t.Cleanup(func() {
		a.Close()
		b.Close()
	})

	id, err := security.NewSessionID()

	if err != nil {
		t.Fatal(err)
	}

	return &session.Session{
		Conn:   tls.Client(a, &tls.Config{}),
		NodeID: node,
		ID:     id,
	}
}

func TestMultiNodeRegistry(t *testing.T) {
	r := testRegistry(t, 8, 24)

	for _, node := range []string{
		"germany-01", "finland-01", "turkey-01",
	} {
		for i := 0; i < 4; i++ {
			if err := r.Register(testSession(t, node)); err != nil {
				t.Fatal(err)
			}
		}
	}

	nodes, sessions := r.Counts()

	if nodes != 3 || sessions != 12 {
		t.Fatalf("nodes=%d sessions=%d", nodes, sessions)
	}

	snapshot := r.Snapshot()

	if len(snapshot) != 3 {
		t.Fatal("incorrect snapshot")
	}

	for _, status := range snapshot {
		if status.Sessions != 4 ||
			status.ConnectedAt.IsZero() {
			t.Fatal("incorrect node status")
		}
	}
}

func TestDuplicateSession(t *testing.T) {
	r := testRegistry(t, 8, 24)
	s := testSession(t, "germany-01")

	if err := r.Register(s); err != nil {
		t.Fatal(err)
	}

	if err := r.Register(s); !errors.Is(err, ErrDuplicateSession) {
		t.Fatalf("expected duplicate rejection, got %v", err)
	}
}

func TestUnknownNode(t *testing.T) {
	r := testRegistry(t, 8, 24)

	err := r.Register(testSession(t, "unknown"))

	if !errors.Is(err, ErrUnknownNode) {
		t.Fatalf("expected unknown node rejection, got %v", err)
	}
}

func TestPerNodeCapacity(t *testing.T) {
	r := testRegistry(t, 2, 10)

	for i := 0; i < 2; i++ {
		if err := r.Register(testSession(t, "germany-01")); err != nil {
			t.Fatal(err)
		}
	}

	err := r.Register(testSession(t, "germany-01"))

	if !errors.Is(err, ErrCapacity) {
		t.Fatal("per-node limit not enforced")
	}

	if err := r.Register(testSession(t, "finland-01")); err != nil {
		t.Fatal("other node affected:", err)
	}
}

func TestTotalCapacity(t *testing.T) {
	r := testRegistry(t, 8, 2)

	for i := 0; i < 2; i++ {
		if err := r.Register(testSession(t, "germany-01")); err != nil {
			t.Fatal(err)
		}
	}

	err := r.Register(testSession(t, "finland-01"))

	if !errors.Is(err, ErrCapacity) {
		t.Fatal("total limit not enforced")
	}
}

func TestNodeIsolation(t *testing.T) {
	r := testRegistry(t, 8, 24)

	a := testSession(t, "germany-01")
	b := testSession(t, "finland-01")

	if err := r.Register(a); err != nil {
		t.Fatal(err)
	}

	if err := r.Register(b); err != nil {
		t.Fatal(err)
	}

	if r.Remove("finland-01", a.ID) {
		t.Fatal("cross-node removal accepted")
	}

	if !r.Remove(a.NodeID, a.ID) {
		t.Fatal("session removal failed")
	}

	if r.Remove(a.NodeID, a.ID) {
		t.Fatal("duplicate removal accepted")
	}

	nodes, sessions := r.Counts()

	if nodes != 1 || sessions != 1 {
		t.Fatal("other node affected")
	}

	if r.Snapshot()[0].NodeID != "finland-01" {
		t.Fatal("incorrect remaining node")
	}
}

func TestConcurrentRegistration(t *testing.T) {
	r := testRegistry(t, 64, 128)

	sessions := make([]*session.Session, 128)

	for i := range sessions {
		node := "germany-01"

		if i >= 64 {
			node = "finland-01"
		}

		sessions[i] = testSession(t, node)
	}

	var wg sync.WaitGroup
	var failures atomic.Int32

	for _, s := range sessions {
		wg.Add(1)

		go func(s *session.Session) {
			defer wg.Done()

			if err := r.Register(s); err != nil {
				failures.Add(1)
			}
		}(s)
	}

	wg.Wait()

	nodes, total := r.Counts()

	if failures.Load() != 0 ||
		nodes != 2 || total != 128 {
		t.Fatal("concurrent registration failed")
	}

	for _, s := range sessions {
		wg.Add(1)

		go func(s *session.Session) {
			defer wg.Done()

			if !r.Remove(s.NodeID, s.ID) {
				failures.Add(1)
			}
		}(s)
	}

	wg.Wait()

	nodes, total = r.Counts()

	if failures.Load() != 0 ||
		nodes != 0 || total != 0 {
		t.Fatal("concurrent removal failed")
	}
}

func TestConcurrentDuplicate(t *testing.T) {
	r := testRegistry(t, 64, 128)
	s := testSession(t, "germany-01")

	var wg sync.WaitGroup
	var accepted atomic.Int32
	var rejected atomic.Int32

	for i := 0; i < 128; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()

			err := r.Register(s)

			if err == nil {
				accepted.Add(1)
			} else if errors.Is(err, ErrDuplicateSession) {
				rejected.Add(1)
			}
		}()
	}

	wg.Wait()

	if accepted.Load() != 1 ||
		rejected.Load() != 127 {
		t.Fatal("duplicate protection failed")
	}
}

func TestRegistryClose(t *testing.T) {
	r := testRegistry(t, 8, 24)
	s := testSession(t, "germany-01")

	if err := r.Register(s); err != nil {
		t.Fatal(err)
	}

	r.Close()
	r.Close()

	nodes, sessions := r.Counts()

	if nodes != 0 || sessions != 0 {
		t.Fatal("registry not cleared")
	}

	if err := r.Register(s); !errors.Is(err, ErrClosed) {
		t.Fatal("closed registry accepted session")
	}

	if _, err := s.Conn.NetConn().Write([]byte("test")); err == nil {
		t.Fatal("connection not closed")
	}
}

func TestInvalidSession(t *testing.T) {
	r := testRegistry(t, 8, 24)

	if !errors.Is(r.Register(nil), ErrInvalidSession) {
		t.Fatal("nil session accepted")
	}

	if !errors.Is(
		r.Register(&session.Session{}),
		ErrInvalidSession,
	) {
		t.Fatal("empty session accepted")
	}
}

func TestInvalidRegistry(t *testing.T) {
	tests := []struct {
		nodes   []string
		perNode int
		total   int
	}{
		{nil, 8, 24},
		{[]string{""}, 8, 24},
		{[]string{"a", "a"}, 8, 24},
		{[]string{"a"}, 0, 24},
		{[]string{"a"}, 65, 24},
		{[]string{"a"}, 8, 0},
		{[]string{"a"}, 8, 2049},
	}

	for _, tt := range tests {
		if _, err := New(
			tt.nodes, tt.perNode, tt.total,
		); err == nil {
			t.Fatal("invalid registry accepted")
		}
	}
}
