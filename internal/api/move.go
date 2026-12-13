package api

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/rocksolidlabs/conductor/ext"
	"github.com/rocksolidlabs/conductor/internal/agentproto"
	"github.com/rocksolidlabs/conductor/internal/agents"
	"github.com/rocksolidlabs/conductor/internal/catalog"
	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/session"
)

// The move between ways (docs/plans/chat-or-terminal.md, design 9): POST
// /api/sessions/{id}/way {"to": "terminal" | "protocol"} moves a person's
// own server session between its terminal and its chat, once a turn has
// ended (session.Local.SwapWay). The route is the operator's alone
// (requireAdmin, as Stop's), refused on a switchyard.

// maxWayBody bounds the move's body: {"to":"protocol"} with room to spare.
const maxWayBody = 64

// wayRequest is the move's body.
type wayRequest struct {
	To string `json:"to"`
}

// handleSessionWay is the move's route: 200 with where the session stands
// (session.MoveState: moving, or the move noted with why it waits), 409
// move_refused with the plan's sentence for a move that cannot be made, 409
// moving while one is under way.
func (s *Server) handleSessionWay(w http.ResponseWriter, r *http.Request) {
	var req wayRequest
	if err := decodeJSONLimit(w, r, &req, maxWayBody); err != nil {
		if errors.Is(err, errBodyTooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "too_large", "the move's body is past its bound")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if !proto.ValidWay(req.To) {
		writeError(w, http.StatusBadRequest, "invalid_request", `"to" is "terminal" or "protocol"`)
		return
	}
	if s.cfg.Switchyard.Enabled {
		writeError(w, http.StatusConflict, proto.ErrCodeMoveRefused, session.HostedStaysWords)
		return
	}
	d, ok := s.registry.Get(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "no such session")
		return
	}
	local, ok := d.(*session.Local)
	if !ok {
		writeError(w, http.StatusConflict, proto.ErrCodeMoveRefused, session.HostedStaysWords)
		return
	}
	starts, words := s.moveStarts(r.Context(), local, req.To)
	if words != "" && req.To != local.Way() {
		writeError(w, http.StatusConflict, proto.ErrCodeMoveRefused, words)
		return
	}
	st, err := local.SwapWay(req.To, starts)
	var refusal *session.MoveRefusal
	switch {
	case errors.As(err, &refusal):
		writeError(w, http.StatusConflict, proto.ErrCodeMoveRefused, refusal.Words)
	case errors.Is(err, session.ErrMoving):
		writeError(w, http.StatusConflict, proto.ErrCodeMoving, session.MovingWords)
	case errors.Is(err, session.ErrSessionEnded):
		writeError(w, http.StatusConflict, proto.ErrCodeSessionEnded, "the session has ended")
	case err != nil:
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
	default:
		writeJSON(w, http.StatusOK, st)
	}
}

// moveStarts is what a move of local starts each way with, from its
// launch (chatLaunch), or the plan's sentence for why it cannot move to
// to: a crew member's and a hosted session's are the session's own words
// (SwapWay); here an agent the server cannot move (no protocol it speaks,
// a driver whose Moves is false, a Runtime other than the native one, no
// recipe to resume its terminal) and, to Chat, arguments its chat is not
// started with (an added folder, a flag a chat sets itself) and a version
// its driver did not qualify.
func (s *Server) moveStarts(ctx context.Context, local *session.Local, to string) (session.MoveStarts, string) {
	info := local.Info()
	if info.Crew != nil {
		return session.MoveStarts{}, session.CrewStaysWords
	}
	v, ok := s.chatLaunches.Load(info.ID)
	if !ok {
		return session.MoveStarts{}, session.CannotMoveWords
	}
	l := v.(*chatLaunch)
	if words := s.chatRefusal(ctx, l, to == session.WayProtocol); words != "" {
		return session.MoveStarts{}, words
	}
	m, err := s.startsOf(local, l)
	if err != nil {
		return session.MoveStarts{}, session.CannotMoveWords
	}
	return m, ""
}

// startsOf is what a move of local, launched as l, starts each way with:
// its chat's child (chatStart), its terminal again on the conversation
// (terminalStart), the proof that the old process's group is gone, and its
// driver's words for a start that failed.
func (s *Server) startsOf(local *session.Local, l *chatLaunch) (session.MoveStarts, error) {
	chat, err := s.chatStart(local)
	if err != nil {
		return session.MoveStarts{}, err
	}
	info := local.Info()
	m := session.MoveStarts{
		Protocol: chat,
		Terminal: s.terminalStart(l),
		Gone:     session.GroupGone,
		Words:    moveWordsFor(l.agent.Protocol.Name),
	}
	if seam := s.moveSeam; seam != nil {
		id := info.ID
		m.AfterOldExit = func() { seam(id) }
	}
	if opensChat(l.agent) {
		// A chat a fresh move began that never took a message goes back to
		// a fresh terminal (and, should that not start, to its chat started
		// afresh); a press of Chat before the first reply is a fresh move
		// where the session's admission takes it.
		fresh, err := s.freshMoveStarts(local, l)
		if err != nil {
			return session.MoveStarts{}, err
		}
		m.FreshTerminal, m.FreshProtocol = fresh.FreshTerminal, fresh.FreshProtocol
		if !info.FirstTurn {
			m.Fresh = &fresh
		}
	}
	return m, nil
}

// freshMoveStarts is what a person's fresh move of local, launched as l,
// starts with (session.Local.OpenFresh, a press of Chat before the first
// reply): the chat's child on a new conversation by the session recipe's
// start, its permission mode a person's chat's, every later start on it
// resuming it; the terminal afresh on another should the chat not start;
// and, for a chat that never took a message, a fresh terminal on the way
// back, and that chat started afresh again should the fresh terminal not
// start (FreshProtocol).
func (s *Server) freshMoveStarts(local *session.Local, l *chatLaunch) (session.MoveStarts, error) {
	resumeChat, err := s.chatStart(local)
	if err != nil {
		return session.MoveStarts{}, err
	}
	chat, term, err := s.freshStarts(local, l, true, resumeChat, s.terminalStart(l))
	if err != nil {
		return session.MoveStarts{}, err
	}
	m := session.MoveStarts{Protocol: chat, Terminal: term, FreshTerminal: s.freshTerminalStart(l), FreshProtocol: chat, Gone: session.GroupGone, Words: moveWordsFor(l.agent.Protocol.Name)}
	if seam := s.moveSeam; seam != nil {
		id := local.Info().ID
		m.AfterOldExit = func() { seam(id) }
	}
	return m, nil
}

// openStarts is what local's opening in Chat starts its fresh move with,
// asked with its terminal still running: refused, in the switch's words,
// as a move to Chat of the session would be (chatRefusal).
func (s *Server) openStarts(ctx context.Context, local *session.Local) (session.MoveStarts, error) {
	v, ok := s.chatLaunches.Load(local.Info().ID)
	if !ok {
		return session.MoveStarts{}, errNoChat
	}
	l := v.(*chatLaunch)
	if words := s.chatRefusal(ctx, l, true); words != "" {
		return session.MoveStarts{}, errors.New(words)
	}
	return s.freshMoveStarts(local, l)
}

// chatRefusal is the plan's sentence for why the session launched as l
// cannot move to its chat and back ("" when it can), of what its agent and
// its launch say: no protocol the server speaks, a driver whose Moves is
// false, a Runtime other than the native one or one that starts no pipes,
// no recipe to resume its terminal; and, toChat, arguments its chat is not
// started with (an added folder, a flag a chat sets itself) and a version
// its driver did not qualify. The move judges a session by it
// (moveStarts), and a launch as a chat its agent before anything starts
// (launchWayRefusal).
func (s *Server) chatRefusal(ctx context.Context, l *chatLaunch, toChat bool) string {
	if words := s.lastingChatRefusal(l, toChat); words != "" || !toChat {
		return words
	}
	if !agentproto.Qualified(l.agent.Protocol.Name, s.versionNow(ctx, l.agent)) {
		return agentproto.StartWords(agentproto.NotQualifiedFor(l.agent.Protocol.Name))
	}
	return ""
}

// lastingChatRefusal is chatRefusal's sentence of what holds for the
// session's life, of its launch alone: everything but the version, which a
// probe may qualify later.
func (s *Server) lastingChatRefusal(l *chatLaunch, toChat bool) string {
	if l.where != ext.WhereNative || l.agent.Protocol.Off() || agentproto.Check(l.agent.Protocol) != nil || !s.moves(l.agent) || l.agent.Session.Empty() || len(l.agent.Session.ResumeArgs) == 0 {
		return session.CannotMoveWords
	}
	if rt, ok := s.runtimeAt(l.where); !ok {
		return session.CannotMoveWords
	} else if _, ok := rt.(ext.PipeStarter); !ok {
		return session.CannotMoveWords
	}
	if !toChat {
		return ""
	}
	// What the child's argv would refuse is told now, with the terminal
	// still running: an added folder, a flag a chat sets.
	if err := s.chatArgsCheck(l); err != nil {
		return chatArgsWords(err)
	}
	return ""
}

// freshCapable says whether the session launched as l could ever take a
// fresh move to Chat (session.Options.FreshChat), judged once from the
// launch's own copy of its agent before the session is published, running
// nothing: its agent starts a fresh chat on a new conversation
// (opensChat); nothing of the launch refuses its chat for good
// (lastingChatRefusal: the agent's protocol and driver, its runtime, its
// resume recipe, an added folder or a flag its chat sets itself); the
// fresh chat's own start is built from it (personChatArgv, fresh: its
// session recipe's start too); and its version can be known at all
// (versionKnowable). A version not yet known or qualified is not part of
// it: a probe may qualify it later, and the move judges it then.
func (s *Server) freshCapable(l *chatLaunch) bool {
	if !opensChat(l.agent) || !versionKnowable(l.agent) || s.lastingChatRefusal(l, true) != "" {
		return false
	}
	// Built on two conversations of a new one's shape, so that a recipe
	// that names one id of its own (not the new conversation's) is refused
	// whatever id the check happens to pick, as a real start's new id is.
	for _, conv := range []string{"00000000-0000-4000-8000-000000000000", "11111111-1111-4111-8111-111111111111"} {
		if _, _, err := personChatArgv(true)(l, conv, agents.HooksDir(s.cfg.DataDir), s.cfg.MCP()); err != nil {
			return false
		}
	}
	return true
}

// versionKnowable says whether a probe could ever tell agent a's version,
// as versionNow asks it (cachedIdentity, identityNow), running nothing:
// its identity check on, a program named and not a relative path, and a
// probe for its adapter. Otherwise its version is never known, and no
// move to its chat is ever taken.
func versionKnowable(a catalog.Agent) bool {
	return a.Probed() && len(a.Command) > 0 && !relativePath(a.Command[0]) && agents.ProbeFor(a.Adapter) != nil
}

// versionNow is the version of a's program as the server knows it now: its
// probe's cached answer, else one probe within ctx (identityNow); "" for
// none identified.
func (s *Server) versionNow(ctx context.Context, a catalog.Agent) string {
	if id, ok := s.cachedIdentity(a); ok && id.Identified {
		return id.Version
	}
	if id := s.identityNow(ctx)(a); id != nil && id.Identified {
		return id.Version
	}
	return ""
}

// chatArgsWords is the plan's sentence for arguments a chat is not
// started with (design 13).
func chatArgsWords(err error) string {
	var own *agentproto.OwnFlagError
	var codexArg *agentproto.CodexArgError
	var acpArg *agentproto.ACPArgError
	switch {
	case errors.Is(err, agentproto.ErrAddedFolder):
		return agentproto.AddedFolderWords
	case errors.Is(err, agentproto.ErrOptionsEnd):
		return agentproto.OptionsEndWords
	case errors.As(err, &own):
		return agentproto.OwnFlagWords(own.Flag)
	case errors.As(err, &codexArg):
		return agentproto.CodexArgWords(codexArg.Flag)
	case errors.As(err, &acpArg):
		return agentproto.ACPArgWords(acpArg.Flag)
	}
	return session.CannotMoveWords
}

// moves is whether a session of the agent a moves between its ways: its
// driver's word (agentproto.MovesFor; for the Agent Client Protocol, the
// agent's own).
func (s *Server) moves(a catalog.Agent) bool { return agentproto.MovesFor(a.Protocol.Name, a.Adapter) }

// terminalStart starts the session's terminal again on a conversation, as
// a resume starts it: the agent's command, its recipe's resume arguments on
// the conversation, and the rest of the launch's arguments, on the same
// Runtime, in the same folder, with the same environment (the same login
// binding and agent token), at the session's size (the launch's when it
// has none). A Codex terminal's whole argv is built by
// agentproto.CodexTerminalArgv, which states nothing of asking, the
// sandbox, yolo or trust from any source: its saved settings stand.
func (s *Server) terminalStart(l *chatLaunch) func(context.Context, string, uint16, uint16) (session.Process, error) {
	return func(ctx context.Context, conversation string, cols, rows uint16) (session.Process, error) {
		if conversation == "" {
			return nil, errNoConversation
		}
		rt, ok := s.runtimeAt(l.where)
		if !ok {
			return nil, errNoPipes
		}
		var argv []string
		if l.agent.Protocol.Name == agentproto.CodexAppServer {
			var err error
			argv, err = agentproto.CodexTerminalArgv(agentproto.CodexTerminal{
				Command: l.agent.Command, ResumeArgs: l.agent.Session.ResumeArgs, Conversation: conversation,
				LaunchArgs: l.args, Model: l.model, Own: l.termOwn,
			})
			if err != nil {
				return nil, err
			}
		} else {
			argv = slices.Clone(l.agent.Command)
			argv = append(argv, catalog.Expand(l.agent.Session.ResumeArgs, conversation)...)
			argv = append(argv, l.termTail...)
		}
		dirFile, err := l.folder.Dir()
		if err != nil {
			return nil, err
		}
		defer dirFile.Close()
		term, err := rt.StartTerminal(ctx, ext.TerminalSpec{Argv: argv, Dir: l.folder.Path(), DirFile: dirFile, Env: slices.Clone(l.termEnv), Cols: cmp.Or(cols, l.cols), Rows: cmp.Or(rows, l.rows), Ref: l.ref})
		if err != nil {
			return nil, err
		}
		return session.RuntimeProcess(term), nil
	}
}

// moveWordsFor is a failed start's sentence for an agent of the protocol
// name: its driver's own for a chat that did not start (design 13), the
// terminal's for one that did not.
func moveWordsFor(name string) func(error) string {
	return func(err error) string {
		if w := agentproto.StartWords(err); w != "" {
			return w
		}
		if errors.Is(err, errNoConversation) || errors.Is(err, errNoPipes) {
			return agentproto.StartWords(agentproto.NotStartedFor(name))
		}
		return ""
	}
}

// endChatOnOlderSwitchyard ends the publication of a session that has
// become a chat on a switchyard whose registered did not say transcript:
// its viewers there would be refused and its frames dropped (I14). It ends
// it as a publication the switchyard stopped is ended (watchPublication):
// the session stays owed one, so a Share publishes it again (refused in
// the same words while it is still a chat, made once it is back in its
// terminal). The session's line says why.
func (s *Server) endChatOnOlderSwitchyard(info session.Info) {
	if info.Way != session.WayProtocol {
		return
	}
	id := info.ID
	pub := s.publishedOf(id)
	t, ok := pub.(interface{ TakesTranscript() bool })
	if pub == nil || !ok || t.TakesTranscript() {
		return
	}
	s.pubMu.Lock()
	ours := s.published[id] == pub
	if ours {
		delete(s.published, id)
		s.forgetRemoteLocked(id, "", "", true)
		if s.pubErr == nil {
			s.pubErr = map[string]string{}
		}
		s.pubErr[id] = proto.OlderSwitchyardWords
		if s.pubStopped == nil {
			s.pubStopped = map[string]bool{}
		}
		s.pubStopped[id] = true
	}
	s.pubMu.Unlock()
	if !ours {
		return
	}
	pub.Stop()
	if l, ok := s.lookupLocal(id); ok {
		l.Record(session.ActivityEntry{Type: session.ActivityStatus, Message: proto.OlderSwitchyardWords})
	}
	if runID, _, ok := s.runs.MemberOf(id); ok {
		s.scheduleRunSync(runID)
	}
}
