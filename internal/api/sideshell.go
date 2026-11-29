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
	"github.com/rocksolidlabs/conductor/internal/proc"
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
// hang-up (passing it on to its jobs) before its group is ended as a
// session's is.
const shellHangupWait = 2 * time.Second

// sideShells is the server's side shells, one at most per owner.
type sideShells struct {
	mu sync.Mutex
	// by is each owner's shell, by the owner's id, until it has ended.
	by map[string]*sideShell
	// closed says the server is stopping: no shell starts from then on.
	closed bool
	// elsewhere holds the ids of the server sessions that run on a Runtime
	// other than this machine's own (createLocalSession): a shell would
	// have to run there, and none is offered.
	elsewhere sync.Map
	// argv is the shell's argv, loginshell.Argv but in tests.
	argv func() []string
}

// sideShell is one owner's shell.
type sideShell struct {
	local *session.Local
	// pid is its first process's, the leader of its process group; sid is
	// its terminal session's (pid, when it leads one of its own), 0 for
	// none known.
	pid, sid int
	// stop is closed to end it (the server's stop), once (stopOnce).
	stop     chan struct{}
	stopOnce sync.Once
	// gone is closed once its end is done: its processes ended, it is out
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
// or returns the one that runs (started false).
func (s *Server) startSideShell(owner *session.Local, cols, rows uint16) (*sideShell, bool, *apiError) {
	x := &s.shells
	x.mu.Lock()
	defer x.mu.Unlock()
	info := owner.Info()
	id := info.ID
	if sh := x.by[id]; sh != nil && !sh.local.Info().Status.Ended() {
		return sh, false, nil
	}
	if x.closed {
		return nil, false, errShellStart
	}
	if info.Status.Ended() {
		return nil, false, errShellOwnerEnded
	}
	if cols == 0 || rows == 0 {
		cols, rows = 80, 24
	}
	// The owner's folder, opened again through the one it holds: a crew
	// member's or a trial's agent's own worktree for theirs.
	folder, err := owner.FolderCopy()
	if err != nil {
		return nil, false, errShellOwnerEnded
	}
	dirFile, err := folder.Dir()
	if err != nil {
		folder.Close()
		return nil, false, errShellOwnerEnded
	}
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
	term, err := s.native.StartTerminal(context.Background(), ext.TerminalSpec{
		Argv: argv, Dir: folder.Path(), DirFile: dirFile, Env: env, Cols: cols, Rows: rows,
		Ref: ext.ProcessRef{Session: id},
	})
	dirFile.Close()
	if err != nil {
		folder.Close()
		s.log.Warn("side shell start failed", "session", id, "err", err)
		return nil, false, errShellStart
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
	})
	sh := &sideShell{local: local, pid: term.Process().PID, stop: make(chan struct{}), gone: make(chan struct{})}
	if !proc.LeadsSession(sh.pid) {
		// Not a terminal session of its own (a Runtime that starts it
		// otherwise): its group alone is ended, never a session by number.
		sh.sid = 0
	} else {
		sh.sid = sh.pid
	}
	if x.by == nil {
		x.by = map[string]*sideShell{}
	}
	x.by[id] = sh
	s.log.Info("side shell started", "session", id, "pid", sh.pid)
	// Among what the server started on its own: its stop, and a test's
	// WaitBackground, wait for the shell's end.
	s.track(func() { s.watchSideShell(id, owner, sh) })
	return sh, true, nil
}

// watchSideShell ends sh with its owner, and lets it go once it has ended
// however it did (exit, the owner's end, the server's stop): its
// processes ended (endSideShell), out of the map, its viewers closed as at
// a session's end. The shell's own exit is its first process's: a job it
// left holds the terminal open, and is ended with it.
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
	sh.local.Retire()
	close(sh.gone)
}

// endSideShell ends sh's processes, all of them. A shell still running is
// hung up first, as a closed terminal hangs one up: an interactive shell
// passes the hang-up on to its jobs, each in a group of its own, and ends.
// Then whatever is left in its terminal session is ended (a job that took
// no hang-up, one under a shell that passes none on, one the shell left
// at its exit, holding the terminal open), so the terminal closes and the
// session machinery sees the shell's end as it came (exited); then its
// group is ended as a session's is (Stop), which does nothing to a shell
// that has ended, and the terminal session is looked at once more.
func (s *Server) endSideShell(sh *sideShell) {
	select {
	case <-sh.local.ProcessDone():
	default:
		_ = proc.Hangup(sh.pid)
		select {
		case <-sh.local.ProcessDone():
		case <-time.After(shellHangupWait):
		}
	}
	s.endShellSession(sh)
	select {
	case <-sh.local.Ended():
	case <-time.After(shellHangupWait):
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_ = sh.local.Stop(ctx)
	s.endShellSession(sh)
}

// endShellSession ends what is left in sh's terminal session.
func (s *Server) endShellSession(sh *sideShell) {
	if sh.sid == 0 {
		return
	}
	reaped := false
	select {
	case <-sh.local.ProcessDone():
		reaped = true
	default:
	}
	if n, err := proc.EndSession(sh.sid, reaped); err != nil {
		s.log.Debug("side shell's terminal session not listed", "pid", sh.pid, "err", err)
	} else if n > 0 {
		s.log.Info("side shell's jobs ended", "pid", sh.pid, "processes", n)
	}
}

// closeSideShells ends every side shell, at the server's stop, as its
// owner's end would (endSideShell), and waits for each within ctx; none
// starts after.
func (s *Server) closeSideShells(ctx context.Context) {
	s.shells.mu.Lock()
	s.shells.closed = true
	shells := make([]*sideShell, 0, len(s.shells.by))
	for _, sh := range s.shells.by {
		shells = append(shells, sh)
	}
	s.shells.mu.Unlock()
	for _, sh := range shells {
		sh.stopOnce.Do(func() { close(sh.stop) })
	}
	for _, sh := range shells {
		select {
		case <-sh.gone:
		case <-ctx.Done():
			return
		}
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
	sub, err := local.AttachWith(session.AttachOptions{Role: session.RoleControl, Name: hello.Name, Cols: hello.Cols, Rows: hello.Rows}, sink)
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
