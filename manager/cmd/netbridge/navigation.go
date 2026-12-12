package main

import (
	"bufio"
	"fmt"
	"io"
	"strings"
)

func clearMenuScreen(out io.Writer) {
	if w, ok := out.(oceanWriter); ok {
		fmt.Fprint(w.out, "\x1b[2J\x1b[H")
	}
}
func sectionAgain(s *bufio.Scanner, out io.Writer) bool {
	for {
		uiRule(out)
		fmt.Fprintln(out, "01. Run again / Refresh\n00. Back to Main Menu")
		uiRule(out)
		fmt.Fprint(out, "Select an option: ")
		if !s.Scan() {
			return false
		}
		switch releaseMenuChoice(s.Text()) {
		case "00":
			return false
		case "01":
			return true
		default:
			fmt.Fprintln(out, "Invalid option.")
		}
	}
}
func serverRow(out io.Writer, label, value string) { fmt.Fprintf(out, "  %-16s : %s\n", label, value) }
func commandValue(run commandRunner, name string, args ...string) string {
	v, e := run(name, args...)
	if e != nil {
		return "Unavailable"
	}
	return strings.TrimSpace(v)
}
