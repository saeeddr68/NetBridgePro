package mvpconfig

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRuntimeModeJSON(t *testing.T) {
	original := runtimeModeTestConfig()

	cases := []struct {
		name     string
		mode     string
		expected string
		valid    bool
	}{
		{"default", "", ModeLegacy, true},
		{"legacy", ModeLegacy, ModeLegacy, true},
		{"mux", ModeMux, ModeMux, true},
		{"invalid", "invalid", "", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := original
			cfg.Mode = tc.mode

			data, err := json.Marshal(cfg)
			if err != nil {
				t.Fatal(err)
			}

			if tc.mode == "" &&
				strings.Contains(string(data), `"mode"`) {
				t.Fatal("default mode must be omitted")
			}

			var decoded Config

			if err := json.Unmarshal(data, &decoded); err != nil {
				t.Fatal(err)
			}

			err = decoded.Validate()

			if !tc.valid {
				if err == nil {
					t.Fatal("invalid mode accepted")
				}
				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if decoded.EffectiveMode() != tc.expected {
				t.Fatal("incorrect decoded mode")
			}
		})
	}
}
