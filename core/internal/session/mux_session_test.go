package session

import (
	"crypto/tls"
	"strings"
	"testing"

	"netbridgepro/internal/security"
)

func TestMuxSessionAuthorized(t *testing.T) {
	sc, cc := testConfigs(t)

	server, err := NewMuxEndpoint(&sc)
	if err != nil {
		t.Fatal(err)
	}

	client, err := NewMuxEndpoint(&cc)
	if err != nil {
		t.Fatal(err)
	}

	ids := make(map[security.SessionID]bool)

	for i := 0; i < 4; i++ {
		s, c, se, ce := establishPair(t, server, client)

		if s != nil {
			defer s.Conn.Close()
		}

		if c != nil {
			defer c.Conn.Close()
		}

		if se != nil || ce != nil {
			t.Fatalf("server=%v client=%v", se, ce)
		}

		if s == nil || c == nil {
			t.Fatal("missing authenticated session")
		}

		if s.NodeID != "node-01" ||
			c.NodeID != "node-01" ||
			s.ID != c.ID {
			t.Fatal("session identity mismatch")
		}

		if ids[s.ID] {
			t.Fatal("duplicate session ID")
		}

		ids[s.ID] = true

		for _, conn := range []*tls.Conn{
			s.Conn, c.Conn,
		} {
			state := conn.ConnectionState()

			if state.Version != tls.VersionTLS13 ||
				state.NegotiatedProtocol != security.MuxALPN ||
				state.DidResume ||
				len(state.VerifiedChains) == 0 {
				t.Fatal("invalid TLS security state")
			}
		}

		t.Logf("Authenticated MUX session %d verified", i+1)
	}

	if len(ids) != 4 {
		t.Fatal("incorrect unique session count")
	}

	t.Log("Four distinct authenticated sessions verified")
}

func TestMuxSessionForgedNode(t *testing.T) {
	sc, cc := testConfigs(t)

	cc.NodeID = "forged-node"
	cc.Mappings[0].NodeID = cc.NodeID

	server, err := NewMuxEndpoint(&sc)
	if err != nil {
		t.Fatal(err)
	}

	client, err := NewMuxEndpoint(&cc)
	if err != nil {
		t.Fatal(err)
	}

	s, c, se, ce := establishPair(t, server, client)

	if s != nil {
		s.Conn.Close()
	}

	if c != nil {
		c.Conn.Close()
	}

	if s != nil || c != nil || se == nil || ce == nil {
		t.Fatal("forged node identity accepted")
	}

	t.Log("Valid certificate with forged NodeID rejected")
}

func TestMuxSessionUnauthorizedFingerprint(t *testing.T) {
	sc, cc := testConfigs(t)

	sc.Nodes[0].Fingerprint = strings.Repeat("a", 64)

	server, err := NewMuxEndpoint(&sc)
	if err != nil {
		t.Fatal(err)
	}

	client, err := NewMuxEndpoint(&cc)
	if err != nil {
		t.Fatal(err)
	}

	s, c, se, ce := establishPair(t, server, client)

	if s != nil {
		s.Conn.Close()
	}

	if c != nil {
		c.Conn.Close()
	}

	if s != nil || c != nil || se == nil || ce == nil {
		t.Fatal("unauthorized fingerprint accepted")
	}

	t.Log("CA-valid but unauthorized client rejected")
}

func TestMuxSessionWrongServerFingerprint(t *testing.T) {
	sc, cc := testConfigs(t)

	cc.TLS.ServerFingerprint = strings.Repeat("b", 64)

	server, err := NewMuxEndpoint(&sc)
	if err != nil {
		t.Fatal(err)
	}

	client, err := NewMuxEndpoint(&cc)
	if err != nil {
		t.Fatal(err)
	}

	s, c, se, ce := establishPair(t, server, client)

	if s != nil {
		s.Conn.Close()
	}

	if c != nil {
		c.Conn.Close()
	}

	if s != nil || c != nil || se == nil || ce == nil {
		t.Fatal("incorrect server fingerprint accepted")
	}

	t.Log("Incorrect server fingerprint rejected")
}

func TestMuxSessionDisabledNode(t *testing.T) {
	sc, _ := testConfigs(t)

	sc.Nodes[0].Enabled = false

	endpoint, err := NewMuxEndpoint(&sc)

	if endpoint != nil || err == nil {
		t.Fatal("disabled node accepted")
	}

	t.Log("Disabled node rejected")
}

func TestMuxSessionLegacyIsolation(t *testing.T) {
	sc, cc := testConfigs(t)

	muxServer, err := NewMuxEndpoint(&sc)
	if err != nil {
		t.Fatal(err)
	}

	muxClient, err := NewMuxEndpoint(&cc)
	if err != nil {
		t.Fatal(err)
	}

	legacyServer, err := NewEndpoint(&sc)
	if err != nil {
		t.Fatal(err)
	}

	legacyClient, err := NewEndpoint(&cc)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name   string
		server *Endpoint
		client *Endpoint
	}{
		{"legacy-to-mux", muxServer, legacyClient},
		{"mux-to-legacy", legacyServer, muxClient},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, c, se, ce := establishPair(
				t, tc.server, tc.client,
			)

			if s != nil {
				s.Conn.Close()
			}

			if c != nil {
				c.Conn.Close()
			}

			if s != nil || c != nil ||
				se == nil || ce == nil {
				t.Fatal("incompatible session accepted")
			}

			t.Log("Incompatible endpoint rejected")
		})
	}
}

func TestMuxSessionNilConfig(t *testing.T) {
	endpoint, err := NewMuxEndpoint(nil)

	if endpoint != nil || err == nil {
		t.Fatal("nil configuration accepted")
	}
}
