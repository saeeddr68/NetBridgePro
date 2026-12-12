package main

import "testing"

func TestLivePortManagementLifecycle(t *testing.T) {
	iran, foreign := managedEditorPair()

	initial, err := parseManagedPorts(iran)
	if err != nil {
		t.Fatal(err)
	}

	used := map[int]bool{
		initial.TunnelPort: true,
	}

	for _, row := range initial.Rows {
		used[row.IranPort] = true
		used[row.ForeignPort] = true
	}

	ports := []int{}

	for p := 30000; p < 65535; p++ {
		if !used[p] {
			ports = append(ports, p)
		}

		if len(ports) == 2 {
			break
		}
	}

	if len(ports) != 2 {
		t.Fatal("no free test ports")
	}

	first, second := ports[0], ports[1]

	a, b, err := livePortPrepare(
		iran, foreign,
		livePortRequest{
			Action:  "add",
			NewPort: first,
		},
	)
	if err != nil {
		t.Fatal("add:", err)
	}

	inventory, err := parseManagedPorts(a)
	if err != nil {
		t.Fatal(err)
	}

	if len(inventory.Rows) != len(initial.Rows)+1 {
		t.Fatal("incorrect add count")
	}

	c, d, err := livePortPrepare(
		a, b,
		livePortRequest{
			Action:  "edit",
			OldPort: first,
			NewPort: second,
		},
	)
	if err != nil {
		t.Fatal("edit:", err)
	}

	inventory, err = parseManagedPorts(c)
	if err != nil {
		t.Fatal(err)
	}

	found := false

	for _, row := range inventory.Rows {
		if row.ForeignPort == first {
			t.Fatal("old port retained")
		}

		if row.ForeignPort == second {
			found = true
		}
	}

	if !found {
		t.Fatal("new port missing")
	}

	e, f, err := livePortPrepare(
		c, d,
		livePortRequest{
			Action:  "remove",
			OldPort: second,
		},
	)
	if err != nil {
		t.Fatal("remove:", err)
	}

	x, err := parseManagedPorts(e)
	if err != nil {
		t.Fatal(err)
	}

	y, err := parseManagedPorts(f)
	if err != nil {
		t.Fatal(err)
	}

	if len(x.Rows) != len(initial.Rows) {
		t.Fatal("incorrect final mapping count")
	}

	if err := verifyPortPair(x, y); err != nil {
		t.Fatal(err)
	}
}

func TestLivePortManagementRejectInvalid(t *testing.T) {
	iran, foreign := managedEditorPair()

	inventory, err := parseManagedPorts(iran)
	if err != nil {
		t.Fatal(err)
	}

	existing := inventory.Rows[0].ForeignPort

	requests := []livePortRequest{
		{Action: "unknown"},
		{Action: "add", NewPort: 0},
		{Action: "add", NewPort: 65536},
		{Action: "add", NewPort: existing},
		{Action: "add", NewPort: inventory.TunnelPort},
		{Action: "edit", OldPort: existing, NewPort: existing},
		{Action: "remove", OldPort: 0},
		{Action: "remove", OldPort: existing, NewPort: 12345},
	}

	for _, request := range requests {
		if _, _, err := livePortPrepare(
			iran, foreign, request,
		); err == nil {
			t.Fatalf("invalid request accepted: %+v", request)
		}
	}
}
