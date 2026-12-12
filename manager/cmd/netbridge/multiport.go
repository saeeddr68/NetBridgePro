package main

import (
	"bufio"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"
)

const multiPortLimit = 256
const multiPortInputLimit = 4096

func validateMultiPorts(ports []int, tunnel int) error {
	if tunnel < 1 || tunnel > 65535 {
		return fmt.Errorf("invalid tunnel port")
	}

	if len(ports) == 0 {
		return fmt.Errorf("at least one client port is required")
	}

	if len(ports) > multiPortLimit {
		return fmt.Errorf("maximum %d client ports", multiPortLimit)
	}

	seen := make(map[int]struct{}, len(ports))

	for _, port := range ports {
		if port < 1 || port > 65535 {
			return fmt.Errorf("invalid client port: %d", port)
		}

		if port == tunnel {
			return fmt.Errorf(
				"port %d conflicts with tunnel port",
				port,
			)
		}

		if _, exists := seen[port]; exists {
			return fmt.Errorf("duplicate client port: %d", port)
		}

		seen[port] = struct{}{}
	}

	return nil
}

func parseMultiPorts(input string, tunnel int) ([]int, error) {
	if len(input) > multiPortInputLimit {
		return nil, fmt.Errorf("port input is too long")
	}

	input = strings.TrimSpace(input)

	if input == "" {
		return nil, fmt.Errorf("client ports are required")
	}

	// Reject empty comma-separated groups.
	// Whitespace within a group is allowed.

	groups := strings.Split(input, ",")
	ports := make([]int, 0)

	for _, group := range groups {
		fields := strings.Fields(group)

		if len(fields) == 0 {
			return nil, fmt.Errorf("empty port entry")
		}

		for _, field := range fields {
			if len(ports) >= multiPortLimit {
				return nil, fmt.Errorf(
					"maximum %d client ports",
					multiPortLimit,
				)
			}

			if len(field) > 5 {
				return nil, fmt.Errorf("invalid port length")
			}

			for _, r := range field {
				if r < '0' || r > '9' {
					return nil, fmt.Errorf(
						"ports must contain ASCII digits only",
					)
				}
			}

			port, err := strconv.Atoi(field)

			if err != nil {
				return nil, fmt.Errorf("invalid port number")
			}

			ports = append(ports, port)
		}
	}

	if err := validateMultiPorts(ports, tunnel); err != nil {
		return nil, err
	}

	return ports, nil
}

func formatMultiPorts(ports []int) string {
	values := make([]string, len(ports))

	for i, port := range ports {
		values[i] = strconv.Itoa(port)
	}

	return strings.Join(values, ",")
}

func promptMultiPorts(
	scanner *bufio.Scanner,
	out io.Writer,
	tunnel int,
	fallback int,
) ([]int, bool) {
	for {
		fmt.Fprintf(
			out,
			"Client ports [%d] (comma or space separated): ",
			fallback,
		)

		if !scanner.Scan() {
			return nil, false
		}

		input := strings.TrimSpace(scanner.Text())

		if input == "" {
			input = strconv.Itoa(fallback)
		}

		if input == "00" ||
			strings.EqualFold(input, "cancel") {
			return nil, false
		}

		invalidControl := false

		for _, r := range input {
			if unicode.IsControl(r) && r != '\t' {
				invalidControl = true
				break
			}
		}

		if invalidControl {
			fmt.Fprintln(out, "[FAIL] Invalid control character")
			continue
		}

		ports, err := parseMultiPorts(input, tunnel)

		if err != nil {
			fmt.Fprintln(out, "[FAIL]", err)
			continue
		}

		return ports, true
	}
}
