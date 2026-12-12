package main

import (
	"strings"
	"testing"
	"time"
)

func TestCompactPairingRoundTrip(t *testing.T) {
	now := time.Now()
	for _, ip := range []string{"192.0.2.1", "2001:db8::1"} {
		p, e := newPairingKey(ip, 7070, 8443, strings.Repeat("ab", 32), now)
		if e != nil {
			t.Fatal(e)
		}
		s, e := compactPairingEncode(p, now)
		if e != nil {
			t.Fatal(e)
		}
		q, e := compactPairingDecode(s, now)
		if e != nil || q != p {
			t.Fatal("round trip failed", e)
		}
		if _, e = compactPairingDecode(s, now.Add(pairingTTL)); e == nil {
			t.Fatal("expired key accepted")
		}
		if _, e = compactPairingDecode(s+"!", now); e == nil {
			t.Fatal("invalid key accepted")
		}
	}
}
