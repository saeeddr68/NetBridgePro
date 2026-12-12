package main

import "testing"

func TestControlServiceSettingsValid(t *testing.T) {
	server, err := parseControlServiceSettings(
		[]string{"server", "127.0.0.1:9443"},
	)

	if err != nil ||
		server.role != "Server" ||
		server.address != "127.0.0.1:9443" {
		t.Fatal("valid server settings rejected")
	}

	client, err := parseControlServiceSettings(
		[]string{"client", "192.0.2.10:9443"},
	)

	if err != nil ||
		client.role != "Client" ||
		client.serverName != "192.0.2.10" {
		t.Fatal("valid client settings rejected")
	}
}

func TestControlServiceSettingsInvalid(t *testing.T) {
	cases := [][]string{
		nil,
		{"server"},
		{"unknown", "127.0.0.1:9443"},
		{"server", "0.0.0.0:9443"},
		{"server", "224.0.0.1:9443"},
		{"server", "127.0.0.1:22"},
		{"client", "127.0.0.1:65536"},
		{"client", "example.com:9443"},
		{"client", "invalid"},
		{"client", "127.0.0.1:abc"},
	}

	for _, args := range cases {
		if _, err := parseControlServiceSettings(
			args,
		); err == nil {
			t.Fatalf("unsafe settings accepted: %v", args)
		}
	}
}

func TestControlServiceMissingPKI(t *testing.T) {
	settings := controlServiceSettings{
		role: "Server",
	}

	if _, err := controlServiceLoadTLS(
		t.TempDir(), settings,
	); err == nil {
		t.Fatal("missing credentials accepted")
	}
}
