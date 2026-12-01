//go:build race

package xterm

// raceOn: the race detector makes timings mean nothing; the timing tests
// skip under it.
const raceOn = true
