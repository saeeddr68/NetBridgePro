package tui

import (
	"bytes"
	"runtime"
	"strings"
	"testing"
)

func TestInstallerCommandMapping(t *testing.T) {
	cases := map[string]string{
		"1":          "install-iran",
		"01":         "install-iran",
		"2":          "install-foreign",
		"02":         "install-foreign",
		"3":          "status",
		"03":         "status",
		"4":          "validate",
		"04":         "validate",
		"0":          "",
		"99":         "",
		"1; command": "",
	}

	for input, want := range cases {
		if got := installerCommand(input); got != want {
			t.Errorf("%q: got %q want %q", input, got, want)
		}
	}
}

func TestInstallationWizardMenu(t *testing.T) {
	var out bytes.Buffer

	code := Run(
		strings.NewReader("3\n0\n\n0\n"),
		&out, "test", false,
	)

	if code != 0 {
		t.Fatalf("unexpected exit: %d", code)
	}

	for _, want := range []string{
		"INSTALLATION WIZARD",
		"Install Iran Server",
		"Install Foreign Server",
		"Check Installation Status",
		"Validate Configuration",
		"Goodbye",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing output: %s", want)
		}
	}
}

func TestInstallationWizardInvalidOption(t *testing.T) {
	var out bytes.Buffer

	Run(
		strings.NewReader("3\n999\n\n0\n"),
		&out, "test", false,
	)

	if !strings.Contains(
		out.String(), "Invalid installation option",
	) {
		t.Fatal("invalid option was not rejected")
	}
}

func TestInstallationWizardPlatformGuard(t *testing.T) {
	if runtime.GOOS == "linux" {
		t.Skip("non-Linux guard")
	}

	var out bytes.Buffer

	Run(
		strings.NewReader("3\n1\n\n0\n"),
		&out, "test", false,
	)

	if !strings.Contains(
		out.String(),
		"available on Linux",
	) {
		t.Fatal("platform guard missing")
	}
}

func TestInstallationWizardNonTerminal(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux terminal guard")
	}

	var out bytes.Buffer

	Run(
		strings.NewReader("3\n1\n\n0\n"),
		&out, "test", false,
	)

	if !strings.Contains(
		out.String(), "Interactive terminal required",
	) {
		t.Fatal("non-terminal installation not rejected")
	}
}

func TestInstallationWizardEOF(t *testing.T) {
	var out bytes.Buffer

	if Run(
		strings.NewReader("3\n"),
		&out, "test", false,
	) != 0 {
		t.Fatal("wizard EOF failed")
	}
}
