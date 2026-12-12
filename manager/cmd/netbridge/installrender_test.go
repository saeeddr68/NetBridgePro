package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestNativeRenderBothRoles(t *testing.T) {
	for _, role := range []string{"iran", "foreign"} {
		t.Run(role, func(t *testing.T) {
			layout := nativeFlowLayout(t.TempDir())
			request := nativeFlowFixture(t, role)

			data, err := renderNativeConfig(
				request.Package.Files["config.json"],
				role,
				layout,
			)

			if err != nil {
				t.Fatal(err)
			}

			var config struct {
				TLS map[string]string `json:"tls"`
			}

			if err := json.Unmarshal(data, &config); err != nil {
				t.Fatal(err)
			}

			for key, name := range map[string]string{
				"ca_file":   "ca.crt",
				"cert_file": "node.crt",
				"key_file":  "node.key",
			} {
				expected := filepath.Join(
					layout.ConfigDir, name,
				)

				if config.TLS[key] != expected {
					t.Fatalf("incorrect TLS path: %s", key)
				}
			}

			unit, err := renderNativeUnit(role, layout)

			if err != nil {
				t.Fatal(err)
			}

			text := string(unit)

			if !strings.Contains(
				text, filepath.ToSlash(layout.CorePath),
			) {
				t.Fatal("incorrect core path")
			}

			if !strings.Contains(
				text,
				filepath.ToSlash(layout.ConfigDir)+"/config.json",
			) {
				t.Fatal("incorrect configuration path")
			}

			if strings.Contains(text, nativeConfigDir) ||
				strings.Contains(text, nativeCorePath) {
				t.Fatal("production path leaked into laboratory")
			}
		})
	}
}

func TestNativeRenderUnsafePath(t *testing.T) {
	root := t.TempDir()

	for _, name := range []string{
		"bad path",
		"bad%specifier",
		"bad$variable",
		"bad;command",
		"bad\nline",
	} {
		layout := nativeFlowLayout(root)
		layout.CorePath = filepath.Join(root, name)

		if _, err := renderNativeUnit(
			"iran", layout,
		); err == nil {
			t.Fatalf("unsafe path accepted: %q", name)
		}
	}
}

func TestNativeRenderProductionUnit(t *testing.T) {
	if filepath.Separator != '/' {
		t.Skip("Linux path semantics required")
	}

	layout := nativeInstallLayout{
		ConfigDir: nativeConfigDir,
		CorePath:  nativeCorePath,
	}

	for _, role := range []string{"iran", "foreign"} {
		original, err := nativeUnit(role)

		if err != nil {
			t.Fatal(err)
		}

		rendered, err := renderNativeUnit(role, layout)

		if err != nil {
			t.Fatal(err)
		}

		if string(original) != string(rendered) {
			t.Fatal("production unit changed")
		}
	}
}
