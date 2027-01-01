package crew

import (
	"cmp"
	"context"
	"io/fs"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/rocksolidlabs/conductor/ext"
	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/sysres"
)

// Room on this machine. A crew that has not begun waits while the machine is
// low on disk or memory (sysres.Numbers.Low), says why, and begins by itself
// once there is room again. A crew at work goes on: its end is what frees its
// memory, and its merge its folders. Every roomEvery the engine looks at the
// machine, begins the crew that has waited longest if it can, and tells what
// is left and what the crews take.
//
// A crew with tasks begins with the change that gives an attempt its worktree,
// once that is written, one without as it starts (heldBack decides for both). One
// that continues what had begun, or goes on with a conversation, has begun
// (run.begun).

// roomEvery is how often the machine is looked at, roomWait the most one look
// at it may take (a disk may not answer; its number is not known then, and
// holds nothing back), and foldersEvery how often the folders of a crew at
// work are measured.
const (
	roomEvery    = 10 * time.Second
	roomWait     = 5 * time.Second
	foldersEvery = 5 * time.Minute
)

// waitsWords is why a task of a crew that waits is not at work.
const waitsWords = "waits for room on this machine"

// maxRoomCrews and maxRoomTurns bound the crews and the heavy work a Room names.
const (
	maxRoomCrews = 20
	maxRoomTurns = 12
)

// Room is what this machine has left, and what the crews take of it.
type Room struct {
	sysres.Numbers
	// Low says what is low while the next crew waits for it, "" for nothing.
	Low string `json:"low,omitempty"`
	// Crews are those at work or waiting, those that hold the most memory
	// first, at most maxRoomCrews.
	Crews []CrewRoom `json:"crews"`
	// MemoryBytes is what all of them hold. DiskBytes is what every crew's
	// folders take, LeftBytes those of the crews that ended among them, and
	// PackagesBytes the packages they share.
	MemoryBytes   uint64 `json:"memoryBytes"`
	DiskBytes     uint64 `json:"diskBytes"`
	LeftBytes     uint64 `json:"leftBytes"`
	PackagesBytes uint64 `json:"packagesBytes"`
	// Line is the heavy work (line.go), what is at work before what waits for its
	// turn, at most maxRoomTurns; Waiting counts all that waits.
	Line    []Turn `json:"line"`
	Waiting int    `json:"waiting"`
}

// CrewRoom is what one crew's run takes.
type CrewRoom struct {
	Run         string `json:"run"`
	MemoryBytes uint64 `json:"memoryBytes"`
	DiskBytes   uint64 `json:"diskBytes"`
}

// readMachine is sysres.Read but in the tests, before an engine is made.
var readMachine = sysres.Read

// SetWaitForRoom says whether a crew waits while the machine is low, and heavy
// work for its turn (line.go), as they do until this is called. Set it before the
// first launch.
func (e *Engine) SetWaitForRoom(on bool) { e.holdCrews, e.line.off = on, !on }

// machine reads what the machine has left, its disk's for the one that holds
// folder, within roomWait.
func (e *Engine) machine(folder string) sysres.Numbers {
	read := make(chan sysres.Numbers, 1)
	go func() { read <- e.readMachine(folder) }()
	select {
	case n := <-read:
		return n
	case <-time.After(roomWait):
		return sysres.Numbers{}
	}
}

// lowFor says what the machine is low on for r, "" when r has begun or need not
// wait: a Brakeman turn is no crew, and a run on another machine takes its room
// there. The caller does not hold e.mu.
func (e *Engine) lowFor(r *run) string {
	e.mu.Lock()
	look := e.holdCrews && !r.begun && r.class == "" && r.rt.Where() == ext.WhereNative
	e.mu.Unlock()
	if !look {
		return ""
	}
	return e.machine(r.cwd).Low()
}

// heldBack says why r does not begin now, as a task's reason, "" when it may or
// has begun: the machine is low (low), or somebody paused it. The caller holds
// e.mu.
func (r *run) heldBack(low string) (why string) {
	switch {
	case r.begun: // another of its tasks may have begun it meanwhile
		low = ""
	case low != "":
		if why = waitsWords; r.waits == "" {
			r.note(session.ActivityStatus, "%s: %s", waitsWords, low)
		}
	case r.paused:
		why = "the run is paused"
	}
	r.waits = low
	return why
}

// waiting says what the machine is low on while r waits to begin, "" once it
// has, or ended before it did. The caller holds e.mu.
func (r *run) waiting() string {
	if r.begun || r.holdsStarts() || r.stoppedAt != nil || r.outcome != "" || r.ctx.Err() != nil {
		return ""
	}
	return r.waits
}

// beginNext lets the crew that has waited longest begin once the machine has
// room for it, one at a look, so that the next look sees what it takes. What a
// person did to it while the machine was looked at counts.
func (e *Engine) beginNext() {
	e.mu.Lock()
	all := slices.Clone(e.order)
	e.mu.Unlock()
	waits := func(r *run) bool { return r.waiting() != "" && !r.paused }
	for _, r := range all {
		e.mu.Lock()
		look := waits(r)
		e.mu.Unlock()
		if !look {
			continue
		}
		low := e.machine(r.cwd).Low()
		e.mu.Lock()
		if !waits(r) {
			e.mu.Unlock()
			continue
		}
		if low != "" {
			if r.waits != low {
				r.waits = low
				r.touch()
			}
			e.mu.Unlock()
			continue // one on another disk may begin
		}
		r.waits, r.begun = "", !r.managed
		r.note(session.ActivityStatus, "there is room again: it begins")
		for _, m := range r.members {
			if m.def.Start.When == StartImmediately && r.reserve(m) {
				go func() { _ = e.start(r.ctx, r, m) }()
			}
		}
		e.mu.Unlock()
		e.pumpLocked(r)
		return
	}
}

// retryPlaces has the tasks that found no place among the sessions tried again
// once there is one.
func (e *Engine) retryPlaces(ctx context.Context) {
	e.mu.Lock()
	var runs []*run
	for _, r := range e.order {
		if r.noPlace {
			runs = append(runs, r)
		}
	}
	e.mu.Unlock()
	if len(runs) == 0 {
		return
	}
	place, err := e.launcher.Reserve(ctx)
	if err != nil {
		return
	}
	place.Release()
	for _, r := range runs {
		e.mu.Lock()
		r.noPlace = false
		e.mu.Unlock()
		e.pumpLocked(r)
	}
}

// WatchRoom looks at the machine, whose disk is the one that holds folder, now
// and every roomEvery until ctx is over, and tells what it has left.
func (e *Engine) WatchRoom(ctx context.Context, folder string, tell func(Room)) {
	for {
		seen, next := e.meter.look(), e.line.nextFolder()
		e.line.look(seen, next, e.machine(next))
		tell(e.room(e.machine(folder)))
		e.beginNext()
		e.retryPlaces(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(roomEvery):
		}
	}
}

// room is n with what the crews take.
func (e *Engine) room(n sysres.Numbers) Room {
	out := Room{Numbers: n, Crews: []CrewRoom{}, Line: e.line.list()}
	for _, t := range out.Line {
		if t.Waits {
			out.Waiting++
		}
	}
	out.Line = out.Line[:min(len(out.Line), maxRoomTurns)]
	e.mu.Lock()
	if e.holdCrews {
		out.Low = n.Low()
	}
	for _, r := range e.order {
		if r.class == "" && !e.idle(r) {
			out.Crews = append(out.Crews, CrewRoom{Run: r.id})
		}
	}
	e.mu.Unlock()
	e.meter.mu.Lock()
	defer e.meter.mu.Unlock()
	for _, f := range e.meter.folders {
		i := slices.IndexFunc(out.Crews, func(c CrewRoom) bool { return c.Run == f.run })
		switch {
		case f.run == "":
			out.PackagesBytes += f.bytes
		case i < 0:
			out.LeftBytes += f.bytes
		default:
			out.Crews[i].DiskBytes += f.bytes
		}
		out.DiskBytes += f.bytes
	}
	for i := range out.Crews {
		if t := e.meter.runs[out.Crews[i].Run]; t != nil {
			out.Crews[i].MemoryBytes = t.memory
			out.MemoryBytes += t.memory
		}
	}
	slices.SortStableFunc(out.Crews, func(a, b CrewRoom) int { return cmp.Compare(b.MemoryBytes, a.MemoryBytes) })
	out.Crews = out.Crews[:min(len(out.Crews), maxRoomCrews)]
	return out
}

// folder is what the folders a run made held when they were measured, or, for
// no run, the packages a project's trees share.
type folder struct {
	run   string
	bytes uint64
	ended bool
	at    time.Time
}

// measure reads what the folders a run made, those under root, hold: at first
// and as it ends, and every foldersEvery while it is at work (a program of it
// runs, or ran since). As it has ended, it is what the run took
// (Took.DiskBytes), which the record of a run that the engine does not hold any
// more may still lack.
func (e *Engine) measure(ctx context.Context, run, root string, ended bool, now time.Time) {
	e.meter.mu.Lock()
	was, seen := e.meter.folders[root]
	rests := now.Sub(was.at) < foldersEvery || !e.meter.ranSince(run, was.at)
	e.meter.mu.Unlock()
	if seen && was.run == run && was.ended == ended && rests {
		return
	}
	bytes := folderSize(ctx, root, run == "")
	if ctx.Err() != nil {
		return
	}
	e.meter.mu.Lock()
	e.meter.folders[root] = folder{run, bytes, ended, now}
	t := e.meter.runs[run]
	if t != nil && ended {
		t.disk[root] = max(t.disk[root], bytes)
	}
	e.meter.mu.Unlock()
	switch {
	case !ended:
	case t != nil:
		e.mu.Lock()
		defer e.mu.Unlock()
		if r := e.runs[run]; r != nil {
			r.touch()
		}
	case e.measured != nil:
		e.measured(run, bytes)
	}
}

// untasked gives the folders of the crews without tasks that the engine holds,
// which the ledger does not name: each one's run, and whether it ended. Those a
// resumed run goes on in are its.
func (e *Engine) untasked() map[string]folder {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := map[string]folder{}
	for _, r := range e.order {
		for _, m := range r.members {
			if !r.managed && m.state.Worktree != "" {
				out[filepath.Dir(m.state.Worktree)] = folder{run: r.id, ended: e.idle(r)}
			}
		}
	}
	return out
}

// folderSize is the disk the files under root take; without shared, those that
// have another name elsewhere, the packages the trees share, are not counted.
// (On macOS, where each tree has clones of them, they count in every tree, as
// the Finder counts them.)
func folderSize(ctx context.Context, root string, shared bool) (bytes uint64) {
	_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				if st, ok := info.Sys().(*syscall.Stat_t); ok && (shared || st.Nlink == 1) {
					bytes += uint64(st.Blocks) * 512
				}
			}
		}
		return ctx.Err()
	})
	return bytes
}
