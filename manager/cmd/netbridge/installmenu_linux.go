//go:build linux

package main

func init() {
	nativeOfflineSupported = true
	nativeOfflineInstall = nativeLinuxInstall
}
