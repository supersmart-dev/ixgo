package ixgo

// SetFuseSteps turns fused steps (fuse.go) on or off for interpreters
// loaded after, and gives the setting before.
func SetFuseSteps(on bool) bool {
	was := fuseSteps
	fuseSteps = on
	return was
}
