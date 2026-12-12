package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func managedEditorRequest(
	action portEditAction,
) portEditRequest {
	return portEditRequest{
		Action:      action,
		Name:        "extra",
		NodeID:      "foreign-01",
		IranPort:    9443,
		ForeignPort: 443,
	}
}

func managedEditorPair() ([]byte, []byte) {
	iran := []byte(managedIranFixture)

	foreign := []byte(strings.Replace(
		managedIranFixture,
		`"role":"server"`,
		`"role":"client"`, 1,
	))

	foreign = bytes.ReplaceAll(
		foreign,
		[]byte(`"listen":":7070"`),
		[]byte(`"remote":"192.0.2.10:7070"`),
	)

	foreign = bytes.ReplaceAll(
		foreign,
		[]byte(`"listen":":8443"`),
		[]byte(`"listen":""`),
	)

	foreign = bytes.ReplaceAll(
		foreign,
		[]byte(`"listen":":2096"`),
		[]byte(`"listen":""`),
	)

	return iran, foreign
}

func TestManagedEditorAddPair(t *testing.T) {
	iran, foreign := managedEditorPair()

	beforeIran := bytes.Clone(iran)
	beforeForeign := bytes.Clone(foreign)

	nextIran, nextForeign, err := prepareManagedPortPair(
		iran, foreign,
		managedEditorRequest(portEditAdd),
	)

	if err != nil {
		t.Fatal(err)
	}

	a, err := parseManagedPorts(nextIran)

	if err != nil {
		t.Fatal(err)
	}

	b, err := parseManagedPorts(nextForeign)

	if err != nil {
		t.Fatal(err)
	}

	if len(a.Rows) != 3 ||
		len(b.Rows) != 3 ||
		a.Rows[2].IranPort != 9443 ||
		b.Rows[2].IranPort != 0 ||
		b.Rows[2].ForeignPort != 443 {
		t.Fatal("incorrect mapping addition")
	}

	if !bytes.Equal(iran, beforeIran) ||
		!bytes.Equal(foreign, beforeForeign) {
		t.Fatal("original configuration modified")
	}
}

func TestManagedEditorUpdatePair(t *testing.T) {
	iran, foreign := managedEditorPair()

	request := managedEditorRequest(portEditUpdate)
	request.Name = "web"
	request.ForeignPort = 8080

	a, b, err := prepareManagedPortPair(
		iran, foreign, request,
	)

	if err != nil {
		t.Fatal(err)
	}

	left, err := parseManagedPorts(a)

	if err != nil {
		t.Fatal(err)
	}

	right, err := parseManagedPorts(b)

	if err != nil {
		t.Fatal(err)
	}

	if left.Rows[0].IranPort != 9443 ||
		left.Rows[0].ForeignPort != 8080 ||
		right.Rows[0].ForeignPort != 8080 {
		t.Fatal("incorrect mapping update")
	}
}

func TestManagedEditorRemovePair(t *testing.T) {
	iran, foreign := managedEditorPair()

	request := portEditRequest{
		Action: portEditRemove,
		Name:   "panel",
	}

	a, b, err := prepareManagedPortPair(
		iran, foreign, request,
	)

	if err != nil {
		t.Fatal(err)
	}

	left, err := parseManagedPorts(a)

	if err != nil {
		t.Fatal(err)
	}

	right, err := parseManagedPorts(b)

	if err != nil {
		t.Fatal(err)
	}

	if len(left.Rows) != 1 ||
		len(right.Rows) != 1 ||
		left.Rows[0].Name != "web" {
		t.Fatal("incorrect mapping removal")
	}
}

func TestManagedEditorReject(t *testing.T) {
	cases := []portEditRequest{
		{
			Action: "invalid",
			Name:   "extra",
		},
		{
			Action:      portEditAdd,
			Name:        "../bad",
			NodeID:      "foreign-01",
			IranPort:    9443,
			ForeignPort: 443,
		},
		{
			Action:      portEditAdd,
			Name:        "web",
			NodeID:      "foreign-01",
			IranPort:    9443,
			ForeignPort: 443,
		},
		{
			Action:      portEditAdd,
			Name:        "extra",
			NodeID:      "foreign-01",
			IranPort:    7070,
			ForeignPort: 443,
		},
		{
			Action:      portEditAdd,
			Name:        "extra",
			NodeID:      "foreign-01",
			IranPort:    8443,
			ForeignPort: 443,
		},
		{
			Action:      portEditAdd,
			Name:        "extra",
			NodeID:      "foreign-01",
			IranPort:    0,
			ForeignPort: 443,
		},
		{
			Action:      portEditUpdate,
			Name:        "web",
			NodeID:      "foreign-02",
			IranPort:    9443,
			ForeignPort: 443,
		},
		{
			Action: portEditRemove,
			Name:   "missing",
		},
	}

	for _, request := range cases {
		iran, foreign := managedEditorPair()

		a, b, err := prepareManagedPortPair(
			iran, foreign, request,
		)

		if err == nil || a != nil || b != nil {
			t.Fatalf(
				"invalid request accepted: %+v",
				request,
			)
		}
	}
}

func TestManagedEditorLastMapping(t *testing.T) {
	_, err := editManagedPortConfig(
		[]byte(managedForeignFixture),
		portEditRequest{
			Action: portEditRemove,
			Name:   "web",
		},
	)

	if err == nil {
		t.Fatal("last mapping removed")
	}
}

func TestManagedEditorPairMismatch(t *testing.T) {
	iran, foreign := managedEditorPair()

	foreign = bytes.Replace(
		foreign,
		[]byte("127.0.0.1:443"),
		[]byte("127.0.0.1:8080"),
		1,
	)

	a, b, err := prepareManagedPortPair(
		iran, foreign,
		managedEditorRequest(portEditAdd),
	)

	if err == nil || a != nil || b != nil {
		t.Fatal("inconsistent pair accepted")
	}
}

func TestManagedEditorPreservesFields(t *testing.T) {
	data := strings.Replace(
		managedIranFixture,
		`"role":"server"`,
		`"role":"server","tls":{"ca_file":"/etc/netbridge/ca.crt"}`,
		1,
	)

	data = strings.Replace(
		data,
		`"listen":":8443"`,
		`"listen":"127.0.0.1:8443"`,
		1,
	)

	data = strings.Replace(
		data,
		"127.0.0.1:443",
		"[::1]:443",
		1,
	)

	request := managedEditorRequest(portEditUpdate)
	request.Name = "web"

	next, err := editManagedPortConfig(
		[]byte(data), request,
	)

	if err != nil {
		t.Fatal(err)
	}

	var before, after map[string]json.RawMessage

	if err := json.Unmarshal(
		[]byte(data), &before,
	); err != nil {
		t.Fatal(err)
	}

	if err := json.Unmarshal(
		next, &after,
	); err != nil {
		t.Fatal(err)
	}

	var x, y bytes.Buffer

	if err := json.Compact(&x, before["tls"]); err != nil {
		t.Fatal(err)
	}

	if err := json.Compact(&y, after["tls"]); err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(x.Bytes(), y.Bytes()) {
		t.Fatal("TLS configuration modified")
	}

	inventory, err := parseManagedPorts(next)

	if err != nil {
		t.Fatal(err)
	}

	if inventory.Rows[0].ListenAddress !=
		"127.0.0.1:9443" ||
		inventory.Rows[0].TargetAddress !=
			"[::1]:443" {
		t.Fatal("existing endpoint hosts modified")
	}
}
