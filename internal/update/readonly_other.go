//go:build !darwin

package update

// ReadOnly is for disk images, which are macOS's.
func ReadOnly(string) bool { return false }
