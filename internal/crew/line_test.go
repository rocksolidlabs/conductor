package crew

import (
	"context"
	"slices"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/sysres"
)

// inLine puts a piece of work of task in the line.
func inLine(l *line, task string) *lineTurn {
	t := &lineTurn{Turn: Turn{Run: "run-1", Task: task, Attempt: 1, Waits: true}, in: l, starts: make(chan struct{})}
	l.join(t, "/w", []string{"npm", "test"})
	return t
}

// working are the tasks at work in l.
func working(l *line) (tasks []string) {
	for _, w := range l.list() {
		if !w.Waits {
			tasks = append(tasks, w.Task)
		}
	}
	return tasks
}

// One starts at once when none is at work, and the first of those that wait as
// the last one leaves. Beside one at work the next starts at a look, if as many
// processors are idle as the busiest one uses and as much memory is free as the
// most one has held: one at a look, in the order they came.
func TestTheLineStartsWhatTheMachineHasRoomFor(t *testing.T) {
	const gb = 1 << 30
	numbers := func(memory uint64) sysres.Numbers {
		disk, all := uint64(100*gb), uint64(64*gb)
		return sysres.Numbers{DiskFreeBytes: &disk, DiskTotalBytes: &all, MemoryAvailableBytes: &memory, MemoryTotalBytes: &all}
	}
	seen := func(idle float64, uses ...sysres.Use) sysres.Seen {
		s := sysres.Seen{Uses: map[int]sysres.Use{}, Idle: &idle}
		for i, u := range uses {
			s.Uses[i+1] = u
		}
		return s
	}
	busy := sysres.Use{Memory: 3 * gb, Processors: 6}
	for _, c := range []struct {
		name string
		n    sysres.Numbers
		look sysres.Seen
		want int // at work after it
	}{
		{"room", numbers(5 * gb), seen(6, busy), 2},
		{"too few idle processors", numbers(50 * gb), seen(5.9, busy), 1},
		{"too little memory", numbers(5*gb - 1), seen(60, busy), 1},
		{"one that idles leaves room only for one that does not", numbers(50 * gb), seen(0.9, sysres.Use{Memory: gb}), 1},
		{"not known how busy it is", numbers(50 * gb), sysres.Seen{Uses: map[int]sysres.Use{1: busy}}, 1},
		{"its program is not seen", numbers(50 * gb), seen(60), 1},
		{"not known what the machine has left", sysres.Numbers{}, seen(60, busy), 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			l := &line{}
			first := inLine(l, "a")
			inLine(l, "b")
			inLine(l, "c")
			l.runs(first, 1)
			l.look(c.look, "/w", c.n)
			if got := working(l); len(got) != 1 {
				t.Fatalf("after its first look, at which nobody knows what it uses: %v", got)
			}
			l.look(c.look, "/w", c.n)
			if got := working(l); len(got) != c.want || got[0] != "a" || (c.want == 2 && got[1] != "b") {
				t.Errorf("at work: %v, want %d", got, c.want)
			}
		})
	}
	t.Run("a low disk", func(t *testing.T) {
		l, n := &line{}, numbers(50*gb)
		low := uint64(9 * gb)
		n.DiskFreeBytes, n.DiskTotalBytes = &low, nil
		l.runs(inLine(l, "a"), 1)
		inLine(l, "b")
		l.look(seen(60, busy), "/w", n)
		l.look(seen(60, busy), "/w", n)
		if got := working(l); len(got) != 1 {
			t.Errorf("at work: %v", got)
		}
	})
	t.Run("the disk of its own folder", func(t *testing.T) {
		l := &line{}
		l.runs(inLine(l, "a"), 1)
		if f := l.nextFolder(); f != "" {
			t.Fatalf("nobody waits, and the disk of %q is asked for", f)
		}
		inLine(l, "b")
		for range 3 {
			l.look(seen(60, busy), "/other", numbers(50*gb))
		}
		if got := working(l); len(got) != 1 || l.nextFolder() != "/w" {
			t.Fatalf("at work by the room of another disk: %v", got)
		}
		l.look(seen(60, busy), l.nextFolder(), numbers(50*gb))
		if got := working(l); len(got) != 2 {
			t.Errorf("at work: %v", got)
		}
	})
	t.Run("its next command", func(t *testing.T) {
		l := &line{}
		a := inLine(l, "a")
		l.runs(a, 1)
		inLine(l, "b")
		l.look(seen(60, busy), "/w", numbers(50*gb))
		l.join(a, "/w", []string{"npm", "run", "e2e"})
		if got := l.list(); len(got) != 2 || got[0].What != "npm run e2e" || got[0].Waits {
			t.Fatalf("its second command: %+v", got)
		}
		l.look(seen(60), "/w", numbers(50*gb))
		l.runs(a, 2)
		light := seen(60)
		light.Uses[2] = sysres.Use{Memory: gb}
		l.look(light, "/w", numbers(50*gb))
		if got := working(l); len(got) != 1 {
			t.Fatalf("before it was seen for a whole look: %v", got)
		}
		l.look(light, "/w", numbers(5*gb-1))
		if got := working(l); len(got) != 1 {
			t.Fatalf("with no room for the most the first one held: %v", got)
		}
		l.look(light, "/w", numbers(5*gb))
		if got := working(l); len(got) != 2 {
			t.Errorf("with room: %v", got)
		}
	})
	t.Run("the most it held counts, and the newest is seen for a whole look first", func(t *testing.T) {
		l := &line{}
		l.runs(inLine(l, "a"), 1)
		b := inLine(l, "b")
		inLine(l, "c")
		l.look(seen(60, busy), "/w", numbers(4*gb))
		l.look(seen(60, sysres.Use{Memory: gb, Processors: 1}), "/w", numbers(4*gb))
		if got := working(l); len(got) != 1 {
			t.Fatalf("2 GB above what is low for one that held 3: %v", got)
		}
		l.look(seen(60, busy), "/w", numbers(50*gb))
		if got := working(l); len(got) != 2 {
			t.Fatalf("with room: %v", got)
		}
		l.runs(b, 2)
		l.look(seen(60, busy, busy), "/w", numbers(50*gb))
		if got := working(l); len(got) != 2 {
			t.Errorf("before b was seen for a whole look: %v", got)
		}
		l.look(seen(60, busy, busy), "/w", numbers(50*gb))
		if got := working(l); len(got) != 3 {
			t.Errorf("after it: %v", got)
		}
	})
}

// Each look reads the disk of the next in line, and that of the folder the pages
// are told of.
func TestALookReadsTheDiskOfTheNextInLine(t *testing.T) {
	e, _ := newEngine(t)
	var read []string
	e.readMachine = func(folder string) sysres.Numbers {
		read = append(read, folder)
		return sysres.Numbers{}
	}
	inLine(&e.line, "a")
	inLine(&e.line, "b")
	ctx, cancel := context.WithCancel(t.Context())
	e.WatchRoom(ctx, "/home", func(Room) { cancel() })
	if !slices.Equal(read, []string{"/w", "/home"}) {
		t.Errorf("read: %q", read)
	}
}

// What leaves lets the next one come, at once only when nothing else is at work,
// and one that never had its turn may leave too.
func TestTheLineMovesOn(t *testing.T) {
	l := &line{}
	a, b := inLine(l, "a"), inLine(l, "b")
	c := &lineTurn{Turn: Turn{Run: "run-2", Task: "c", Attempt: 2, Waits: true}, in: l, starts: make(chan struct{})}
	l.join(c, "/w", []string{"make", "the\x1b tests"})
	d := inLine(l, "d")
	l.leave(b)
	got := l.list()
	if len(got) != 3 || got[0].Waits || !got[1].Waits || got[1].Run != "run-2" || got[1].Attempt != 2 || got[1].What != "make 'the tests'" || !isClosed(a.starts) || isClosed(c.starts) {
		t.Fatalf("the line: %+v", got)
	}
	l.leave(a)
	if got := working(l); !isClosed(c.starts) || len(got) != 1 || got[0] != "c" {
		t.Fatalf("at work once a left: %v", got)
	}
	l.leave(d)
	l.leave(c)
	if got := l.list(); len(got) != 0 {
		t.Errorf("left over: %+v", got)
	}
}

// Turned off it holds nothing back but for the bound somebody set, which holds
// with room too.
func TestTheLinesBound(t *testing.T) {
	for _, c := range []struct {
		name string
		l    *line
		want int
	}{{"off", &line{off: true}, 3}, {"off, two at most", &line{off: true, most: 2}, 2}, {"one at most", &line{most: 1}, 1}} {
		t.Run(c.name, func(t *testing.T) {
			first := inLine(c.l, "a")
			c.l.runs(first, 1)
			inLine(c.l, "b")
			inLine(c.l, "c")
			idle, much := 60.0, uint64(1<<40)
			for range 3 {
				c.l.look(sysres.Seen{Uses: map[int]sysres.Use{1: {}}, Idle: &idle}, "/w", sysres.Numbers{DiskFreeBytes: &much, MemoryAvailableBytes: &much})
			}
			if got := working(c.l); len(got) != c.want {
				t.Fatalf("at work: %v", got)
			}
			c.l.leave(first)
			if got := working(c.l); len(got) != min(c.want, 2) || got[0] != "b" {
				t.Errorf("once a left: %v", got)
			}
		})
	}
}
