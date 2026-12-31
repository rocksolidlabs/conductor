package crew

import (
	"os"

	"golang.org/x/sys/unix"
)

// shareFile makes to the package file at from without the room of a second:
// a clone, which nothing written into the other reaches, or, on a volume that
// makes none, one more name of the same file.
func shareFile(from, to string) error {
	if unix.Clonefile(from, to, unix.CLONE_NOFOLLOW) == nil {
		return nil
	}
	return os.Link(from, to)
}
