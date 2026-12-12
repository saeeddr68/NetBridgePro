package main

import (
	"bufio"
	"bytes"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestMultiPortValid(t *testing.T) {
	cases := []struct {
		input string
		want  []int
	}{
		{"8443", []int{8443}},
		{"8443,443,2096", []int{8443, 443, 2096}},
		{"8443 443 2096", []int{8443, 443, 2096}},
		{"8443, 443 2096", []int{8443, 443, 2096}},
		{" 8443 , 443 ", []int{8443, 443}},
		{"1,65535", []int{1, 65535}},
		{"8443\t443", []int{8443, 443}},
	}

	for _, tc := range cases {
		t.Run(tc.input, func(t *testing.T) {
			got, err := parseMultiPorts(tc.input, 8080)

			if err != nil {
				t.Fatal(err)
			}

			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v; want %v", got, tc.want)
			}
		})
	}
}

func TestMultiPortInvalid(t *testing.T) {
	cases := []string{
		"",
		" ",
		"0",
		"-1",
		"+443",
		"65536",
		"99999999999999999999",
		"abc",
		"443.5",
		"443,443",
		"443,00443",
		"8080",
		"8443,8080",
		"8443,,443",
		",8443",
		"8443,",
		"443;8443",
		"443/8443",
		"443:8443",
		"443\x00",
		"443\x1b",
		"\u06f4\u06f4\u06f3",
	}

	for _, input := range cases {
		t.Run(strconv.Quote(input), func(t *testing.T) {
			ports, err := parseMultiPorts(input, 8080)

			if err == nil || ports != nil {
				t.Fatalf("accepted invalid input: %q", input)
			}
		})
	}
}

func TestMultiPortMaximum(t *testing.T) {
	values := make([]string, multiPortLimit)

	for i := range values {
		values[i] = strconv.Itoa(10000 + i)
	}

	input := strings.Join(values, ",")

	ports, err := parseMultiPorts(input, 8080)

	if err != nil || len(ports) != multiPortLimit {
		t.Fatalf("maximum valid list rejected: %v", err)
	}

	if _, err := parseMultiPorts(
		input+",20000", 8080,
	); err == nil {
		t.Fatal("accepted excessive port count")
	}
}

func TestMultiPortInputLimit(t *testing.T) {
	if _, err := parseMultiPorts(
		strings.Repeat("1", 4097), 8080,
	); err == nil {
		t.Fatal("accepted oversized input")
	}
}

func TestMultiPortInvalidTunnel(t *testing.T) {
	for _, tunnel := range []int{0, -1, 65536} {
		if _, err := parseMultiPorts(
			"443", tunnel,
		); err == nil {
			t.Fatal("accepted invalid tunnel port")
		}
	}
}

func TestMultiPortRoundTrip(t *testing.T) {
	want := []int{8443, 443, 2096, 2053}

	encoded := formatMultiPorts(want)
	got, err := parseMultiPorts(encoded, 8080)

	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("round trip failed: %v %v", got, err)
	}
}

func TestMultiPortPrompt(t *testing.T) {
	cases := []struct {
		input string
		want  []int
		ok    bool
	}{
		{"\n", []int{8443}, true},
		{"443,2096\n", []int{443, 2096}, true},
		{"8080\n443\n", []int{443}, true},
		{"443,443\n8443\n", []int{8443}, true},
		{"00\n", nil, false},
		{"cancel\n", nil, false},
		{"", nil, false},
	}

	for _, tc := range cases {
		var out bytes.Buffer

		got, ok := promptMultiPorts(
			bufio.NewScanner(strings.NewReader(tc.input)),
			&out,
			8080,
			8443,
		)

		if ok != tc.ok || !reflect.DeepEqual(got, tc.want) {
			t.Fatalf(
				"input %q: got %v %v",
				tc.input, got, ok,
			)
		}
	}
}

func TestMultiPortDirectValidation(t *testing.T) {
	cases := [][]int{
		nil,
		{0},
		{-1},
		{65536},
		{8080},
		{443, 443},
	}

	for _, ports := range cases {
		if validateMultiPorts(ports, 8080) == nil {
			t.Fatalf("accepted invalid ports: %v", ports)
		}
	}
}
