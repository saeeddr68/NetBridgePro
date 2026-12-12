package main

import (
	"bufio"
	"bytes"
	"io"
	"strings"
	"testing"
)

func TestSectionExplicitBack(t *testing.T) {
	var out bytes.Buffer
	calls := 0
	runReleaseMenu(strings.NewReader("05\n01\n00\n00\n"), &out, func(_ string, _ *bufio.Scanner, w io.Writer) { calls++; io.WriteString(w, "RESULT\n") }, nil)
	if calls != 2 || strings.Count(out.String(), "NETBRIDGE PRO") != 2 {
		t.Fatal(out.String())
	}
}
