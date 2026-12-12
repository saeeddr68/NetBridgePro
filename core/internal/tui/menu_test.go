package tui

import (
	"bytes"
	"strings"
	"testing"
)

func TestMenuExit(t *testing.T) {
	var out bytes.Buffer
	code := Run(strings.NewReader("0\n"), &out, "test", false)

	if code != 0 {
		t.Fatalf("unexpected exit code: %d", code)
	}

	if !strings.Contains(out.String(), "NETBRIDGE PRO") {
		t.Fatal("menu header missing")
	}

	if !strings.Contains(out.String(), "Goodbye") {
		t.Fatal("exit message missing")
	}
}

func TestSystemInformation(t *testing.T) {
	var out bytes.Buffer
	Run(strings.NewReader("1\n\n0\n"), &out, "test", false)

	if !strings.Contains(out.String(), "Architecture:") {
		t.Fatal("system information missing")
	}
}

func TestInvalidOption(t *testing.T) {
	var out bytes.Buffer
	Run(strings.NewReader("999\n0\n"), &out, "test", false)

	if !strings.Contains(out.String(), "Invalid option") {
		t.Fatal("invalid option was not handled")
	}
}

func TestComingSoon(t *testing.T) {
	var out bytes.Buffer
	Run(strings.NewReader("4\n\n0\n"), &out, "test", false)

	if !strings.Contains(out.String(), "Coming soon") {
		t.Fatal("unimplemented option was not identified")
	}
}

func TestEOF(t *testing.T) {
	var out bytes.Buffer

	if Run(strings.NewReader(""), &out, "test", false) != 0 {
		t.Fatal("EOF should exit cleanly")
	}
}

func TestColor(t *testing.T) {
	var out bytes.Buffer
	Run(strings.NewReader("0\n"), &out, "test", true)

	if !strings.Contains(out.String(), "\033[") {
		t.Fatal("ANSI color missing")
	}
}

func TestNoColor(t *testing.T) {
	var out bytes.Buffer
	Run(strings.NewReader("0\n"), &out, "test", false)

	if strings.Contains(out.String(), "\033[") {
		t.Fatal("unexpected ANSI escape")
	}
}

func TestServiceStatus(t *testing.T) {
	var out bytes.Buffer
	Run(strings.NewReader("2\n\n0\n"), &out, "test", false)

	if !strings.Contains(out.String(), "SERVICE STATUS") {
		t.Fatal("service status missing")
	}
}

func TestExitAlias(t *testing.T) {
	var out bytes.Buffer

	if Run(strings.NewReader("EXIT\n"), &out, "test", false) != 0 {
		t.Fatal("exit alias failed")
	}

	if !strings.Contains(out.String(), "Goodbye") {
		t.Fatal("exit alias not recognized")
	}
}
