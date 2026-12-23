package cli

import "golang.org/x/sys/unix"

// discardTerminalInput empties the terminal's input queue, a line still being
// typed included. On anything but a terminal it does nothing.
func discardTerminalInput(fd int) {
	const read = 1 // FREAD: the input queue only
	_ = unix.IoctlSetPointerInt(fd, unix.TIOCFLUSH, read)
}
