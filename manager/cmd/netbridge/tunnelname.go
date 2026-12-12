package main

import (
	"bufio"
	"fmt"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"
)

const tunnelNameFile = "tunnel-name"

func promptTunnelName(scanner *bufio.Scanner, out io.Writer) (string, bool) {
	for {
		fmt.Fprint(out, "Tunnel name (Enter to skip): ")

		if !scanner.Scan() {
			return "", false
		}

		name := strings.TrimSpace(scanner.Text())

		if name == "" {
			return "", true
		}

		if err := validateTunnelName(name); err != nil {
			fmt.Fprintln(out, "[WARN]", err)
			continue
		}

		return name, true
	}
}

func validateTunnelName(name string) error {
	if !utf8.ValidString(name) {
		return fmt.Errorf("invalid UTF-8 tunnel name")
	}

	if name != strings.TrimSpace(name) {
		return fmt.Errorf("invalid surrounding whitespace")
	}

	n := utf8.RuneCountInString(name)

	if n < 1 || n > 32 {
		return fmt.Errorf("tunnel name must contain 1-32 characters")
	}

	for _, r := range name {
		if unicode.IsLetter(r) ||
			unicode.IsNumber(r) ||
			unicode.IsMark(r) ||
			r == ' ' || r == '-' || r == '_' {
			continue
		}

		return fmt.Errorf("unsupported tunnel name character")
	}

	return nil
}

func formatTunnelRole(role, name string) string {
	role = strings.ToUpper(role)

	if validateTunnelName(name) != nil {
		return role
	}

	return role + " (" + name + ")"
}
