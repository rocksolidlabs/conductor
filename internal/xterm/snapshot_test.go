package xterm

import (
	"bytes"
	"fmt"
	"sync"
	"testing"
)

// A snapshot shares nothing the terminal changes after it is taken: its
// links' entries are its own, and what it costs is read from its own index of
// their markers.

// TestASnapshotsBoundIsTheSameAfterLaterWrites: a link, a letter under it, a
// snapshot, then a new line and a letter under the same link (which marks
// one more line in the live terminal): the snapshot's bounds and its written
// state are what they were when it was taken.
func TestASnapshotsBoundIsTheSameAfterLaterWrites(t *testing.T) {
	m := New(Options{Cols: 20, Rows: 4, Scrollback: 10})
	m.Write([]byte("\x1b]8;id=k;https://e.example.com\x07x"))
	s := m.Snapshot()
	bound, held := s.t.ScreenBound(), s.Held()
	before := s.Serialize(0, 10)
	for i := 0; i < 3; i++ {
		m.Write([]byte("\r\nx"))
	}
	if b, h := s.t.ScreenBound(), s.Held(); b != bound || h != held {
		t.Errorf("the snapshot's bound went from %d to %d and what it holds from %d to %d after later writes", bound, b, held, h)
	}
	after := s.Serialize(0, 10)
	if !bytes.Equal(before.Bytes, after.Bytes) || fmt.Sprint(before.Inexact) != fmt.Sprint(after.Inexact) {
		t.Errorf("the snapshot is written otherwise after later writes:\n%q %v\n%q %v", before.Bytes, before.Inexact, after.Bytes, after.Inexact)
	}
}

// TestASnapshotIsWrittenWhileTheTerminalWritesLinks: one goroutine takes
// snapshots (under the caller's lock, as the session does) and writes each
// with no lock held, while another writes links to the terminal under the
// lock. Under the race detector, a snapshot that read anything the terminal
// changes fails here.
func TestASnapshotIsWrittenWhileTheTerminalWritesLinks(t *testing.T) {
	m := New(Options{Cols: 40, Rows: 6, Scrollback: 20})
	var mu sync.Mutex
	const rounds = 300
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < rounds; i++ {
			mu.Lock()
			m.Write([]byte(fmt.Sprintf("\x1b]8;id=k%d;https://e.example.com/%d\x07x\r\ny\x1b]8;;\x07 \x1b]8;id=k%d;https://e.example.com/%d\x07z\r\n", i%5, i%5, i%3, i%3)))
			mu.Unlock()
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < rounds; i++ {
			mu.Lock()
			s := m.Snapshot()
			mu.Unlock()
			if res := s.Serialize(0, 20); res.Outcome == None {
				t.Errorf("round %d: no state written: %v", i, res.Inexact)
				return
			}
			_ = s.t.ScreenBound()
			_ = s.Held()
		}
	}()
	wg.Wait()
}
