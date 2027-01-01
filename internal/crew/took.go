package crew

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/rocksolidlabs/conductor/ext"
	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/sysres"
)

// What a run took is measured from what Conductor started for it on this
// machine, its agents, its checks and its servers, by the run each was started
// for (ext.ProcessRef), and from the folders it made.

// Took is what a run took so far.
type Took struct {
	// CPUSeconds is the processor time of its programs that have ended, each
	// with that of what it started and waited for.
	CPUSeconds int64 `json:"cpuSeconds"`
	// MemoryBytes is the most its programs held at once, as seen every
	// roomEvery; 0 before they were seen.
	MemoryBytes uint64 `json:"memoryBytes,omitempty"`
	// DiskBytes is what its folders held when it ended, or at the most after
	// what ran in them since, without the packages they share (folderSize); 0
	// before that.
	DiskBytes uint64 `json:"diskBytes,omitempty"`
	// TokensIn is what its agents' models were sent, what they had read
	// before included, and TokensOut what they wrote. Uncounted is how many of
	// its agents' sessions ended without a count.
	TokensIn  int64 `json:"tokensIn,omitempty"`
	TokensOut int64 `json:"tokensOut,omitempty"`
	Uncounted int   `json:"uncounted,omitempty"`
}

// tally counts one run's.
type tally struct {
	programs     map[int]bool // those running now, by pid
	last         time.Time    // when one last ended
	cpu          time.Duration
	memory, most uint64              // held at the last look, and the most at one
	disk         map[string]uint64   // by the folder that holds the run's
	tokens       map[string][2]int64 // in and out, by session
	uncounted    map[string]bool     // sessions
	read         map[string]string   // the agent's own session each one's count was read for, by session
}

// meter holds the tallies of the engine's runs, by id, and what the folders of
// every run held when they were measured, by their place (room.go). reading is
// held while an agent's record is read, one at a time: it may be large.
type meter struct {
	looker  sysres.Looker // the watch's own
	reading sync.Mutex
	mu      sync.Mutex
	runs    map[string]*tally
	folders map[string]folder
}

// add begins a run's tally; drop forgets it.
func (m *meter) add(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.runs[id] = &tally{programs: map[int]bool{}, disk: map[string]uint64{}, tokens: map[string][2]int64{}, uncounted: map[string]bool{}, read: map[string]string{}}
}

func (m *meter) drop(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.runs, id)
}

// of calls f with the run's tally, if there is one.
func (m *meter) of(id string, f func(t *tally)) {
	if m == nil {
		return // a run made by hand, in a test
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if t := m.runs[id]; t != nil {
		f(t)
	}
}

// ranSince says whether a program of the run, or of any run for "", ran after
// at. The caller holds m.mu.
func (m *meter) ranSince(run string, at time.Time) bool {
	for id, t := range m.runs {
		if (run == "" || run == id) && (len(t.programs) > 0 || t.last.After(at)) {
			return true
		}
	}
	return false
}

// only forgets every folder but those there.
func (m *meter) only(there map[string]bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	maps.DeleteFunc(m.folders, func(root string, _ folder) bool { return !there[root] })
}

// took is what the run took so far, nil while nothing of it was measured.
func (m *meter) took(id string) (out *Took) {
	m.of(id, func(t *tally) {
		took := Took{CPUSeconds: int64(t.cpu / time.Second), MemoryBytes: t.most, Uncounted: len(t.uncounted)}
		for _, n := range t.disk {
			took.DiskBytes += n
		}
		for _, n := range t.tokens {
			took.TokensIn, took.TokensOut = took.TokensIn+n[0], took.TokensOut+n[1]
		}
		if took != (Took{}) || t.cpu > 0 {
			out = &took
		}
	})
	return out
}

// look reads what the programs of each run take now, and answers what it saw.
// Only WatchRoom calls it.
func (m *meter) look() sysres.Seen {
	m.mu.Lock()
	var pids []int
	for _, t := range m.runs {
		pids = slices.AppendSeq(pids, maps.Keys(t.programs))
	}
	m.mu.Unlock()
	seen, ok := m.looker.Look(pids)
	if !ok {
		return seen
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.runs {
		t.memory = 0
		for pid := range t.programs {
			t.memory += seen.Uses[pid].Memory
		}
		t.most = max(t.most, t.memory)
	}
	return seen
}

// metered is the native Runtime rt, counting what its programs take (Metered).
type metered struct {
	ext.Runtime
	m *meter
}

// Metered is rt, the Runtime of this machine, with what each program of a run
// takes counted for the run: the one to start the run's sessions in, too.
func (e *Engine) Metered(rt ext.Runtime) ext.Runtime {
	r := metered{rt, e.meter}
	if pipes, ok := rt.(ext.PipeStarter); ok {
		return meteredPipes{r, pipes}
	}
	return r
}

// began counts the program pid for run until the function it returns is told
// the processor time it took.
func (r metered) began(run string, pid int) (ended func(cpu time.Duration)) {
	r.m.of(run, func(t *tally) { t.programs[pid] = true })
	return func(cpu time.Duration) {
		r.m.of(run, func(t *tally) {
			delete(t.programs, pid)
			t.last = time.Now()
			t.cpu += cpu
		})
	}
}

func (r metered) StartTerminal(ctx context.Context, s ext.TerminalSpec) (ext.Terminal, error) {
	t, err := r.Runtime.StartTerminal(ctx, s)
	if err == nil && s.Ref.Run != "" {
		ended := r.began(s.Ref.Run, t.Process().PID)
		go func() { <-t.Done(); ended(t.Exit().CPU) }()
	}
	return t, err
}

func (r metered) Serve(ctx context.Context, s ext.CommandSpec) (ext.ServiceProcess, error) {
	svc, err := r.Runtime.Serve(ctx, s)
	if err == nil && s.Ref.Run != "" {
		ended := r.began(s.Ref.Run, svc.Result().Process.PID)
		go func() { <-svc.Done(); ended(svc.Result().CPU) }()
	}
	return svc, err
}

func (r metered) Run(ctx context.Context, s ext.CommandSpec) ext.CommandResult {
	if s.Ref.Run == "" {
		return r.Runtime.Run(ctx, s)
	}
	ended, started := func(time.Duration) {}, s.Started
	s.Started = func(p ext.ProcessInfo) {
		ended = r.began(s.Ref.Run, p.PID)
		if started != nil {
			started(p)
		}
	}
	res := r.Runtime.Run(ctx, s)
	ended(res.CPU)
	return res
}

type meteredPipes struct {
	metered
	pipes ext.PipeStarter
}

func (r meteredPipes) StartPipes(ctx context.Context, s ext.PipeSpec) (ext.Pipes, error) {
	p, err := r.pipes.StartPipes(ctx, s)
	if err == nil && s.Ref.Run != "" {
		ended := r.began(s.Ref.Run, p.Process().PID)
		go func() { <-p.Done(); ended(p.Exit().CPU) }()
	}
	return p, err
}

// countTokens counts what the agent of a member's session that ended used since
// it began, as the agent's own record says: once, and once more should the agent
// tell its own session's id later. Until that is read the session is uncounted.
// What its conversation used before, in another session, is that one's.
func (e *Engine) countTokens(r *run, info session.Info) {
	id := ""
	if info.AgentSession != nil {
		id = info.AgentSession.ID
	}
	again := false
	e.meter.of(r.id, func(t *tally) {
		was, seen := t.read[info.ID]
		again = !seen || was != id
		t.read[info.ID] = id
		if !seen {
			t.uncounted[info.ID] = true
		}
	})
	l, ok := e.lookup(info.ID)
	if !again || !ok {
		return
	}
	go e.readTokens(r, l, info.ID)
}

func (e *Engine) readTokens(r *run, l *session.Local, sessionID string) {
	e.meter.reading.Lock()
	in, out, ok := l.ModelTokens()
	if ok {
		e.meter.of(r.id, func(t *tally) {
			delete(t.uncounted, sessionID)
			t.tokens[sessionID] = [2]int64{in, out}
		})
	}
	e.meter.reading.Unlock()
	e.mu.Lock()
	defer e.mu.Unlock()
	r.touch()
}
