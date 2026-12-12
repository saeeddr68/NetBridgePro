package main

var controlNativeOperationGuard = func(
	_ string,
	work func() error,
) error {
	return work()
}

var controlParticipantOperationGuard = func(
	_ string,
	work func() error,
) error {
	return work()
}
