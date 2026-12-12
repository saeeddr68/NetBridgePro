package main

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
)

func multiPortGeneratorTemplate(role string) []byte {
	common := `{
        "role":"%s",
        "mode":"mux",
        "transport":"tcp-tls",
        "tls":{
            "ca_file":"/etc/netbridge/ca.crt",
            "cert_file":"/etc/netbridge/node.crt",
            "key_file":"/etc/netbridge/node.key"
        },
        %s,
        "mappings":[{
            "name":"tcp-main",
            "node_id":"foreign-01",
            "protocol":"tcp",
            "listen":"%s",
            "target":"127.0.0.1:8443"
        }]
    }`

	endpoint := `"listen":":8080",
        "nodes":[{"id":"foreign-01","enabled":true}]`

	listen := ":8443"

	if role == "client" {
		endpoint = `"remote":"192.0.2.1:8080",
            "node_id":"foreign-01"`
		listen = ""
	}

	return []byte(fmt.Sprintf(common, role, endpoint, listen))
}

func TestMultiPortGeneratorBothRoles(t *testing.T) {
	ports := []int{8443, 443, 2096}

	for _, role := range []string{"server", "client"} {
		t.Run(role, func(t *testing.T) {
			original := multiPortGeneratorTemplate(role)

			result, err := expandMultiPortConfig(
				original, role, 8080, ports,
			)
			if err != nil {
				t.Fatal(err)
			}

			var before, after map[string]json.RawMessage

			if err := json.Unmarshal(original, &before); err != nil {
				t.Fatal(err)
			}

			if err := json.Unmarshal(result, &after); err != nil {
				t.Fatal(err)
			}

			var mappings []multiPortMapping

			if err := json.Unmarshal(after["mappings"], &mappings); err != nil {
				t.Fatal(err)
			}

			if len(mappings) != len(ports) {
				t.Fatal("wrong mapping count")
			}

			for i, port := range ports {
				m := mappings[i]

				if m.Name != fmt.Sprintf("tcp-%d", port) ||
					m.Target != fmt.Sprintf("127.0.0.1:%d", port) ||
					m.NodeID != "foreign-01" ||
					m.Protocol != "tcp" {
					t.Fatalf("invalid mapping: %+v", m)
				}

				expected := ""
				if role == "server" {
					expected = fmt.Sprintf(":%d", port)
				}

				if m.Listen != expected {
					t.Fatal("wrong listener")
				}
			}

			delete(before, "mappings")
			delete(after, "mappings")

			var a, b map[string]any

			rawA, _ := json.Marshal(before)
			rawB, _ := json.Marshal(after)

			if err := json.Unmarshal(rawA, &a); err != nil {
				t.Fatal(err)
			}

			if err := json.Unmarshal(rawB, &b); err != nil {
				t.Fatal(err)
			}

			if !reflect.DeepEqual(a, b) {
				t.Fatal("non-mapping configuration changed")
			}
		})
	}
}

func TestMultiPortGeneratorRejected(t *testing.T) {
	data := multiPortGeneratorTemplate("server")

	cases := []struct {
		role   string
		tunnel int
		ports  []int
	}{
		{"server", 8080, nil},
		{"server", 8080, []int{443, 443}},
		{"server", 8080, []int{8080}},
		{"server", 8080, []int{65536}},
		{"server", 7070, []int{443}},
		{"client", 8080, []int{443}},
		{"unknown", 8080, []int{443}},
	}

	for i, tc := range cases {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			if _, err := expandMultiPortConfig(
				data, tc.role, tc.tunnel, tc.ports,
			); err == nil {
				t.Fatal("invalid configuration accepted")
			}
		})
	}

	for _, invalid := range [][]byte{
		nil,
		[]byte("{"),
		[]byte("null"),
		append(append([]byte(nil), data...), []byte("{}")...),
	} {
		if _, err := expandMultiPortConfig(
			invalid, "server", 8080, []int{443},
		); err == nil {
			t.Fatal("invalid JSON accepted")
		}
	}
}

func TestMultiPortGeneratorMaximum(t *testing.T) {
	ports := make([]int, multiPortLimit)

	for i := range ports {
		ports[i] = 10000 + i
	}

	for _, role := range []string{"server", "client"} {
		result, err := expandMultiPortConfig(
			multiPortGeneratorTemplate(role),
			role, 8080, ports,
		)
		if err != nil {
			t.Fatal(err)
		}

		var config struct {
			Mappings []multiPortMapping `json:"mappings"`
		}

		if err := json.Unmarshal(result, &config); err != nil {
			t.Fatal(err)
		}

		if len(config.Mappings) != multiPortLimit {
			t.Fatal("incorrect maximum mapping count")
		}
	}
}

func TestMultiPortGeneratorSingle(t *testing.T) {
	for _, role := range []string{"server", "client"} {
		result, err := expandMultiPortConfig(
			multiPortGeneratorTemplate(role),
			role, 8080, []int{8443},
		)
		if err != nil {
			t.Fatal(err)
		}

		var config struct {
			Mappings []multiPortMapping `json:"mappings"`
		}

		if err := json.Unmarshal(result, &config); err != nil {
			t.Fatal(err)
		}

		if len(config.Mappings) != 1 ||
			config.Mappings[0].Target != "127.0.0.1:8443" {
			t.Fatal("single port generation failed")
		}
	}
}
