package main

import "io"

// Linux supplies the actual inventory implementation.
// Non-Linux builds retain menu test compatibility.
var uninstallPreview = func(
	out io.Writer,
	complete bool,
) error {
	return nil
}
