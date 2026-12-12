package main

import (
	"bufio"
	"bytes"
	"fmt"
	"strings"
	"testing"
)

const managedIranFixture = `{
    "role":"server",
    "mode":"mux",
    "transport":"tcp-tls",
    "listen":":7070",
    "mappings":[
        {
            "name":"web",
            "node_id":"foreign-01",
            "protocol":"tcp",
            "listen":":8443",
            "target":"127.0.0.1:443"
        },
        {
            "name":"panel",
            "node_id":"foreign-01",
            "protocol":"tcp",
            "listen":":2096",
            "target":"127.0.0.1:2053"
        }
    ]
}`

const managedForeignFixture = `{
    "role":"client",
    "mode":"mux",
    "transport":"tcp-tls",
    "remote":"192.0.2.10:7070",
    "mappings":[
        {
            "name":"web",
            "node_id":"foreign-01",
            "protocol":"tcp",
            "listen":"",
            "target":"127.0.0.1:443"
        }
    ]
}`

func TestManagedPortsIran(t *testing.T) {
	result, err := parseManagedPorts(
		[]byte(managedIranFixture),
	)

	if err != nil {
		t.Fatal(err)
	}

	if result.Role != "Server" ||
		result.TunnelPort != 7070 ||
		len(result.Rows) != 2 {
		t.Fatal("incorrect Iran inventory")
	}

	if result.Rows[0].IranPort != 8443 ||
		result.Rows[0].ForeignPort != 443 ||
		result.Rows[1].IranPort != 2096 ||
		result.Rows[1].ForeignPort != 2053 {
		t.Fatal("incorrect port mapping")
	}
}

func TestManagedPortsForeign(t *testing.T) {
	result, err := parseManagedPorts(
		[]byte(managedForeignFixture),
	)

	if err != nil {
		t.Fatal(err)
	}

	if result.Role != "Client" ||
		result.TunnelPort != 7070 ||
		len(result.Rows) != 1 ||
		result.Rows[0].IranPort != 0 ||
		result.Rows[0].ForeignPort != 443 {
		t.Fatal("incorrect foreign inventory")
	}

	var out bytes.Buffer

	printManagedPorts(&out, result)

	if !strings.Contains(out.String(), "Unknown") {
		t.Fatal("unknown remote port was not reported")
	}
}

func TestManagedPortsInvalid(t *testing.T) {
	cases := map[string]string{
		"empty":        "",
		"invalid JSON": "{",
		"trailing":     managedIranFixture + "{}",

		"duplicate port": strings.Replace(
			managedIranFixture, ":2096", ":8443", 1,
		),

		"tunnel conflict": strings.Replace(
			managedIranFixture, ":8443", ":7070", 1,
		),

		"duplicate name": strings.Replace(
			managedIranFixture, `"panel"`, `"web"`, 1,
		),

		"zero port": strings.Replace(
			managedIranFixture, ":8443", ":0", 1,
		),

		"large port": strings.Replace(
			managedIranFixture, ":8443", ":65536", 1,
		),

		"external target": strings.Replace(
			managedIranFixture,
			"127.0.0.1:443",
			"192.0.2.1:443", 1,
		),

		"unsupported protocol": strings.Replace(
			managedIranFixture, `"tcp"`, `"udp"`, 1,
		),

		"unsupported role": strings.Replace(
			managedIranFixture, `"server"`, `"other"`, 1,
		),

		"unsupported mode": strings.Replace(
			managedIranFixture, `"mux"`, `"legacy"`, 1,
		),

		"foreign listen": strings.Replace(
			managedForeignFixture,
			`"listen":""`,
			`"listen":":8443"`, 1,
		),
	}

	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := parseManagedPorts(
				[]byte(data),
			); err == nil {
				t.Fatal("invalid configuration accepted")
			}
		})
	}
}

func TestManagedPortsIPv6(t *testing.T) {
	data := strings.Replace(
		managedIranFixture,
		"127.0.0.1:443",
		"[::1]:443", 1,
	)

	result, err := parseManagedPorts([]byte(data))

	if err != nil {
		t.Fatal(err)
	}

	if result.Rows[0].ForeignPort != 443 {
		t.Fatal("incorrect IPv6 target port")
	}
}

func TestManagedPortsSizeLimit(t *testing.T) {
	data := make([]byte, managedMaxConfigSize+1)

	if _, err := parseManagedPorts(data); err == nil {
		t.Fatal("oversized configuration accepted")
	}
}

func TestManagedPortsMenu(t *testing.T) {
	var out bytes.Buffer
	calls := 0

	read := func() (managedPortInventory, error) {
		calls++

		return parseManagedPorts(
			[]byte(managedIranFixture),
		)
	}

	portManagementMenu(
		bufio.NewScanner(
			strings.NewReader("\u06f0\u06f1\n00\n"),
		),
		&out,
		read,
	)

	if calls != 1 {
		t.Fatal("unexpected inventory read count")
	}

	for _, value := range []string{
		"8443", "2096", "443", "2053",
		"Configured ports only.",
		"Live connectivity: not verified.",
	} {
		if !strings.Contains(out.String(), value) {
			t.Fatalf("missing output: %s", value)
		}
	}
}

func TestManagedPortsMenuFailure(t *testing.T) {
	var out bytes.Buffer

	portManagementMenu(
		bufio.NewScanner(
			strings.NewReader("01\n00\n"),
		),
		&out,
		func() (managedPortInventory, error) {
			return managedPortInventory{},
				fmt.Errorf("injected read failure")
		},
	)

	if !strings.Contains(
		out.String(),
		"Unable to read ports:",
	) {
		t.Fatal("read failure not displayed")
	}
}

func TestManagedPortsMenuBack(t *testing.T) {
	var out bytes.Buffer

	portManagementMenu(
		bufio.NewScanner(
			strings.NewReader("00\n"),
		),
		&out,
		func() (managedPortInventory, error) {
			t.Fatal("unexpected inventory read")
			return managedPortInventory{}, nil
		},
	)
}
