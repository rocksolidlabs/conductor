package crew

import "golang.org/x/sys/unix"

// shareFile makes to the package file at from without the room of a second:
// a clone, which nothing written into the other reaches. On a volume that
// makes none, every tree installs its own.
func shareFile(from, to string) error { return unix.Clonefile(from, to, unix.CLONE_NOFOLLOW) }
