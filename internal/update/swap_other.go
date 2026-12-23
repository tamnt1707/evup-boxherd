//go:build !darwin

package update

// swap puts staged at target. The app, which is what is swapped, is for macOS.
func swap(staged, target, old string) error { return renameSwap(staged, target, old) }
