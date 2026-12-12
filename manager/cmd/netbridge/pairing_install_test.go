package main

import (
	"fmt"
	"net"
	"strings"
	"testing"
	"time"
)

func TestRC3Replace(t *testing.T) {
	a := strings.Repeat("a", 64)
	b := strings.Repeat("b", 64)
	cfg := []byte(fmt.Sprintf(`{"tls":{"server_fingerprint":"%s"}}`, a))
	out, e := rc3Replace(cfg, a, b)
	if e != nil || !strings.Contains(string(out), b) {
		t.Fatalf("replacement failed: %v", e)
	}
	if _, e = rc3Replace([]byte(`{}`), a, b); e == nil {
		t.Fatal("missing pin accepted")
	}
}
func TestRC3TCP(t *testing.T) {
	for _, fail := range []bool{false, true} {
		p, ca, server, auth, cfg := pairingTLSFixture(t)
		l, e := net.Listen("tcp", "127.0.0.1:0")
		if e != nil {
			t.Fatal(e)
		}
		defer l.Close()
		done := make(chan error, 1)
		go func() {
			raw, e := l.Accept()
			if e != nil {
				done <- e
				return
			}
			_, e = rc3ServeOne(raw, l, cfg, auth, ca, server, func([]byte) error {
				if fail {
					return fmt.Errorf("mock install failure")
				}
				return nil
			})
			done <- e
		}()
		raw, e := net.DialTimeout("tcp", l.Addr().String(), time.Second)
		if e != nil {
			t.Fatal(e)
		}
		_, key, e := pairingExchange(raw, p)
		clear(key)
		serverErr := <-done
		if (e != nil) != fail || (serverErr != nil) != fail {
			t.Fatalf("unexpected result: %v / %v", e, serverErr)
		}
	}
}
