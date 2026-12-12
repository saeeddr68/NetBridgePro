package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestMenu(t *testing.T) {
	var out bytes.Buffer

	code := runMenu(
		strings.NewReader("07\n00\n"),
		&out,
	)

	if code != 0 {
		t.Fatal("unexpected exit code")
	}

	for _, label := range options {
		if !strings.Contains(out.String(), label) {
			t.Fatalf("missing menu option: %s", label)
		}
	}

	if !strings.Contains(out.String(), version) {
		t.Fatal("missing version")
	}
}

func TestNormalize(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"07", "07"},
		{"\u06F0\u06F7", "07"},
		{"\u0660\u0667", "07"},
		{" \u06F1\u0662 ", "12"},
		{"exit", "exit"},
		{"", ""},
		{"abc123", "abc123"},
	}

	for _, tc := range cases {
		if got := normalize(tc.input); got != tc.want {
			t.Fatalf(
				"normalize(%q) = %q; want %q",
				tc.input, got, tc.want,
			)
		}
	}
}

func TestAllUnicodeDigits(t *testing.T) {
	for i := rune(0); i <= 9; i++ {
		expected := string('0' + i)

		if normalize(string('\u06F0'+i)) != expected {
			t.Fatalf("Persian digit %d failed", i)
		}

		if normalize(string('\u0660'+i)) != expected {
			t.Fatalf("Arabic digit %d failed", i)
		}
	}
}

func TestExit(t *testing.T) {
	for _, value := range []string{
		"0",
		"00",
		"\u06F0\u06F0",
		"\u0660\u0660",
		"exit",
		"q",
	} {
		code := runMenu(
			strings.NewReader(value+"\n"),
			&bytes.Buffer{},
		)

		if code != 0 {
			t.Fatal("exit failed:", value)
		}
	}
}
