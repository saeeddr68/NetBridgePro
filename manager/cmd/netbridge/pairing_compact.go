package main

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net"
	"strings"
	"time"
)

// NBP2 retains all 256 bits of both the token and certificate pin.
func compactPairingEncode(p pairingKey, now time.Time) (string, error) {
	if e := p.validate(now); e != nil {
		return "", e
	}
	ip := net.ParseIP(p.IP)
	if v := ip.To4(); v != nil {
		ip = v
	} else {
		ip = ip.To16()
	}
	if p.Expires < 0 || p.Expires > int64(^uint32(0)) {
		return "", fmt.Errorf("expiry out of range")
	}
	b := make([]byte, len(ip)+72)
	defer clear(b)
	copy(b, ip)
	o := len(ip)
	binary.BigEndian.PutUint16(b[o:], uint16(p.TunnelPort))
	binary.BigEndian.PutUint16(b[o+2:], uint16(p.ConfigPort))
	binary.BigEndian.PutUint32(b[o+4:], uint32(p.Expires))
	t, e := base64.RawURLEncoding.Strict().DecodeString(p.Token)
	if e != nil {
		return "", e
	}
	defer clear(t)
	copy(b[o+8:], t)
	f, e := hex.DecodeString(p.Fingerprint)
	if e != nil {
		return "", e
	}
	copy(b[o+40:], f)
	return "NBP2-" + base64.RawURLEncoding.EncodeToString(b), nil
}
func compactPairingDecode(s string, now time.Time) (pairingKey, error) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "NBP2-") {
		return decodePairingKey(s, now)
	}
	var p pairingKey
	if len(s) > 130 {
		return p, fmt.Errorf("invalid compact key")
	}
	b, e := base64.RawURLEncoding.Strict().DecodeString(s[5:])
	if e != nil {
		return p, fmt.Errorf("invalid compact key")
	}
	defer clear(b)
	o := len(b) - 72
	if o != 4 && o != 16 {
		return p, fmt.Errorf("invalid compact key length")
	}
	p = pairingKey{Version: 1, IP: net.IP(b[:o]).String(), TunnelPort: int(binary.BigEndian.Uint16(b[o:])), ConfigPort: int(binary.BigEndian.Uint16(b[o+2:])), Expires: int64(binary.BigEndian.Uint32(b[o+4:])), Token: base64.RawURLEncoding.EncodeToString(b[o+8 : o+40]), Fingerprint: hex.EncodeToString(b[o+40:])}
	return p, p.validate(now)
}
