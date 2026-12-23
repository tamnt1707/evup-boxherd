package update

import "golang.org/x/sys/unix"

// ReadOnly reports whether path is on a volume that cannot be written to, as a
// disk image is wherever it is mounted.
func ReadOnly(path string) bool {
	var s unix.Statfs_t
	return unix.Statfs(path, &s) == nil && s.Flags&unix.MNT_RDONLY != 0
}
