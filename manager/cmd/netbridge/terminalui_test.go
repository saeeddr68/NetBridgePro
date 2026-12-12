package main

import (
	"bufio"
	"bytes"
	"strings"
	"testing"
)

func TestRC33PairingPresentation(t *testing.T) {
	key := "NBP2-" + strings.Repeat("a", 102)
	var b bytes.Buffer
	uiPairingReady(&b, deploymentRequest{ServerIP: "192.0.2.1", TunnelPort: 7070, PublicPort: 8443, TargetPort: 8443}, key)
	if strings.Count(b.String(), key) != 1 || !strings.Contains(b.String(), "\n"+key+"\n") {
		t.Fatal("key formatting changed")
	}
	if strings.Contains(b.String(), "\x1b") {
		t.Fatal("plain output contains ANSI")
	}
	if oceanLine(key) != oceanGreen+key+oceanReset {
		t.Fatal("key color mismatch")
	}
	if !strings.Contains(b.String(), "[WAIT]") {
		t.Fatal("missing pending status")
	}
	var c bytes.Buffer
	uiContinue(bufio.NewScanner(strings.NewReader("\n")), &c)
	if !strings.Contains(c.String(), "Press ENTER") {
		t.Fatal("missing pause")
	}
}
