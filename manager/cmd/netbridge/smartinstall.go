package main

import (
	"net"
	"strings"
)

// Only the previously verified RC2 Core artifacts are recognized automatically.
// Unknown versions require the existing explicit trusted-digest workflow.
func rc2CoreDigest(arch string) string {
	switch arch {
	case "amd64":
		return "ff8425dca986c3660d3522d35b0f469769d08ab3ed2fc406d391a915a328ce69"
	case "arm64":
		return "a9ac14e2deab6c95f56ebcd81fb595638c8ae40b93fc4bdba73acd4ef1efc243"
	}
	return ""
}

func quickAccepted(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "y", "yes", "install":
		return true
	}
	return false
}

// Suggest a public interface address only when unambiguous. NAT requires manual entry.
func detectedIranIP() string {
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	var candidate string
	for _, address := range addresses {
		ip, _, err := net.ParseCIDR(address.String())
		if err != nil || ip.To4() == nil || !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLinkLocalUnicast() {
			continue
		}
		if candidate != "" && candidate != ip.String() {
			return ""
		}
		candidate = ip.String()
	}
	return candidate
}
