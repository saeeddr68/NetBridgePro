package main

import "time"

// Native adapter for the fixed production service layout.
// This constructor does not start, stop, or restart a service.
func newLinuxCoreHealthBackend(
	backend releaseApplyBackend,
	previous string,
	candidate string,
) (releaseApplyBackend, error) {
	return bindReleaseProcessHealth(
		backend,
		previous,
		candidate,
		func() (releaseProcessSample, error) {
			return releaseLinuxServiceSample(
				"netbridge.service",
				"/usr/local/bin/netbridge-core",
			)
		},
		time.Sleep,
	)
}
