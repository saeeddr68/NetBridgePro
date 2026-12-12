package main

import (
	"regexp"
	"strings"
)

var menuUXANSI = regexp.MustCompile(
	"\x1b\\[[0-?]*[ -/]*[@-~]",
)

var menuUXOption = regexp.MustCompile(
	`^\s*[0-9]{2}\.?\s+\S`,
)

func menuUXSpaceMain(rendered string) string {
	lines := strings.Split(rendered, "\n")

	var result strings.Builder

	previousOption := false
	previousBlank := false

	for _, line := range lines {
		plain := strings.TrimSpace(
			menuUXANSI.ReplaceAllString(line, ""),
		)

		option := menuUXOption.MatchString(plain)

		if option && !previousBlank {
			result.WriteByte('\n')
		}

		if !option &&
			previousOption &&
			plain != "" &&
			!previousBlank {
			result.WriteByte('\n')
		}

		result.WriteString(line)
		result.WriteByte('\n')

		previousOption = option
		previousBlank = plain == ""
	}

	// Split creates an extra final element.
	// Preserve the original prompt ending.
	return strings.TrimSuffix(
		result.String(), "\n",
	)
}
