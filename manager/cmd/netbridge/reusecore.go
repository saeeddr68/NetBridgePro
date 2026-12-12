package main

import "fmt"

var reusableCoreGuard = func(string) error { return fmt.Errorf("existing Core reuse requires Linux") }

func checkReusableCore(path, digest string) error {
	if err := reusableCoreGuard(path); err != nil {
		return err
	}
	data, err := readOfflineCore(path)
	if err != nil {
		return err
	}
	defer clear(data)
	return validateCoreDigest(data, digest)
}
