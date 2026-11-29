//go:build !unix

package proc

import "errors"

// Hangup does nothing here: there are no process groups to hang up.
func Hangup(int) error { return nil }

// LeadsSession is false here: there are no terminal sessions.
func LeadsSession(int) bool { return false }

// EndSession cannot end a terminal session's processes here.
func EndSession(int, bool) (int, error) {
	return 0, errors.New("proc: no terminal sessions on this platform")
}
