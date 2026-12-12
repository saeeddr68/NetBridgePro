package main

func newLinuxDurableReleaseBackend(
	apply releaseApplyBackend,
) releaseDurableBackend {
	apply.Replace = atomicReleaseReplaceLinux

	return releaseDurableBackend{
		Apply:   apply,
		Persist: writeReleaseJournalLinux,
		Sync:    syncReleaseDirectoryLinux,
		Lock:    withReleaseStoreLock,
	}
}
