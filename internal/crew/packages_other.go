//go:build !darwin

package crew

import "os"

// shareFile makes to the package file at from without the room of a second:
// one more name of the same file. What a program writes into it in place, as
// npm does not, is seen in every tree that shares it, as from pnpm's store.
var shareFile = os.Link
