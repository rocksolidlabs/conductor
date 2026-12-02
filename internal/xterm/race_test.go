package xterm

import "runtime/debug"

// raceOn: the race detector makes timings mean nothing; the timing tests
// skip under it. Read from the test binary's build settings (no build tag).
var raceOn = func() bool {
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			if s.Key == "-race" {
				return s.Value == "true"
			}
		}
	}
	return false
}()
