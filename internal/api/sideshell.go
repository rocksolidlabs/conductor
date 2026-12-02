package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/rocksolidlabs/conductor/ext"
	"github.com/rocksolidlabs/conductor/internal/catalog"
	"github.com/rocksolidlabs/conductor/internal/loginshell"
	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/pty"
	"github.com/rocksolidlabs/conductor/internal/session"
)

// An agent's side shell (#1188): a shell of the operator's own beside a
// server session (its owner), in the owner's folder, which the editor
// beside the agent shows as its Shell tab. It is a terminal session of its
// own, kept here and in no registry: whatever lists, counts, records,
// resumes, shares, captures, messages, schedules or watches sessions never
// sees it, because none of them is handed it. It is reached through its
// owner's id alone, by the operator alone (the authority that may launch a
// session), on two routes: POST /api/sessions/{id}/shell starts it or
// answers the one that runs, and GET /ws/sessions/{id}/shell attaches a
// terminal to it. Its Local is made with none of the server's hooks (no
// OnChange, OnActivity, OnOutput, OnChat, no record, no agent token), so
// nothing it prints leaves it but to its own viewers.

// maxShellBody bounds the POST's body: {"cols":C,"rows":R} and no more.
const maxShellBody = 1 << 10

// shellHangupWait is how long a side shell's end lets the shell take the
// hang-up (passing it on to its jobs) and go, and lets the terminal see
// it gone, before it is stopped as a session is: the session's own
// (session.HangupWait), since its stop is a session's that ends as a
// closed terminal ends.
const shellHangupWait = session.HangupWait

// shellKillWait is how long the server's stop waits, past its deadline,
// for a shell it has sent its SIGKILL: the kill's own wait for the reap
// (pty.KillWait), and a second for the end's last steps.
const shellKillWait = pty.KillWait + time.Second

// shellStartWait bounds how long an ask waits for the start of the same
// owner's shell that another ask has under way: the account's lookup's
// bound and its WaitDelay (loginshell), with the process's start's room.
const shellStartWait = 15 * time.Second

// sideShells is the server's side shells, one at most per owner.
type sideShells struct {
	mu sync.Mutex
	// by is each owner's shell, by the owner's id, until it has ended.
	by map[string]*sideShell
	// starting is each owner's start under way: its slot, taken under mu
	// before the lookup and the start, which run outside it.
	starting map[string]*shellStart
	// closed says the server is stopping: no shell starts from then on.
	closed bool
	// elsewhere holds the ids of the server sessions that run on a Runtime
	// other than this machine's own (createLocalSession): a shell would
	// have to run there, and none is offered.
	elsewhere sync.Map
	// argv is the shell's argv, loginshell.Argv but in tests.
	argv func() []string
	// Tests' seams: beforeStart runs outside mu as a start begins, with the
	// owner's id (a test holds a start there); hungUp is told what each
	// hang-up an end asked for did (sent or not).
	beforeStart func(id string)
	hungUp      func(sent bool)
	// refused runs, outside mu, as a start refused late begins to end what
	// it made, with that shell (a test holds the end there); closing runs
	// once the server's stop has read what to end.
	refused func(sh *sideShell)
	closing func(starts, shells int)
	// viewerWrite runs before each frame written to a shell's viewer, and
	// viewerClosing as its subscription is closed (shellSeamSink): a
	// test's gate on the writer, and its word that the end has come.
	viewerWrite   func()
	viewerClosing func()
}

// shellSeamSink is a shell viewer's sink with a test's seams on its writes
// and its close.
type shellSeamSink struct {
	*wsSink
	write, closing func()
}

func (s shellSeamSink) WriteFrame(frame []byte) error {
	if s.write != nil {
		s.write()
	}
	return s.wsSink.WriteFrame(frame)
}

func (s shellSeamSink) Closing() {
	if s.closing != nil {
		s.closing()
	}
	s.wsSink.Closing()
}

// shellStart is one owner's start under way; done is closed once it has
// settled, sh or err set, and, for a start refused late, once what it made
// has been ended. ctx is the life of what it makes (the shell's own):
// cancelled once the server's stop has passed its deadline, when what is
// left is ended at once (closeSideShells).
type shellStart struct {
	done   chan struct{}
	sh     *sideShell
	err    *apiError
	ctx    context.Context
	cancel context.CancelFunc
}

// sideShell is one owner's shell.
type sideShell struct {
	local *session.Local
	// pid is its first process's, for the log and the tests: never
	// signalled by its number (the session's Stop, its hang-up first,
	// does that through the terminal's own lifecycle).
	pid int
	// ctx is cancelled once the server's stop has passed its deadline:
	// its end then ends it at once (endSideShell); cancel lets it go.
	ctx    context.Context
	cancel context.CancelFunc
	// stop is closed to end it (the server's stop), once (stopOnce).
	stop     chan struct{}
	stopOnce sync.Once
	// gone is closed once its end is done: its terminal closed, it is out
	// of sideShells.by and its viewers closed.
	gone chan struct{}
}

// shellBody is the POST's body.
type shellBody struct {
	Cols uint16 `json:"cols"`
	Rows uint16 `json:"rows"`
}

// shellAnswer is the POST's answer.
type shellAnswer struct {
	Started bool   `json:"started"`
	Cols    uint16 `json:"cols"`
	Rows    uint16 `json:"rows"`
}

// Refusals a side shell is asked for and does not have, as both routes
// say them.
var (
	errShellOwnerEnded = newAPIError(http.StatusConflict, "session_ended", "the session has ended")
	errShellNotHere    = newAPIError(http.StatusConflict, "shell_not_here", "this session runs elsewhere: it has no shell here")
	errShellStart      = newAPIError(http.StatusBadGateway, "start_failed", "could not start the shell")
)

// handleSessionShell starts the owner's shell or answers the one that runs.
func (s *Server) handleSessionShell(w http.ResponseWriter, r *http.Request) {
	var body shellBody
	if err := decodeOptionalJSON(w, r, &body, maxShellBody); err != nil {
		if errors.Is(err, errBodyTooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "bound", fmt.Sprintf("the body is more than %d KiB", maxShellBody>>10))
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_request", "the body is {\"cols\":C,\"rows\":R} or nothing")
		return
	}
	if (body.Cols != 0 || body.Rows != 0) && (!proto.ValidDimension(body.Cols) || !proto.ValidDimension(body.Rows)) {
		writeError(w, http.StatusBadRequest, "invalid_request", "terminal size out of range")
		return
	}
	owner, aerr := s.shellOwner(r.PathValue("id"))
	if aerr != nil {
		writeAPIError(w, aerr)
		return
	}
	sh, started, aerr := s.startSideShell(owner, body.Cols, body.Rows)
	if aerr != nil {
		writeAPIError(w, aerr)
		return
	}
	info := sh.local.Info()
	writeJSON(w, http.StatusOK, shellAnswer{Started: started, Cols: info.Cols, Rows: info.Rows})
}

// shellOwner is the server session id names, as a side shell's owner: a
// session not on the server is not found, an ended one is refused, and so
// is one whose shell would run on another machine (a hosted session, one
// on another Runtime).
func (s *Server) shellOwner(id string) (*session.Local, *apiError) {
	d, ok := s.registry.Get(id)
	if !ok {
		return nil, newAPIError(http.StatusNotFound, "not_found", "no such session")
	}
	local, isLocal := d.(*session.Local)
	if !isLocal {
		return nil, errShellNotHere
	}
	if _, away := s.shells.elsewhere.Load(id); away {
		return nil, errShellNotHere
	}
	if local.Info().Status.Ended() {
		return nil, errShellOwnerEnded
	}
	return local, nil
}

// startSideShell starts owner's shell, at cols by rows (80 by 24 for 0),
// or returns the one that runs (started false). The owner's slot is taken
// under the lock; the lookup of the account's shell and the process's
// start run outside it, so neither the server's stop nor another owner's
// ask waits for them; and the start settles under the lock again. An ask
// for the same owner meanwhile waits for that start, at most
// shellStartWait, and answers what it made. A start that completes once
// the server's stop has begun, or its owner has ended, is ended at once
// and refused.
func (s *Server) startSideShell(owner *session.Local, cols, rows uint16) (*sideShell, bool, *apiError) {
	x := &s.shells
	info := owner.Info()
	id := info.ID
	x.mu.Lock()
	if sh := x.by[id]; sh != nil && !sh.local.Info().Status.Ended() {
		x.mu.Unlock()
		return sh, false, nil
	}
	if st := x.starting[id]; st != nil {
		x.mu.Unlock()
		select {
		case <-st.done:
		case <-time.After(shellStartWait):
			return nil, false, errShellStart
		}
		if st.err != nil {
			return nil, false, st.err
		}
		return st.sh, false, nil
	}
	if x.closed {
		x.mu.Unlock()
		return nil, false, errShellStart
	}
	if info.Status.Ended() {
		x.mu.Unlock()
		return nil, false, errShellOwnerEnded
	}
	st := &shellStart{done: make(chan struct{})}
	st.ctx, st.cancel = context.WithCancel(context.Background())
	if x.starting == nil {
		x.starting = map[string]*shellStart{}
	}
	x.starting[id] = st
	x.mu.Unlock()

	sh, aerr := s.launchSideShell(owner, st, cols, rows)
	x.mu.Lock()
	if aerr == nil && (x.closed || owner.Info().Status.Ended()) {
		// Too late: the server's stop began, or the owner ended, while it
		// started. Ended here, refused as the ask would be now. Its slot
		// stays taken until what it made has ended, so the server's stop
		// finds it and waits for it (and, past its deadline, has it ended
		// at once through st.ctx); then, under the lock, it is let go with
		// its waiters.
		aerr = errShellOwnerEnded
		if x.closed {
			aerr = errShellStart
		}
		x.mu.Unlock()
		if x.refused != nil {
			x.refused(sh)
		}
		s.endSideShell(sh)
		s.letShellViewersGo(sh)
		close(sh.gone)
		st.cancel()
		x.mu.Lock()
		delete(x.starting, id)
		st.err = aerr
		x.mu.Unlock()
		close(st.done)
		return nil, false, aerr
	}
	delete(x.starting, id)
	if aerr != nil {
		x.mu.Unlock()
		st.cancel()
		st.err = aerr
		close(st.done)
		return nil, false, aerr
	}
	if x.by == nil {
		x.by = map[string]*sideShell{}
	}
	x.by[id] = sh
	st.sh = sh
	x.mu.Unlock()
	close(st.done)
	s.log.Info("side shell started", "session", id)
	// Among what the server started on its own: its stop, and a test's
	// WaitBackground, wait for the shell's end.
	s.track(func() { s.watchSideShell(id, owner, sh) })
	return sh, true, nil
}

// launchSideShell starts the process of owner's shell and its session,
// outside the shells' lock.
func (s *Server) launchSideShell(owner *session.Local, st *shellStart, cols, rows uint16) (*sideShell, *apiError) {
	x := &s.shells
	id := owner.Info().ID
	if x.beforeStart != nil {
		x.beforeStart(id)
	}
	if cols == 0 || rows == 0 {
		cols, rows = 80, 24
	}
	// The owner's folder, opened again through the one it holds: a crew
	// member's or a trial's agent's own worktree for theirs.
	folder, err := owner.FolderCopy()
	if err != nil {
		return nil, errShellOwnerEnded
	}
	dirFile, err := folder.Dir()
	if err != nil {
		folder.Close()
		return nil, errShellOwnerEnded
	}
	defer dirFile.Close()
	argv := loginshell.Argv()
	if x.argv != nil {
		argv = x.argv()
	}
	// The environment the server gives a terminal (pty.BuildEnv): the
	// allowlist and the variables the server's own envPassthrough names,
	// as the person set them for every session; nothing a launch adds for
	// an agent (its entry's env and envPassthrough), no Conductor variable
	// and no token.
	env := pty.BuildEnv(pty.ParentEnv(), s.cfg.EnvPassthrough, nil, nil)
	term, err := s.native.StartTerminal(st.ctx, ext.TerminalSpec{
		Argv: argv, Dir: folder.Path(), DirFile: dirFile, Env: env, Cols: cols, Rows: rows,
		Ref: ext.ProcessRef{Session: id},
	})
	if err != nil {
		folder.Close()
		s.log.Warn("side shell start failed", "session", id, "err", err)
		return nil, errShellStart
	}
	pid := term.Process().PID
	if x.hungUp != nil {
		term = hangSeam{Terminal: term, told: x.hungUp}
	}
	local := session.NewLocal(session.Info{
		ID:      id,
		Name:    "Shell",
		Kind:    session.KindServer,
		AgentID: catalog.ShellID,
		Command: argv,
		Cwd:     folder.Path(),
		Status:  session.StatusRunning,
		Cols:    cols,
		Rows:    rows,
	}, session.RuntimeProcess(term), session.Options{
		ScrollbackBytes: s.cfg.ScrollbackBytes,
		MaxViewers:      s.cfg.MaxViewersPerSession,
		FileView:        "off",
		FileEdit:        "off",
		Transport:       proto.TransportWS,
		Log:             s.log.With("sideShell", true),
		Folder:          folder,
		// It ends as a closed terminal ends, as the Shell agent's session
		// does (endSideShell).
		HangUpFirst: true,
	})
	sh := &sideShell{local: local, pid: pid, ctx: st.ctx, cancel: st.cancel, stop: make(chan struct{}), gone: make(chan struct{})}
	return sh, nil
}

// hangSeam is a side shell's terminal with a test's seam on its hang-up
// (sideShells.hungUp): told what each hang-up the end asked for did.
type hangSeam struct {
	ext.Terminal
	told func(sent bool)
}

// Hangup is the terminal's own hang-up, where it offers one, told to the
// seam.
func (h hangSeam) Hangup() bool {
	sent := false
	if t, ok := h.Terminal.(interface{ Hangup() bool }); ok {
		sent = t.Hangup()
	}
	h.told(sent)
	return sent
}

// watchSideShell ends sh with its owner, and lets it go once it has ended
// however it did (exit, the owner's end, the server's stop): its terminal
// closed (endSideShell), out of the map, its viewers closed as at a
// session's end.
func (s *Server) watchSideShell(id string, owner *session.Local, sh *sideShell) {
	select {
	case <-sh.local.ProcessDone():
	case <-sh.local.Ended():
	case <-owner.Ended():
	case <-sh.stop:
	}
	s.endSideShell(sh)
	s.shells.mu.Lock()
	if s.shells.by[id] == sh {
		delete(s.shells.by, id)
	}
	s.shells.mu.Unlock()
	s.letShellViewersGo(sh)
	sh.cancel()
	close(sh.gone)
}

// letShellViewersGo hands sh's viewers what its end owed them, then lets
// them go: each is closed as at a session's end (ErrSessionEnded, not
// retired), so its own goroutine writes it the frames still queued, the
// end's status among them, then the session_ended error and the 4410, as
// the server's stop closes a session's clients (CloseAllBy). The wait is
// bounded as the hang-up's is (shellHangupWait), and cut short once the
// server's stop has passed its deadline (sh.ctx); a viewer that does not
// read is cut by its own transport's bound (closeWait) and holds up only
// itself. Then the shell leaves (Retire): nothing more is written to any.
// A shell is let go the moment it ends, not minutes after as a session
// leaves the registry: retired at once, its viewers would lose the status
// still on its way to them (#281).
func (s *Server) letShellViewersGo(sh *sideShell) {
	closed := make(chan struct{})
	go func() {
		sh.local.CloseAllBy(session.ErrSessionEnded, time.Now())
		close(closed)
	}()
	wait := time.NewTimer(shellHangupWait)
	defer wait.Stop()
	select {
	case <-closed:
	case <-wait.C:
	case <-sh.ctx.Done():
	}
	sh.local.Retire()
}

// endSideShell ends sh as a closed terminal ends, through its session's
// stop (session.Options.HangUpFirst), as the Shell agent's session ends: a
// shell still running is hung up (its group sent SIGHUP, which an
// interactive shell passes on to its jobs before it goes), and given
// shellHangupWait to go; then it is stopped as a session is (SIGTERM,
// SIGKILL after the grace, the terminal closed), which sends nothing to a
// shell that has gone. A job that ignores the hang-up (nohup, disown), one
// that left the terminal's session, and the jobs of a shell that passes no
// hang-up on, go on as they would from any terminal. The hang-up is sent
// only while the shell's first process is not reaped (pty.Process.Hangup),
// never to a number that may be another's. A shell that has gone by itself
// is sent no hang-up: its terminal's end reaches the session first
// (bounded as the hang-up's wait is), so the session says it exited. Once
// the server's stop has passed its deadline (sh.ctx), the wait ends and the
// stop's SIGKILL is sent at once, as the server's stop ends a session at
// its deadline.
func (s *Server) endSideShell(sh *sideShell) {
	// The end's own bound, cut short once the server's stop passes its
	// deadline (sh.ctx): the hang-up's wait ends then, and the stop goes
	// to its SIGKILL at once.
	ctx, cancel := context.WithTimeout(sh.ctx, 30*time.Second)
	defer cancel()
	select {
	case <-sh.local.ProcessDone():
		wait := time.NewTimer(shellHangupWait)
		defer wait.Stop()
		select {
		case <-sh.local.Ended():
		case <-wait.C:
		case <-ctx.Done():
		}
	default:
	}
	_ = sh.local.Stop(ctx)
}

// closeSideShells ends every side shell, at the server's stop, as its
// owner's end would (endSideShell), and waits for each and for every start
// under way, a start refused late still ending what it made among them;
// none starts after. Once ctx's deadline passes, every one still running
// is sent its SIGKILL through its own lifecycle, and the stop returns
// once that is done (shellKillWait at most past the deadline), as the
// server's stop ends its sessions at its deadline. It takes the lock only
// to read and mark, never across a start.
func (s *Server) closeSideShells(ctx context.Context) {
	x := &s.shells
	x.mu.Lock()
	x.closed = true
	shells := make([]*sideShell, 0, len(x.by))
	for _, sh := range x.by {
		shells = append(shells, sh)
	}
	starts := make([]*shellStart, 0, len(x.starting))
	for _, st := range x.starting {
		starts = append(starts, st)
	}
	x.mu.Unlock()
	// Past ctx's deadline, what is left is ended at once: each shell's end,
	// and a start's end of what it made, take their SIGKILL then.
	for _, sh := range shells {
		context.AfterFunc(ctx, sh.cancel)
	}
	for _, st := range starts {
		context.AfterFunc(ctx, st.cancel)
	}
	if x.closing != nil {
		x.closing(len(starts), len(shells))
	}
	for _, sh := range shells {
		sh.stopOnce.Do(func() { close(sh.stop) })
	}
	// Each is waited for within ctx, and past it for as long as its kill
	// takes (shellKillWait): the stop returns with every shell's process
	// sent its SIGKILL and, but for one the kernel holds, reaped. A start
	// held in what no kill reaches (the account's lookup, within its own
	// bound) is waited for as long, then left to end what it makes itself:
	// it finds the stop begun.
	waitFor := func(ch <-chan struct{}) {
		select {
		case <-ch:
			return
		case <-ctx.Done():
		}
		t := time.NewTimer(shellKillWait)
		defer t.Stop()
		select {
		case <-ch:
		case <-t.C:
		}
	}
	for _, st := range starts {
		waitFor(st.done)
	}
	for _, sh := range shells {
		waitFor(sh.gone)
	}
}

// forgetSideShell lets go of what is kept for a session that left the
// registry; its shell, if one still runs, ended with the session already.
func (s *Server) forgetSideShell(id string) { s.shells.elsewhere.Delete(id) }

// handleShellWS attaches a terminal to an owner's side shell. As a
// session's viewer socket, what refuses it is told by close codes after
// the upgrade: 4401 to anything but the operator (whatever the id),
// 4404 for no such session, 4410 for an owner ended or elsewhere and for
// no shell running.
func (s *Server) handleShellWS(w http.ResponseWriter, r *http.Request) {
	p, ok := s.authenticate(w, r, true)
	if !ok {
		return
	}
	if !p.admin && !s.limiter.allow(clientKey(r)) {
		writeError(w, http.StatusTooManyRequests, "rate_limited", "too many requests")
		return
	}
	if p.admin && s.cfg.Switchyard.Enabled {
		writeError(w, http.StatusForbidden, "switchyard", "this server coordinates hosted sessions and launches none")
		return
	}
	hk := &hijackKeeper{ResponseWriter: w}
	c, err := websocket.Accept(hk, r, s.acceptOptions())
	if err != nil {
		s.log.Debug("websocket accept failed", "err", err)
		return
	}
	c.SetReadLimit(readLimit)
	if !p.admin {
		c.Close(proto.CloseUnauthorized, "unauthorized")
		return
	}
	id := r.PathValue("id")
	if _, aerr := s.shellOwner(id); aerr != nil {
		switch aerr {
		case errShellOwnerEnded:
			c.Close(proto.CloseSessionEnded, "session ended")
		case errShellNotHere:
			c.Close(proto.CloseSessionEnded, "shell not here")
		default:
			c.Close(proto.CloseNotFound, "no such session")
		}
		return
	}
	s.shells.mu.Lock()
	sh := s.shells.by[id]
	s.shells.mu.Unlock()
	if sh == nil || sh.local.Info().Status.Ended() {
		c.Close(proto.CloseSessionEnded, "shell ended")
		return
	}
	watch := s.principalWatch(p, newWatchedToken(presentedToken(r, true)), ext.GrantAdmin)
	s.serveShellViewer(r.Context(), c, hk.conn, sh.local, watch)
}

// serveShellViewer is a terminal's connection to a side shell: the hello,
// the session's own welcome and replay, then keys, resizes and pings, and
// nothing else (a file, an editor, a chat, a submission, an answer, a
// decision are refused as a frame out of place is, and close it).
func (s *Server) serveShellViewer(ctx context.Context, c *websocket.Conn, raw net.Conn, local *session.Local, watch func(context.Context, func())) {
	hello, err := s.readHello(ctx, c)
	if err != nil {
		return
	}
	sink := s.viewerSink(c, raw)
	var out session.Sink = sink
	if x := &s.shells; x.viewerWrite != nil || x.viewerClosing != nil {
		out = shellSeamSink{wsSink: sink, write: x.viewerWrite, closing: x.viewerClosing}
	}
	// A side shell keeps no model of its terminal: a window that asks for
	// its state is told the raw replay follows.
	sub, err := local.AttachWith(session.AttachOptions{Role: session.RoleControl, Name: hello.Name, Cols: hello.Cols, Rows: hello.Rows, State: hello.State}, out)
	if err != nil {
		switch {
		case errors.Is(err, session.ErrSessionEnded), errors.Is(err, errShuttingDown):
			sink.Close(err)
		case errors.Is(err, session.ErrTooManyViewers):
			c.Close(proto.CloseTooManyViewers, "too many viewers")
		default:
			c.Close(websocket.StatusInternalError, "attach failed")
		}
		return
	}
	defer local.Detach(sub)
	if watch != nil {
		watching, endWatch := context.WithCancel(sink.ctx)
		defer endWatch()
		go watch(watching, func() { sub.Revoke(errPrincipalRevoked) })
	}
	go keepalive(sink.ctx, c, s.pingEvery)
	// Written on the wire before the close, as a malformed file write's
	// refusal is on a session's socket.
	refuse := func(words string) {
		_ = sink.WriteFrame(proto.NewError(proto.ErrCodeBadFrame, words))
		c.Close(proto.CloseProtocolError, words)
	}
	for {
		f, err := readFrame(sink.ctx, c, 0)
		if errors.Is(err, proto.ErrControlTooLarge) {
			local.Send(sub, proto.NewError(proto.ErrCodeBadFrame, proto.ControlTooLargeWords))
			continue
		}
		if err != nil {
			if !errors.Is(err, context.Canceled) && websocket.CloseStatus(err) == -1 && sub.Reason() == nil {
				sink.Close(nil)
			}
			return
		}
		select {
		case <-sub.Done():
			return
		default:
		}
		switch f.Type {
		case proto.TypeInput:
			if err := local.Input(sub, f.Payload); err != nil {
				s.sendInputError(sub, local, err)
			}
		case proto.TypeControl:
			t, err := proto.ParseHeader(f.Payload)
			if err != nil {
				refuse("bad control message")
				return
			}
			switch t {
			case proto.CtlResize:
				var m proto.Resize
				if json.Unmarshal(f.Payload, &m) != nil {
					refuse("bad resize")
					return
				}
				if err := local.ResizeWith(sub, m.Cols, m.Rows, m.Take); errors.Is(err, session.ErrBadDimension) {
					local.Send(sub, proto.NewError(proto.ErrCodeBadFrame, "invalid terminal size"))
				}
			case proto.CtlPing:
				var m proto.Ping
				_ = json.Unmarshal(f.Payload, &m)
				local.Send(sub, proto.MustControl(proto.Ping{T: proto.CtlPong, TS: m.TS}))
			default:
				refuse("a shell takes keys, resizes and pings alone")
				return
			}
		default:
			refuse("unexpected frame type")
			return
		}
	}
}
