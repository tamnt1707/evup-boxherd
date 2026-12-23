package update

import (
	"errors"

	"golang.org/x/sys/unix"
)

// swap puts staged at target. The file system exchanges the two in one step,
// so there is never a moment without an app; old is for one that cannot.
func swap(staged, target, old string) error {
	err := unix.RenameatxNp(unix.AT_FDCWD, staged, unix.AT_FDCWD, target, unix.RENAME_SWAP)
	if errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EINVAL) {
		return renameSwap(staged, target, old)
	}
	return err
}
