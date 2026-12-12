package main

import "testing"

func TestRC364ControlPort(t *testing.T) {
	tests := []struct {
		tunnel int
		ports  []int
		want   int
		fail   bool
	}{
		{7070, []int{8080}, 7071, false},
		{7070, []int{8080, 9090}, 7071, false},
		{7070, []int{7071}, 0, true},
		{65535, []int{8080}, 0, true},
		{65534, []int{8080}, 65535, false},
		{22, []int{8080}, 0, true},
		{0, nil, 0, true},
	}

	for _, tc := range tests {
		got, err := rc364ControlPort(tc.tunnel, tc.ports)

		if (err != nil) != tc.fail || got != tc.want {
			t.Fatalf(
				"tunnel=%d got=%d err=%v",
				tc.tunnel, got, err,
			)
		}
	}
}
