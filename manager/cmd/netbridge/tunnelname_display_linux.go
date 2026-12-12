package main

import "path/filepath"

func readTrustedTunnelMetadata(
	filename string,
	limit int64,
) []byte {
	path := filepath.Join(nativeConfigDir, filename)

	if err := managedTrustedFile(path, false); err != nil {
		return nil
	}

	data, err := readPrivateFile(path, limit)

	if err != nil {
		return nil
	}

	return data
}

func init() {
	installedTunnelName = func() string {
		data := readTrustedTunnelMetadata(tunnelNameFile, 128)
		defer clear(data)

		return decodeTunnelName(data)
	}

	installedTunnelRole = func() string {
		data := readTrustedTunnelMetadata("config.json", 1048576)
		defer clear(data)

		return decodeTunnelRole(data)
	}
}
