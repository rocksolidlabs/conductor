//go:build !linux && !darwin

package proc

import "errors"

// sessionMembers cannot list a terminal session's processes here.
func sessionMembers(int, int) ([]int, error) {
	return nil, errors.New("proc: no listing of a terminal session on this platform")
}
