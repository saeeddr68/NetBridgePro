package main

import (
	"strings"
	"testing"
)

func TestControlIPCProtocol(t *testing.T) {
	tests := []struct {
		input string
		valid bool
	}{
		{`{"version":1,"action":"status"}`, true},
		{`{"version":2,"action":"status"}`, false},
		{`{"version":1,"action":"apply"}`, false},
		{`{"version":1,"action":"commit"}`, false},
		{`{"version":1,"action":"status","action":"apply"}`, false},
		{`{"version":1,"action":"status"} {}`, false},
		{`[]`, false},
		{``, false},
		{strings.Repeat("x", controlIPCMax+1), false},
	}

	for _, test := range tests {
		var req controlIPCRequest

		err := controlIPCDecode(
			strings.NewReader(test.input),
			&req,
		)

		if err == nil {
			err = controlIPCValidate(req)
		}

		if (err == nil) != test.valid {
			t.Fatalf("unexpected result: %v", err)
		}
	}
}
