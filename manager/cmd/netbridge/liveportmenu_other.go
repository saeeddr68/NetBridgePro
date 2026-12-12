//go:build !linux

package main

import "errors"

func nativeLivePortMenuCall(
	req controlIPCRequest,
) (controlIPCResponse, error) {
	return controlIPCResponse{},
		errors.New("live port management requires Linux")
}
