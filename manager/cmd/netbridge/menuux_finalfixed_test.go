package main

import (
	"bufio"
	"bytes"
	"net"
	"strconv"
	"strings"
	"testing"
)

func menuUXFixedInventory() managedPortInventory {
	return managedPortInventory{
		Role:       "Client",
		TunnelPort: 8080,
		Rows: []managedPortRow{
			{
				IranPort:      8443,
				ForeignPort:   8443,
				TargetAddress: "127.0.0.1:8443",
			},
			{
				IranPort:      2096,
				ForeignPort:   2096,
				TargetAddress: "127.0.0.1:2096",
			},
			{
				IranPort:      2053,
				ForeignPort:   2053,
				TargetAddress: "127.0.0.1:2053",
			},
		},
	}
}

func menuUXFixedReader() (managedPortInventory, error) {
	return menuUXFixedInventory(), nil
}

func TestMenuUXFixedMainSpacing(t *testing.T) {
	var original bytes.Buffer
	var updated bytes.Buffer

	printReleaseMenuOriginal(&original)
	printReleaseMenu(&updated)

	clean := func(s string) string {
		var lines []string

		for _, line := range strings.Split(s, "\n") {
			if strings.TrimSpace(line) != "" {
				lines = append(lines, line)
			}
		}

		return strings.Join(lines, "\n")
	}

	if clean(original.String()) !=
		clean(updated.String()) {
		t.Fatal("original menu content changed")
	}

	count := 0

	lines := strings.Split(updated.String(), "\n")

	for i, line := range lines {
		plain := menuUXANSI.ReplaceAllString(line, "")

		if !menuUXOption.MatchString(plain) {
			continue
		}

		count++

		if i == 0 ||
			strings.TrimSpace(lines[i-1]) != "" {
			t.Fatal("missing menu spacing:", line)
		}
	}

	if count != 11 {
		t.Fatalf("unexpected menu count: %d", count)
	}
}

func TestMenuUXFixedANSI(t *testing.T) {
	original :=
		"\x1b[36m01\x1b[0m Install Tunnel\n" +
			"\x1b[32m08 Smart Update Center\x1b[0m\n" +
			"\x1b[31m10 Uninstall Center\x1b[0m\n" +
			"Select an option: "

	updated := menuUXSpaceMain(original)

	for _, line := range strings.Split(original, "\n") {
		if !strings.Contains(updated, line) {
			t.Fatal("ANSI or text changed")
		}
	}

	if !strings.HasSuffix(
		updated, "Select an option: ",
	) {
		t.Fatal("prompt ending changed")
	}
}

func TestMenuUXFixedSelection(t *testing.T) {
	inv := menuUXFixedInventory()

	cases := []struct {
		name     string
		input    string
		index    int
		selected bool
		invalid  int
	}{
		{"row1", "01\n", 0, true, 0},
		{"row2", "02\n", 1, true, 0},
		{"row3", "03\n", 2, true, 0},
		{"actual1", "8443\n", 0, true, 0},
		{"actual2", "2096\n", 1, true, 0},
		{"actual3", "2053\n", 2, true, 0},
		{"retry", "443\n8443\n", 0, true, 1},
		{"multiple", "abc\n99999\n02\n", 1, true, 2},
		{"empty", "\n03\n", 2, true, 0},
		{"empty-many", "\n \n\n02\n", 1, true, 0},
		{"negative", "-1\n02\n", 1, true, 1},
		{"back", "00\n", -1, false, 0},
		{"empty-back", "\n00\n", -1, false, 0},
		{"retry-back", "443\n00\n", -1, false, 1},
		{"eof", "", -1, false, 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer

			index, selected := rc363SelectTestPort(
				bufio.NewScanner(
					strings.NewReader(tc.input),
				),
				&out,
				inv.Rows,
			)

			if index != tc.index ||
				selected != tc.selected {
				t.Fatalf(
					"index=%d selected=%v",
					index, selected,
				)
			}

			if strings.Count(
				out.String(),
				"Invalid port selection.",
			) != tc.invalid {
				t.Fatal(
					"unexpected invalid count:",
					out.String(),
				)
			}

			if strings.Contains(
				out.String(), "Press ENTER",
			) {
				t.Fatal("unexpected pause")
			}
		})
	}
}

func TestMenuUXFixedBack(t *testing.T) {
	cases := []string{
		"00\nNEXT\n",
		"\n00\nNEXT\n",
		"02\n00\n00\nNEXT\n",
		"02\n443\n00\n00\nNEXT\n",
		"02\n\n00\n00\nNEXT\n",
		"99\n00\nNEXT\n",
	}

	for _, input := range cases {
		scanner := bufio.NewScanner(
			strings.NewReader(input),
		)

		var out bytes.Buffer

		rc363TestPorts(
			scanner,
			&out,
			menuUXFixedReader,
		)

		if !scanner.Scan() ||
			scanner.Text() != "NEXT" {
			t.Fatal("extra input consumed:", input)
		}

		if strings.Contains(
			out.String(), "Press ENTER",
		) {
			t.Fatal("unexpected Back pause:", input)
		}

		if strings.Contains(
			out.String(), "PORT TEST RESULTS",
		) {
			t.Fatal("cancelled test executed")
		}
	}
}

func TestMenuUXFixedEmptyInput(t *testing.T) {
	scanner := bufio.NewScanner(
		strings.NewReader(
			"\n\n02\n\n \n00\n\n00\nNEXT\n",
		),
	)

	var out bytes.Buffer

	rc363TestPorts(
		scanner, &out, menuUXFixedReader,
	)

	if strings.Contains(
		out.String(), "Invalid",
	) {
		t.Fatal("empty input reported as invalid")
	}

	if !scanner.Scan() ||
		scanner.Text() != "NEXT" {
		t.Fatal("empty input changed navigation")
	}
}

func TestMenuUXFixedParentBack(t *testing.T) {
	saved := releaseLivePortCall
	defer func() { releaseLivePortCall = saved }()

	releaseLivePortCall = func(
		req controlIPCRequest,
	) (controlIPCResponse, error) {
		if req.Action != "status" {
			t.Fatal("unexpected control operation")
		}

		return controlIPCResponse{
			Version:   1,
			OK:        true,
			Role:      "Client",
			Connected: false,
		}, nil
	}

	scanner := bufio.NewScanner(
		strings.NewReader("04\n00\n00\nNEXT\n"),
	)

	var out bytes.Buffer

	releasePortsMenu(
		scanner, &out, menuUXFixedReader,
	)

	if !scanner.Scan() ||
		scanner.Text() != "NEXT" {
		t.Fatal("parent menu consumed extra input")
	}

	if strings.Contains(
		out.String(), "Press ENTER",
	) {
		t.Fatal("redundant parent pause")
	}

	for _, option := range []string{
		"01. Add Port\n",
		"02. Edit Port\n",
		"03. Remove Port\n",
		"04. Test Ports\n",
		"05. Refresh Status\n",
		"00. Back\n",
	} {
		if !strings.Contains(out.String(), option) {
			t.Fatal("missing compact menu option:", option)
		}

		if strings.Contains(out.String(), option+"\n") {
			t.Fatal("unexpected submenu spacing:", option)
		}
	}
}

func TestMenuUXFixedLocalTCP(t *testing.T) {
	listener, err := net.Listen(
		"tcp", "127.0.0.1:0",
	)

	if err != nil {
		t.Fatal(err)
	}

	defer listener.Close()

	port := listener.Addr().(*net.TCPAddr).Port

	inv := managedPortInventory{
		Role:       "Client",
		TunnelPort: 8080,
		Rows: []managedPortRow{
			{
				IranPort:      port,
				ForeignPort:   port,
				TargetAddress: listener.Addr().String(),
			},
		},
	}

	scanner := bufio.NewScanner(
		strings.NewReader(
			"02\n\n65536\n" +
				strconv.Itoa(port) +
				"\ninvalid\n\n00\nNEXT\n",
		),
	)

	var out bytes.Buffer

	rc363TestPorts(
		scanner,
		&out,
		func() (managedPortInventory, error) {
			return inv, nil
		},
	)

	if !scanner.Scan() ||
		scanner.Text() != "NEXT" {
		t.Fatal("test result pause failed")
	}

	for _, expected := range []string{
		"[PASS] Local TCP connect",
		"TCP checks passed: 1/1",
		"TCP checks failed: 0/1",
		"Elapsed:",
		"Remote tunnel path: NOT VERIFIED",
		"Application traffic: NOT VERIFIED",
		"Press ENTER to return to menu",
	} {
		if !strings.Contains(out.String(), expected) {
			t.Fatal("missing test result:", expected)
		}
	}

	if strings.Count(
		out.String(), "Invalid port selection.",
	) != 1 {
		t.Fatal("incorrect invalid input count")
	}
}

func TestMenuUXFixedTCPFailure(t *testing.T) {
	inv := managedPortInventory{
		Role:       "Client",
		TunnelPort: 8080,
		Rows: []managedPortRow{
			{
				IranPort:      8443,
				ForeignPort:   8443,
				TargetAddress: "invalid-address",
			},
		},
	}

	var out bytes.Buffer

	rc363TestPorts(
		bufio.NewScanner(
			strings.NewReader("01\n\n00\n"),
		),
		&out,
		func() (managedPortInventory, error) {
			return inv, nil
		},
	)

	if !strings.Contains(
		out.String(), "TCP checks failed: 1/1",
	) {
		t.Fatal("failure result missing")
	}

	if strings.Contains(
		out.String(), "[PASS] Local TCP connect",
	) {
		t.Fatal("false TCP success")
	}
}

func TestMenuUXFixedCompactSubmenus(t *testing.T) {
	var out bytes.Buffer

	scanner := bufio.NewScanner(
		strings.NewReader("02\n00\n00\nNEXT\n"),
	)

	rc363TestPorts(
		scanner,
		&out,
		menuUXFixedReader,
	)

	text := out.String()

	expected := []string{
		"01. Test All Ports\n" +
			"02. Test Single Port\n" +
			"00. Back\n",

		"01. Client port 8443\n" +
			"02. Client port 2096\n" +
			"03. Client port 2053\n" +
			"00. Back\n",
	}

	for _, block := range expected {
		if !strings.Contains(text, block) {
			t.Fatal(
				"submenu is not compact:",
				block,
			)
		}
	}

	if strings.Contains(text, "Press ENTER") {
		t.Fatal("redundant Back pause")
	}

	if !scanner.Scan() ||
		scanner.Text() != "NEXT" {
		t.Fatal("navigation changed")
	}
}
