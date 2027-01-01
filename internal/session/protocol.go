package session

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/rocksolidlabs/conductor/internal/session/internal/way"
)

// A session's protocol way (docs/plans/chat-or-terminal.md, design 1): the
// agent's own documented non-interactive interface, a child with pipes
// (Child) that a driver (Protocol) speaks to, in place of the terminal. The
// session stays the one Local: its attention, questions, activity, people's
// chat and links are the same whichever way it runs. No constructor starts
// a session in this way: a move from a terminal session at rest enters it
// (the tests enter it through sessiontest.EnterProtocol).

// The protocol way's types, named in this package (their home is a package
// of their own that the session's test kit can implement them in).
type (
	Child             = way.Child
	Protocol          = way.Protocol
	ProtocolEvents    = way.ProtocolEvents
	Message           = way.Message
	ToolStep          = way.ToolStep
	ToolResult        = way.ToolResult
	FileChange        = way.FileChange
	Usage             = way.Usage
	PermissionRequest = way.PermissionRequest
	Command           = way.Command
	Reply             = way.Reply
	Asked             = way.Asked
	AskedPart         = way.AskedPart
	Verdict           = way.Verdict
	// ProtocolStart starts a protocol way's child and its driver on the
	// agent's conversation ("" for a new one).
	ProtocolStart = way.Start
)

// MaxProtocolLine bounds one line of a child's output (way.MaxProtocolLine).
const MaxProtocolLine = way.MaxProtocolLine

// ErrNoInterrupt is a driver's answer to Interrupt when its agent offers
// none it confirms: the session ends the child and starts it again on the
// same conversation.
var ErrNoInterrupt = way.ErrNoInterrupt

// ErrNotRunning is a driver's answer to a message for the turn under way
// when its agent runs none (way.ErrNotRunning).
var ErrNotRunning = way.ErrNotRunning

// A tool step's statuses (ToolResult.Status), and a file change's ops
// (FileChange.Op).
const (
	ToolOK          = way.ToolOK
	ToolError       = way.ToolError
	ToolDenied      = way.ToolDenied
	ToolInterrupted = way.ToolInterrupted
	ChangeCreate    = way.FileCreate
	ChangeEdit      = way.FileEdit
	ChangeDelete    = way.FileDelete
)

// The sorts of an in-stream request (PermissionRequest.Kind).
const (
	PermissionCall   = way.PermissionCall
	PermissionServer = way.PermissionServer
)

func init() {
	way.Kept = keptOf
	way.Enter = func(local any, start way.Start) error {
		s, ok := local.(*Local)
		if !ok || s == nil {
			return errors.New("session: only a *session.Local enters the protocol way")
		}
		return s.enterProtocol(context.Background(), start)
	}
}

// The ways a session runs (Local.Way).
const (
	WayTerminal = "terminal"
	WayProtocol = "protocol"
)

// Defaults and bounds of the protocol way.
const (
	// MaxQueuedMessages bounds the messages waiting to be written into a
	// protocol session: one more is refused (ErrTooManyQueued).
	MaxQueuedMessages = 16
	// AcceptWait is how long a message written waits for the agent's
	// acknowledgement before it is unconfirmed (Options.AcceptWait). It is
	// never written again.
	AcceptWait = 30 * time.Second
	// protocolReadyCap bounds a child's Begin.
	protocolReadyCap = 60 * time.Second
	// maxOpenSteps bounds the tool steps and streamed texts a session
	// follows at once: past it the oldest is no longer followed (its entry
	// stays as it was).
	maxOpenSteps = MaxTranscriptEntries
	// maxUnconfirmedKept bounds the unconfirmed messages kept for a late
	// acknowledgement.
	maxUnconfirmedKept = MaxQueuedMessages
	// maxPromptName bounds a prompt's byName, in runes.
	maxPromptName = 40
	// maxTurnMessage bounds the words a turn's done shows.
	maxTurnMessage = 200
)

// The words of the protocol way's refusals and answers (the plan's,
// design 13).
const (
	NotTerminalWords    = "This session is a chat: it has no terminal."
	NotProtocolWords    = "Stop is for a chat; use the agent's own key in its terminal."
	NoTurnWords         = "The agent is not working on anything."
	UnconfirmedWords    = "Sent, not yet confirmed."
	QueuedWords         = "Sends when the turn ends."
	TooManyQueuedWords  = "Too many messages are waiting."
	PermissionCardWords = "Answer this request with its own buttons."
	NoExpandWords       = "Not sent: here a message goes to the agent as plain text. Send it again, or use Terminal for a command."
	// OperatorOnlyWords refuse a line on a chat whose driver takes the
	// operator's own lines alone (OperatorOnlyLine without "Not sent: ").
	OperatorOnlyWords = "Not sent: " + OperatorOnlyLine
	// OperatorOnlyLine says who can message such a chat.
	OperatorOnlyLine = "only the person who runs this server, signed in to it directly, can message a Codex chat."
	// ChatNoCrewWords refuse a crew asked around a chat whose driver takes
	// the operator's own lines alone (TakesOperatorOnly): a crew member's
	// chat takes no one's lines (operatorChatLocked) and a crew member does
	// not move back to its terminal (CrewStaysWords). The agent that asked
	// is told the same words.
	ChatNoCrewWords = "A Codex chat cannot form a crew: it could not be told how it goes. Move it to its terminal first."

	// What a permission request's entry says once it is no longer open,
	// and what the agent is told with a deny.
	AnsweredByAgentWords   = "Answered by the agent's own rules."
	TurnStoppedWords       = "The turn was stopped."
	TooManyRequestsWords   = "Too many requests are waiting; this one was denied."
	EndedBeforeAnswerWords = "The session ended before anyone answered."

	// The notices the session writes itself.
	RestartedWords    = "The agent was started again to stop its turn."
	RestartFailWords  = "The agent could not be started again; the session ended."
	UnreadableWords   = "The agent sent something Conductor cannot read; the session ended."
	noticeRestarted   = "restarted"
	noticeRestartFail = "restart_failed"
	noticeUnreadable  = "unreadable"
	// noticeNotShown stands in the place of a request the budget of what
	// cards keep as drawn had no room for (ShownFullWords).
	noticeNotShown = "not_shown"
)

var (
	// ErrNotTerminal refuses a terminal's call (keys, a resize) on a
	// session that runs in the protocol way: nothing is written.
	ErrNotTerminal error = &wayWords{NotTerminalWords}
	// ErrNotProtocol refuses a protocol way's call (Interrupt) on a
	// session that runs in its terminal.
	ErrNotProtocol error = &wayWords{NotProtocolWords}
	// ErrNoTurn refuses an interrupt while no turn runs.
	ErrNoTurn error = &wayWords{NoTurnWords}
	// ErrNoExpand refuses a line that asks to go without the as-written mark
	// (Submission.Expand) where it cannot: from any connection but the
	// operator's own chat connection, with a question, a decision or a
	// relay, on a driver with no mark, on a session in its terminal.
	// Nothing is written: the line is never sent otherwise than asked.
	ErrNoExpand error = &wayWords{NoExpandWords}
	// ErrOperatorOnly refuses, on a chat whose driver takes the operator's
	// own lines alone (OperatorOnly), every line that is not the operator's
	// own chat connection's typed line: nothing is queued or written.
	ErrOperatorOnly error = &wayWords{OperatorOnlyWords}
	// ErrTooManyQueued refuses a message while MaxQueuedMessages wait.
	ErrTooManyQueued error = &wayWords{TooManyQueuedWords}
	// ErrUnconfirmed is a message's word when the agent did not
	// acknowledge it within AcceptWait (Submission.Finished): it was
	// written once and is never written again.
	ErrUnconfirmed error = &wayWords{UnconfirmedWords}
	// ErrPermissionCard refuses a line or an answer naming an open
	// permission request: it is answered with its own buttons alone.
	ErrPermissionCard error = &wayWords{PermissionCardWords}
)

// wayWords is an error whose words are a person's to read, one sentence
// as the plan gives it (design 13).
type wayWords struct{ words string }

func (e *wayWords) Error() string { return e.words }

// protocolWay is a session's state in the protocol way. Its fields are
// guarded by the session's lock.
type protocolWay struct {
	start    ProtocolStart
	name     string
	verbatim bool
	// operatorOnly says the driver takes the operator's own chat
	// connection's lines alone (its OperatorOnly).
	operatorOnly bool
	// gen counts the children the way started: an event from a child
	// before the current one is dropped.
	gen    uint64
	child  Child
	driver Protocol
	// readDone is closed as the current child's read returns.
	readDone chan struct{}
	// ctx ends with the session: what the way writes waits no longer.
	ctx    context.Context
	cancel context.CancelFunc

	// ready is closed once the first child's Begin returned nil.
	ready   chan struct{}
	isReady bool
	// readEnded says the first child's output ended before it was ready.
	readEnded  bool
	restarting bool
	stopping   bool
	// restartAtEnd says the driver asked for its child to be started again
	// at the turn's end (RestartProtocol), and restartCode and restartWords
	// are the notice that restart writes ("" for the interrupt's).
	restartAtEnd              bool
	restartCode, restartWords string

	// turns is Conductor's count of turns; inTurn says one runs (from
	// TurnStarted to TurnEnded), accepted that a message was taken since
	// the last turn's end, turnAt when the turn began (the session's
	// clock), and lastText the seq of its last words.
	turns    uint32
	inTurn   bool
	accepted bool
	// turnAsked says the agent asked in the turn under way with a question
	// that waits for nobody (standing.go).
	turnAsked bool
	// turnRefused says the turn under way refused such a line, which waits:
	// every line waits for that turn's end from here, in the order sent.
	turnRefused bool
	// sends counts the messages queued (queuedMessage.order).
	sends    uint64
	turnAt   time.Time
	lastText uint64
	// ended says a turn has ended: the conversation can be resumed.
	ended bool

	// The messages: written and waiting for the agent's acknowledgement
	// (inflight), waiting to be written (queue), held since a Stop until a
	// person sends them or takes them back (held, by seq: held.go), being
	// written (sending), and the last unconfirmed, by ref, for a late
	// acknowledgement. stops counts the interrupts being asked: while one
	// is, nothing is written, so that a turn ending before the agent's word
	// on it sends nothing it will hold.
	inflight    *queuedMessage
	queue       []*queuedMessage
	held        []*queuedMessage
	stops       int
	sending     bool
	unconfirmed []*queuedMessage
	// ownTurns are the written lines whose Submission.Turn waits for their
	// turn's end, at most maxOwnTurns, oldest first.
	ownTurns []*queuedMessage
	// kick wakes the sender.
	kick chan struct{}

	background bool
	// lastEvent is when the driver last handed an event over (wall clock).
	lastEvent time.Time

	// What the stream has open: tool steps and streamed texts by ref, in
	// the order they opened, and the permission requests, oldest first.
	tools     map[string]*openTool
	toolOrder []string
	texts     map[string]*openText
	textOrder []string
	perms     []*openPermission

	// The permission requests' own state (permission.go): requests counts
	// the RequestPermission calls under way (open, waiting or being
	// delivered) and waiting those that wait for their call's
	// announcement, woken as announced is closed; turnEnds counts the
	// turns' ends; asked and resulted are the calls of the current turn a
	// request was made for and that have a result; showing is the question the
	// attention shows of the list, under the attention it took the place
	// of, and aside the changes made meanwhile.
	requests  int
	waiting   int
	announced chan struct{}
	turnEnds  uint64
	asked     map[string]bool
	resulted  map[string]bool
	// typed are the question calls answered in the person's own words, and the
	// calls denied and plans sent back with them (typedWords), whose results
	// repeat them: kept past the call's result
	// and its turn, since the stream may announce a call again and end it
	// late, until a request is opened under the same reference (takeLocked).
	// A person's own answers alone add to it.
	typed map[string]typedCall
	// turnLines counts the lines written to the agent since the last turn
	// ended, turnOthers those of them that were not the operator's own
	// (operatorLine), and turnForeign those of the others that were not
	// the run's either (runLine): a skill call is put to the operator only
	// in a turn of lines all theirs or the run's (skillRefusedLocked).
	turnLines   int
	turnOthers  int
	turnForeign int
	// othersOnTheirWay are the lines not the operator's own written and
	// not yet let go, by ref, each with its class and as it counts at a
	// turn's end (keptLine); othersLost counts those past their bound,
	// counted as foreign at the next turn's end (noteWrittenLocked).
	othersOnTheirWay map[string]keptLine
	othersLost       int
	showing          string
	under            Attention
	aside            []asideChange

	// commands is the agent's own commands (commands.go): kept with the
	// chat, gone with it, sent to the operator's own chat connections alone.
	commands chatCommands
}

// queuedMessage is a message on its way into the conversation.
type queuedMessage struct {
	sub    Submission
	msg    Message
	seq    uint64
	by     string
	byName string
	claim  uint64
	timer  *time.Timer
	// state is its entry's state (a Prompt* state).
	state string
	// told says its Finished has been called.
	told bool
	// sentNow says a person sent it after it was held.
	sentNow bool
	// now says it goes into the turn under way (goesNowLocked).
	now bool
	// order is its place among all that were sent (queueLocked), which one
	// the turn refused goes back to.
	order uint64
	// card says it is the answer given on a question's card (standing.go):
	// seq is the card's own entry, which has no prompt's states
	// (promptLocked).
	card bool
	// turn is the agent's turn the line went into (Submission.Turn): set
	// as it is written, and moved to the one under way when the agent
	// names the line it took; turnBegun says that turn's start was told.
	turn      uint32
	turnBegun bool
}

type openTool struct {
	seq  uint64
	name string
	at   time.Time
	// rawName, digest and turn are what a permission request is bound
	// by: the tool's name and input's digest as the stream announced
	// them, and the turn it was announced in.
	rawName string
	digest  string
	turn    uint32
}

type openText struct {
	seq        uint64
	pending    string
	lastChange time.Time
	timer      *time.Timer
}

type openPermission struct {
	seq      uint64
	ref      string
	call     string
	question string
	// digest is the input's (inputSha256), stepDigest the announced call's
	// it was bound to (the input's own, unless the request named a step
	// input: PermissionRequest.StepInput), plain the question's plain
	// words' kind; held the POST that holds a request put to the prompt
	// tool (nil for an in-stream one); claim the operator's answer's while
	// it is checked, handed once its verdict is on its way; stop ends its
	// PermissionWait. kind is the request's sort (PermissionServer for one
	// a tool server passes on), server that server's name, offersSession
	// that it offers an answer for the rest of the child's session.
	// cardDigest is its card's (cardSha256), which an answer naming a card
	// must name. ask is the question it asks, for the agent's own question
	// tool's call, and input that call's, which its answer is made from.
	ask           *askedQuestion
	input         []byte
	digest        string
	stepDigest    string
	cardDigest    string
	plain         string
	kind          string
	server        string
	offersSession bool
	held          *heldRequest
	// standing says it is a question the agent asked without stopping its
	// turn (standing.go): no request waits for its answer. seq is 0 where
	// no card of it stands in the transcript.
	standing bool
	// shownAt is when the attention first showed it.
	shownAt *time.Time
	claim   uint64
	handed  bool
	stop    func() bool
	// stopped says a Stop was given to the agent while it waited
	// (Interrupt).
	stopped bool
}

// endWords is what a request that ends by itself says: that the turn was
// stopped, where a Stop was given to the agent while it waited or is being
// given now, else why. The caller holds s.mu.
func (r *openPermission) endWords(p *protocolWay, why string) string {
	if r.stopped || p.stops > 0 {
		return TurnStoppedWords
	}
	return why
}

// busyLocked says a message's turn is under way or a turn runs: the next
// message waits for the turn's end.
func (p *protocolWay) busyLocked() bool {
	return p.inTurn || p.accepted || p.inflight != nil || p.sending
}

// Way says how the session runs its agent: WayTerminal, or WayProtocol.
func (s *Local) Way() string {
	if s.way.Load() != nil {
		return WayProtocol
	}
	return WayTerminal
}

// TakesOperatorOnly says the session runs a chat whose driver takes the
// operator's own chat connection's lines alone (takesOperatorOnly): such a
// chat forms no crew (ChatNoCrewWords).
func (s *Local) TakesOperatorOnly() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.way.Load()
	return p != nil && p.operatorOnly
}

// Ready is closed once a protocol session's first child answered its
// driver's Begin; nil for a session that runs in its terminal.
func (s *Local) Ready() <-chan struct{} {
	if p := s.way.Load(); p != nil {
		return p.ready
	}
	return nil
}

// now is the protocol way's clock (Options.Now).
func (s *Local) now() time.Time {
	if s.opts.Now != nil {
		return s.opts.Now()
	}
	return time.Now()
}

func (s *Local) acceptWait() time.Duration {
	if s.opts.AcceptWait > 0 {
		return s.opts.AcceptWait
	}
	return AcceptWait
}

// enterProtocol puts the session in the protocol way: start's child on the
// agent's conversation, its output read at once, its driver's Begin
// waited for. A Begin that fails leaves the session in its terminal, the
// child ended. Only a session that runs in its terminal and has not ended
// enters it.
func (s *Local) enterProtocol(ctx context.Context, start ProtocolStart) error {
	_, err := s.enterProtocolGroup(ctx, start)
	return err
}

// enterProtocolGroup is enterProtocol answering, for a start whose child
// never became ready, that child's process group (Grouped), stopped: the
// move proves it gone before it goes back (I1).
func (s *Local) enterProtocolGroup(ctx context.Context, start ProtocolStart) (int, error) {
	if start == nil {
		return 0, errors.New("session: a protocol way needs its start")
	}
	s.mu.Lock()
	if s.info.Status.Ended() {
		s.mu.Unlock()
		return 0, ErrSessionEnded
	}
	if s.way.Load() != nil {
		s.mu.Unlock()
		return 0, errors.New("session: the session runs in the protocol way already")
	}
	conv := ""
	if s.info.AgentSession != nil {
		conv = s.info.AgentSession.ID
	}
	s.mu.Unlock()
	child, driver, err := start(ctx, conv)
	if err != nil {
		return 0, err
	}
	wctx, cancel := context.WithCancel(context.Background())
	p := &protocolWay{
		start: start, name: cutAt(driver.Name(), 32), verbatim: driver.Verbatim(), operatorOnly: takesOperatorOnly(driver),
		gen: 1, child: child, driver: driver, readDone: make(chan struct{}),
		ctx: wctx, cancel: cancel, ready: make(chan struct{}), kick: make(chan struct{}, 1),
		tools: map[string]*openTool{}, texts: map[string]*openText{},
		announced: make(chan struct{}), asked: map[string]bool{}, resulted: map[string]bool{}, typed: map[string]typedCall{}, othersOnTheirWay: map[string]keptLine{},
	}
	s.mu.Lock()
	if s.info.Status.Ended() || s.way.Load() != nil {
		s.mu.Unlock()
		cancel()
		_ = driver.CloseInput()
		_ = child.Stop(context.Background(), s.opts.StopGrace)
		return groupOf(child), ErrSessionEnded
	}
	s.way.Store(p)
	s.mu.Unlock()
	go s.readProtocol(p, p.gen, driver, child, p.readDone)
	bctx, bcancel := context.WithTimeout(ctx, protocolReadyCap)
	err = driver.Begin(bctx)
	bcancel()
	s.mu.Lock()
	if err == nil && p.readEnded {
		err = errors.New("session: the agent's output ended as it started")
	}
	if err == nil {
		p.isReady = true
		close(p.ready)
	}
	s.mu.Unlock()
	if err != nil {
		// Back to the terminal: the child that never became ready ends,
		// nothing it sent is applied, and a message queued meanwhile is
		// told why it was never written.
		var out applied
		s.mu.Lock()
		p.gen++
		s.way.Store(nil)
		for _, q := range p.queue {
			if q.claim != 0 {
				out.release = append(out.release, questionClaim{id: q.sub.Question, token: q.claim})
			}
			out.finish(q, SubmitResult{}, err)
		}
		p.queue = nil
		s.mu.Unlock()
		s.sendApplied(out)
		cancel()
		_ = driver.CloseInput()
		_ = child.Stop(context.Background(), s.opts.StopGrace)
		return groupOf(child), err
	}
	go s.protocolSender(p)
	p.wake()
	// Its Info says the way now.
	s.notifyChange()
	return 0, nil
}

// wake wakes the sender.
func (p *protocolWay) wake() {
	select {
	case p.kick <- struct{}{}:
	default:
	}
}

// readProtocol runs the driver's Read for the child of generation gen
// until its output ends. The end of the current child's output, not one
// the session caused (a restart, a stop), ends the session; a line the
// driver cannot read ends the child first, with a notice.
func (s *Local) readProtocol(p *protocolWay, gen uint64, d Protocol, child Child, done chan struct{}) {
	defer close(done)
	err := d.Read(p.ctx, protocolEvents{s: s, p: p, gen: gen})
	s.mu.Lock()
	if p.gen == gen && (!p.isReady || p.restarting) {
		// Ended before it was ready: its start fails (enterProtocol,
		// restartProtocol).
		p.readEnded = true
	}
	stale := p.gen != gen || p.restarting || p.stopping || !p.isReady || s.info.Status.Ended()
	s.mu.Unlock()
	if stale {
		return
	}
	var back backToTerminal
	if err != nil && errors.As(err, &back) && back.BackToTerminal() {
		// The driver says the chat cannot go on but its terminal can (an
		// agent not signed in, design 4): the session goes back to its
		// terminal on the same conversation, with the driver's sentence,
		// when it came into the chat by a move and nothing else is under
		// way. Otherwise it ends, as below.
		var out applied
		s.mu.Lock()
		back := chatBack{p: p, gen: gen, m: s.movedWith, why: cutAt(CleanMessage(err.Error()), MaxNoticeWords)}
		can := s.goBackLocked(back, &out)
		s.mu.Unlock()
		if can {
			s.sendApplied(out)
			go s.move(WayProtocol, WayTerminal, back.m, back.why)
			return
		}
	}
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, context.Canceled) {
		// The driver's error may name the end in its agent's words, or say
		// it has told the session already (EndNotice's empty code).
		code, words := noticeUnreadable, UnreadableWords
		var told endNoticer
		if errors.As(err, &told) {
			code, words = told.EndNotice()
		}
		var out applied
		s.mu.Lock()
		if code != "" {
			s.noticeLocked(p, code, words, &out)
		}
		s.mu.Unlock()
		s.sendApplied(out)
		_ = d.CloseInput()
		_ = child.Stop(context.Background(), s.opts.StopGrace)
	}
	select {
	case <-child.Done():
	case <-time.After(5 * time.Second):
	}
	s.markEnded(StatusExited)
}

// protocolSender writes the queued messages, one at a time, each once,
// none while a turn is under way, until the session ends.
func (s *Local) protocolSender(p *protocolWay) {
	for {
		if hook := s.senderRests.Load(); hook != nil {
			(*hook)()
		}
		select {
		case <-p.kick:
		case <-p.ctx.Done():
			return
		}
		for s.sendNext(p) {
		}
	}
}

// nextLocked is the place in the queue of the message to write now, -1 for
// none: the oldest while nothing is under way, else the oldest that goes into
// the turn under way, once what was written before it was taken. The caller
// holds s.mu.
func (p *protocolWay) nextLocked() int {
	switch {
	case len(p.queue) == 0:
		return -1
	case !p.busyLocked():
		return 0
	case p.sending || p.inflight != nil:
		return -1
	}
	return slices.IndexFunc(p.queue, func(q *queuedMessage) bool { return q.now })
}

// sendNext writes the next queued message, when one is to be written now
// (nextLocked); it reports whether it took one.
func (s *Local) sendNext(p *protocolWay) bool {
	s.mu.Lock()
	if s.info.Status.Ended() || s.moveDone != nil || p.stopping || p.restarting || !p.isReady || p.stops > 0 {
		s.mu.Unlock()
		return false
	}
	next := p.nextLocked()
	if next < 0 {
		s.mu.Unlock()
		return false
	}
	// A message for the turn under way, and the turn it goes into.
	into, turn := p.busyLocked(), p.turnOfLocked(true)
	q := p.queue[next]
	p.queue = slices.Delete(p.queue, next, next+1)
	// One that finds no turn under way is a turn of its own, as any other.
	q.now = into
	var out applied
	if err := (writeWait{from: submissionFrom(q.sub), gone: q.sub.Withdrawn}).withdrawn(); err != nil {
		// Its sender no longer stands: never written.
		s.neverSentLocked(q, err, &out)
		s.mu.Unlock()
		s.sendApplied(out)
		return true
	}
	out.unpin = append(out.unpin, q.seq)
	// In flight from before its write: the agent's acknowledgement may
	// come before Send returns. Sending, the session is not at rest: no
	// move between the ways begins while the message's credential is
	// taken and it is sent.
	p.sending, p.inflight = true, q
	// Counted for the turn it is written into before it is written: one
	// whose write fails may have reached the agent.
	note := p.noteWrittenLocked(q, s.runMemberLocked())
	d := p.driver
	s.mu.Unlock()
	if hook := s.beforeSendHold.Load(); hook != nil {
		(*hook)()
	}
	// The sender's credential, taken and asked as the terminal's writer
	// takes a write's (newWrite), outside the session's lock: one that no
	// longer stands withdraws the message, never written, its question's
	// claim let go so the question waits again, and what was counted for
	// it taken back.
	held, err := sendHold(q.sub)
	if err != nil {
		s.mu.Lock()
		p.sending = false
		if p.inflight == q {
			p.inflight = nil
		}
		p.unnoteLocked(note)
		s.promptLocked(q, PromptWithdrawn, 0, &out)
		out.release = append(out.release, questionClaim{id: q.sub.Question, token: q.claim})
		out.finish(q, SubmitResult{}, err)
		s.mu.Unlock()
		s.sendApplied(out)
		return true
	}
	if q.claim != 0 {
		// A reply's claim resolves its question as its write is made, as
		// a line's Enter does in the terminal: before the agent's turn,
		// which takes the question's place, can begin.
		by := ""
		if q.sub.By != nil {
			by = q.sub.By.ID
		}
		s.resolve(q.sub.Question, q.claim, by, q.byName, q.sub.ReqID, nil)
	}
	// Before the turn it begins can: one that no message began is the agent's own.
	s.PromptTaken()

	sent := letGoOnceSent(held)
	msg := q.msg
	msg.Now = into
	err = d.Send(p.ctx, msg)
	sent()

	s.mu.Lock()
	p.sending = false
	if into && errors.Is(err, ErrNotRunning) && p.inflight == q {
		p.unnoteLocked(note)
		s.notTakenLocked(p, q, true, &out)
		s.mu.Unlock()
		s.sendApplied(out)
		return true
	}
	if !into {
		turn = p.turns + 1
	}
	if err != nil {
		// A write that failed may have written some of it: never written
		// again, and never said taken.
		p.othersOnceMoreLocked(q.msg.Ref)
		if p.inflight == q {
			p.inflight = nil
		}
		if q.state != PromptAccepted {
			q.state = PromptUnconfirmed
			s.promptLocked(q, PromptUnconfirmed, 0, &out)
			if q.card {
				s.lostLocked(q, &out)
			}
		}
		out.finish(q, SubmitResult{}, err)
		out.kick = p
		s.mu.Unlock()
		s.sendApplied(out)
		return true
	}
	if q.sub.Turn != nil {
		// Its turn is the next, none running while a line is written, but
		// for one that goes into the turn under way.
		if q.state != PromptAccepted {
			q.turn = turn
		}
		p.ownTurns = append(p.ownTurns, q)
		if len(p.ownTurns) > maxOwnTurns {
			p.ownTurns = p.ownTurns[1:]
		}
	}
	if q.state != PromptAccepted && p.inflight == q {
		q.state = PromptWritten
		s.promptLocked(q, PromptWritten, turn, &out)
		q.timer = time.AfterFunc(s.acceptWait(), func() { s.unconfirm(p, q) })
	}
	if q.sub.By == nil && (q.sub.Question == "" || q.sub.Decision != "") {
		// A line Conductor wrote itself, as the terminal's typedEntry
		// records one.
		out.records = append(out.records, ActivityEntry{Type: ActivityInput, ByName: q.byName, Message: q.msg.Text, Op: OpTyped})
	}
	s.mu.Unlock()
	s.sendApplied(out)
	return true
}

// sendHold takes the credential a chat's message is sent under, as the
// terminal's writer takes a write's (newWrite): the submission's Hold,
// else that of the subscription it came from (AttachOptions.Hold); nil for
// none. Asked at once (Held.Stands), the commit boundary just before the
// send. An error, taken or asked, refuses the send (a kind of ErrRevoked),
// the credential let go.
func sendHold(sub Submission) (Held, error) {
	hold := sub.Hold
	if hold == nil {
		if from := submissionFrom(sub); from != nil {
			hold = from.hold
		}
	}
	if hold == nil {
		return nil, nil
	}
	held, err := hold()
	if err != nil {
		return nil, asRevoked(err)
	}
	if held == nil {
		return nil, nil // let through with nothing to hold, as the writer does
	}
	if err := held.Stands(); err != nil {
		held.Release()
		return nil, asRevoked(err)
	}
	return held, nil
}

// letGoOnceSent holds held while a message is sent: the returned func,
// called once the send has returned, lets it go; it is let go sooner once
// whoever ends the credential stops waiting for the send
// (Held.Cancelled). Nothing for no credential.
func letGoOnceSent(held Held) func() {
	if held == nil {
		return func() {}
	}
	sent, watched := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(watched)
		select {
		case <-held.Cancelled():
		case <-sent:
		}
		held.Release()
	}()
	return func() {
		close(sent)
		<-watched
	}
}

// unconfirm is a written message's AcceptWait passed with no
// acknowledgement: unconfirmed, never written again.
func (s *Local) unconfirm(p *protocolWay, q *queuedMessage) {
	var out applied
	s.mu.Lock()
	if p.inflight != q || q.told {
		s.mu.Unlock()
		return
	}
	s.unconfirmLocked(p, q, &out)
	s.mu.Unlock()
	s.sendApplied(out)
}

// unconfirmLocked marks the message in flight unconfirmed and tells its
// sender so. The caller holds s.mu.
func (s *Local) unconfirmLocked(p *protocolWay, q *queuedMessage, out *applied) {
	if q.timer != nil {
		q.timer.Stop()
	}
	p.inflight = nil
	q.state = PromptUnconfirmed
	s.promptLocked(q, PromptUnconfirmed, 0, out)
	p.unconfirmed = append(p.unconfirmed, q)
	if len(p.unconfirmed) > maxUnconfirmedKept {
		// No longer followed: never said taken here.
		p.othersOnceMoreLocked(p.unconfirmed[0].msg.Ref)
		p.unconfirmed = p.unconfirmed[1:]
	}
	out.finish(q, SubmitResult{Unconfirmed: true}, ErrUnconfirmed)
	out.kick = p
}

// submissionFrom is whose connection a submission is.
func submissionFrom(sub Submission) *Subscription {
	if sub.By != nil {
		return sub.By
	}
	return sub.From
}

// ProtocolLine cleans a message's text for the protocol way: its line
// breaks kept (a carriage return and line feed, or a lone carriage return,
// one line feed), a tab a space, every other control character dropped.
func ProtocolLine(text string) string {
	text = strings.ReplaceAll(strings.ToValidUTF8(text, ""), "\r\n", "\n")
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		switch {
		case r == '\n':
			return r
		case r == '\r':
			return '\n'
		case r == '\t':
			return ' '
		case unicode.IsControl(r):
			return -1
		}
		return r
	}, text))
}

// refusesAsNotOwnLocked says the chat p refuses a line as not the
// operator's own (ErrOperatorOnly): on a driver that takes the operator's
// own chat connection's lines alone, a line relayed for someone (relayed)
// and every line of a connection that is not the operator's own chat
// connection (operatorChatLocked). Submit refuses by it, and a viewer is
// told by it that its lines cannot reach the chat (Welcome.NoMessage,
// Way.NoMessage): one rule for both. The caller holds s.mu.
func (s *Local) refusesAsNotOwnLocked(p *protocolWay, by *Subscription, relayed bool) bool {
	return p.operatorOnly && (relayed || !s.operatorChatLocked(by))
}

// mayExpandLocked says by may send sub for the agent to expand (I19). The
// caller holds s.mu.
func (s *Local) mayExpandLocked(p *protocolWay, by *Subscription, sub Submission) bool {
	return sub.Question == "" && sub.Decision == "" && sub.From == nil && p.verbatim && s.operatorChatLocked(by)
}

// chatBack is a chat's own way back to its terminal (a signed-out agent):
// the way and child it came from, what the move to the chat moved with,
// and the driver's sentence.
type chatBack struct {
	p   *protocolWay
	gen uint64
	m   MoveStarts
	why string
}

// goBackLocked begins b's way back when it can be made (it came into the
// chat by a move, nothing else is under way, its child is still the current
// one): every open request closed with the driver's sentence (nothing is
// written for it: its child is ending) and the move begun; the caller
// starts it (move) after sending out. The caller holds s.mu.
func (s *Local) goBackLocked(b chatBack, out *applied) bool {
	if b.m.Terminal == nil || s.moveDone != nil || s.way.Load() != b.p || b.p.gen != b.gen || b.p.stopping || b.p.restarting || s.info.Status.Ended() {
		return false
	}
	if len(b.p.perms) > 0 {
		out.event = "permission_withdrawn"
	}
	for len(b.p.perms) > 0 {
		s.closePermissionLocked(b.p, b.p.perms[0], PermissionWithdrawn, b.why, nil, out)
	}
	out.replies = nil
	s.beginMoveLocked()
	return true
}

// takesOperatorOnly says the driver d takes the operator's own chat
// connection's lines alone: its word, where it says one (Codex's); every
// other driver takes lines as before.
func takesOperatorOnly(d Protocol) bool {
	o, ok := d.(interface{ OperatorOnly() bool })
	return ok && o.OperatorOnly()
}

// submitProtocol is Submit on a session that runs in the protocol way: the
// guards that are not the terminal's (role, which Submit has looked at,
// length, the sender withdrawn, the session ended, the question and
// decision rules), then the message queued and ErrSubmitPending at once.
// A line naming an open permission request is refused before any claim
// (ErrPermissionCard). With UnlessWaiting nothing is queued while a
// question shows or a turn is under way. A message is written once the
// turn before it has ended, in order, each once; Finished is told Entered
// at the agent's acknowledgement, or Unconfirmed (ErrUnconfirmed) once
// AcceptWait has passed from the write.
func (s *Local) submitProtocol(p *protocolWay, sub Submission) (SubmitResult, error) {
	var res SubmitResult
	text := ProtocolLine(sub.Text)
	if len(text) > MaxSubmitText {
		return res, ErrTextTooLong
	}
	if err := (writeWait{from: submissionFrom(sub), gone: sub.Withdrawn}).withdrawn(); err != nil {
		return res, err
	}
	s.mu.Lock()
	if s.info.Status.Ended() {
		s.mu.Unlock()
		return res, ErrSessionEnded
	}
	if s.moveDone != nil || s.way.Load() != p {
		// A move began since Submit looked (move.go): refused here, under
		// the lock the move begins under, never queued on a way that ends.
		s.mu.Unlock()
		return res, ErrMoving
	}
	if s.refusesAsNotOwnLocked(p, sub.By, sub.From != nil) {
		// A driver that takes the operator's own lines alone: a link's
		// viewer's, a relayed one, a run's, a quiet connection's, a peer's
		// over the host link and every line Conductor writes itself are
		// refused before anything is queued.
		s.mu.Unlock()
		return res, ErrOperatorOnly
	}
	if sub.Question != "" && s.permissionQuestionLocked(sub.Question) {
		s.mu.Unlock()
		return res, ErrPermissionCard
	}
	if sub.Question != "" {
		if err := s.waitsLocked(sub.Question, sub.Decision); err != nil {
			s.mu.Unlock()
			return res, err
		}
	}
	showing := s.info.Attention.State == AttentionNeedsInput
	if sub.Decision != "" && s.info.Attention.Decision != "" {
		showing = false
	}
	if sub.UnlessWaiting && (showing || p.busyLocked() || len(p.queue) > 0) {
		// Said apart: a question waits for a person, a turn ends by itself.
		res.InTurn = !showing
		s.mu.Unlock()
		return res, nil
	}
	// A held line takes a place of those that wait; a line that goes at
	// once needs none, and has as many places again of its own.
	now, places := p.goesNowLocked(), MaxQueuedMessages
	if now {
		places *= 2
	}
	waits := !now && (p.busyLocked() || p.stops > 0 || p.restarting || len(p.queue) > 0)
	if len(p.queue) >= places || waits && len(p.queue)+len(p.held) >= MaxQueuedMessages {
		s.mu.Unlock()
		return res, ErrTooManyQueued
	}
	q := &queuedMessage{sub: sub, msg: Message{Ref: NewID(), Text: text}, by: "conductor", byName: CleanName(sub.ByName), state: PromptQueued}
	// I19: the one place a message is sent without the as-written mark.
	// Only the operator's own chat connection's typed line, naming no
	// question or decision and relaying nobody, on a driver that has a mark.
	// Asked anywhere else, the line is refused, never sent as something it
	// did not ask to be (ErrNoExpand).
	if sub.Expand {
		if !s.mayExpandLocked(p, sub.By, sub) {
			s.mu.Unlock()
			return res, ErrNoExpand
		}
		q.msg.Expand = true
	}
	// A person's own line (By: their connection) is theirs; a line someone
	// sent on for its author (From alone: a people's chat's message) is
	// Conductor's, carrying its author's name (Submission.ByPerson), the
	// connection that sent it on what authorises and withdraws it.
	shownName := oneLine(nameWords(sub.ByName), maxPromptName)
	if sub.By != nil {
		q.by = "person"
		q.byName = sub.By.answerer()
		shownName = oneLine(nameWords(q.byName), maxPromptName)
	}
	if sub.ByPerson && q.by == "conductor" && shownName == "" {
		// A person's words with no name left once cleaned are a nameless
		// person's, as everywhere else: never an entry that says byPerson
		// with no name.
		shownName = GuestName
	}
	if sub.Question != "" {
		token, err := s.claimLocked(sub.Question, sub.Decision)
		if err != nil {
			s.mu.Unlock()
			return res, err
		}
		q.claim = token
	}
	e := TranscriptEntry{Kind: EntryPrompt, Turn: p.turns + 1, By: q.by, ByName: shownName, State: PromptQueued, Expanded: q.msg.Expand,
		ByPerson: sub.ByPerson && q.by == "conductor"}
	if now {
		// It waits for nothing: never shown as waiting for the turn's end.
		q.now, e.State, e.Turn = true, PromptWritten, p.turnOfLocked(true)
	}
	if sub.Question != "" {
		// An answer carries the question it answers and never its text:
		// its sender's own page shows it (the people's chat's rule).
		e.Answers = sub.Question
	} else {
		e.Text = cutAt(text, MaxEntryText)
	}
	var out applied
	out.event = "submit"
	if sub.Question == "" && sub.By != nil {
		s.answerStandingLocked(p, sub.By, sub.ReqID, &out)
	}
	q.seq = s.addEntryLocked(e, &out)
	// Kept while it waits: every window shows what may still be sent.
	s.transcript.pin(q.seq, true)
	p.queueLocked(q, len(p.queue))
	// The sender is told which entry its line made (Submission.Entry) here,
	// under the lock, before the entry's frame goes to anyone: every frame
	// of an entry is queued under s.mu (sendEntries, from this step's
	// sendApplied below or from any later event that revises it, such as a
	// move's leaving or the writer's), so none can come first; on the
	// sender's own connection the word comes before the entry, and its page
	// draws the entry and gives up its own row in one redraw.
	if sub.Entry != nil {
		sub.Entry(q.seq)
	}
	// Appended: a chat a fresh move began is no longer unused, whatever
	// becomes of the message.
	s.freshUnused = false
	out.kick = p
	s.mu.Unlock()
	s.sendApplied(out)
	return res, ErrSubmitPending
}

// isPermissionQuestion is permissionQuestionLocked, its lock taken.
func (s *Local) isPermissionQuestion(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.permissionQuestionLocked(id)
}

// permissionQuestionLocked says id names an open permission request's
// question. The caller holds s.mu.
func (s *Local) permissionQuestionLocked(id string) bool {
	if att := s.info.Attention; att.ID == id && att.Source == SourceProtocol && att.Kind == KindPermission {
		return true
	}
	if p := s.way.Load(); p != nil {
		for _, r := range p.perms {
			if r.question == id {
				return true
			}
		}
	}
	return false
}

// Interrupt ends the turn a protocol session's agent runs, keeping the
// conversation: a controller's (by nil for Conductor's own). The turn's
// end arrives from the agent; an agent that offers no interrupt
// (ErrNoInterrupt) has its child ended and started again on the same
// conversation, the session open. What was written in the chat's box and waited as
// it was asked is held once the request was given to the agent (holdLocked),
// whatever the agent answers later, and goes as it would have when it could
// not be given. ErrNotProtocol on a session that runs
// in its terminal, ErrReadOnly for a view role, ErrNoTurn while no turn
// is under way.
func (s *Local) Interrupt(ctx context.Context, by *Subscription) error {
	if s.Moving() {
		// Between ways (move.go): nothing is stopped until the move ends.
		return ErrMoving
	}
	p := s.way.Load()
	if p == nil {
		return ErrNotProtocol
	}
	if by != nil && by.Role != RoleControl {
		return ErrReadOnly
	}
	s.mu.Lock()
	if s.info.Status.Ended() {
		s.mu.Unlock()
		return ErrSessionEnded
	}
	if s.moveDone != nil {
		s.mu.Unlock()
		return ErrMoving
	}
	if !p.isReady || p.restarting || p.stopping || !(p.inTurn || p.accepted || p.inflight != nil) {
		s.mu.Unlock()
		return ErrNoTurn
	}
	d, gen, waiting := p.driver, p.gen, slices.Clone(p.queue)
	standing, turnEnds := p.standingLocked(), p.turnEnds
	p.stops++
	s.mu.Unlock()
	err := d.Interrupt(ctx)
	restart := errors.Is(err, ErrNoInterrupt)
	out := applied{event: "interrupt", kick: p}
	s.mu.Lock()
	p.stops--
	if err == nil || restart {
		s.holdLocked(p, waiting, &out)
		// The question goes with the turn, and what is written from here
		// waits for the stopped turn's end.
		if standing != nil && s.listedLocked(p, standing) {
			s.closePermissionLocked(p, standing, PermissionWithdrawn, TurnStoppedWords, nil, &out)
		}
		if p.turnEnds == turnEnds {
			p.turnAsked = false
			for _, r := range p.perms {
				r.stopped = true
			}
		}
	}
	restarts := restart && p.gen == gen && !p.restarting && !p.stopping && !s.info.Status.Ended()
	if restarts {
		p.restarting = true
	}
	s.mu.Unlock()
	s.sendApplied(out)
	if restarts {
		go s.restartProtocol(p)
	}
	if restart {
		return nil
	}
	return err
}

// restartProtocol ends the child whose agent offers no interrupt and starts
// it again on the same conversation: the turn ends interrupted, a notice
// says so, and the session stays open. A start that fails ends the session.
func (s *Local) restartProtocol(p *protocolWay) {
	var out applied
	out.event = "restart"
	s.mu.Lock()
	p.gen++
	// This restart is the one a restart at the turn's end asked for, if one
	// did: none is left for the next turn's end.
	p.restartAtEnd = false
	oldDriver, oldChild, oldRead := p.driver, p.child, p.readDone
	if q := p.inflight; q != nil && !q.told {
		// Written to the child that ends: never written again.
		s.unconfirmLocked(p, q, &out)
	}
	if p.inTurn || p.accepted {
		s.endTurnLocked(p, "interrupted", Usage{}, &out)
	}
	s.endStandingLocked(p, &out)
	p.othersToNewChildLocked()
	conv := ""
	if s.info.AgentSession != nil {
		conv = s.info.AgentSession.ID
	}
	s.mu.Unlock()
	s.sendApplied(out)

	_ = oldDriver.CloseInput()
	_ = oldChild.Stop(context.Background(), s.opts.StopGrace)
	select {
	case <-oldRead:
	case <-time.After(s.opts.StopGrace + 5*time.Second):
	}
	fail := func() {
		var out applied
		s.mu.Lock()
		p.restarting = false
		if !s.info.Status.Ended() && !p.stopping {
			s.noticeLocked(p, noticeRestartFail, RestartFailWords, &out)
		}
		s.mu.Unlock()
		s.sendApplied(out)
		s.markEnded(StatusExited)
	}
	ctx, cancel := context.WithTimeout(p.ctx, protocolReadyCap)
	defer cancel()
	child, driver, err := p.start(ctx, conv)
	if err != nil {
		fail()
		return
	}
	s.mu.Lock()
	if s.info.Status.Ended() || p.stopping {
		s.mu.Unlock()
		_ = driver.CloseInput()
		_ = child.Stop(context.Background(), s.opts.StopGrace)
		return
	}
	// The new child's work is its own: what the old one reported running
	// ended with its group.
	p.child, p.driver, p.readDone, p.readEnded, p.background = child, driver, make(chan struct{}), false, false
	gen, done := p.gen, p.readDone
	s.mu.Unlock()
	go s.readProtocol(p, gen, driver, child, done)
	err = driver.Begin(ctx)
	// The output's end and the restart's end are judged in one lock section:
	// an end that comes between them is seen here, or by readProtocol once
	// restarting is false.
	s.mu.Lock()
	if err == nil && p.readEnded {
		err = errors.New("session: the agent's output ended as it started")
	}
	if err != nil {
		s.mu.Unlock()
		fail()
		_ = driver.CloseInput()
		_ = child.Stop(context.Background(), s.opts.StopGrace)
		return
	}
	out = applied{event: "restarted", kick: p}
	p.restarting = false
	code, words := noticeRestarted, RestartedWords
	if p.restartCode != "" {
		code, words = p.restartCode, p.restartWords
		p.restartCode, p.restartWords = "", ""
	}
	s.noticeLocked(p, code, words, &out)
	s.mu.Unlock()
	s.sendApplied(out)
}

// stopProtocol is Stop on a session in the protocol way: every open
// permission request denied, then the agent's input closed, then the
// child stopped (StopGrace), then the session ended.
func (s *Local) stopProtocol(ctx context.Context, p *protocolWay) error {
	var out applied
	out.event = "stop"
	s.mu.Lock()
	ended := s.info.Status.Ended()
	s.stopRequested = true
	p.stopping = true
	child, d := p.child, p.driver
	p.announceLocked()
	for len(p.perms) > 0 {
		s.closePermissionLocked(p, p.perms[0], PermissionDenied, EndedBeforeAnswerWords, nil, &out)
	}
	replies := out.replies
	out.replies = nil
	s.mu.Unlock()
	s.sendApplied(out)
	select {
	case <-child.Done():
		if ended {
			return nil
		}
	default:
	}
	for _, r := range replies {
		_ = d.Reply(ctx, r.ref, r.v)
	}
	_ = d.CloseInput()
	err := child.Stop(ctx, s.opts.StopGrace)
	s.markEnded(StatusStopped)
	return err
}

// endProtocolLocked is the protocol way's part of the session's end
// (markEnded): what waits to be written, or for its acknowledgement, is
// told the session ended, the open requests are denied, and nothing the
// way runs waits any more. It returns what to do once the lock is let go.
// The caller holds s.mu.
func (s *Local) endProtocolLocked() func() {
	p := s.way.Load()
	if p == nil {
		return func() {}
	}
	var out applied
	out.event = "ended"
	p.announceLocked()
	for len(p.perms) > 0 {
		s.closePermissionLocked(p, p.perms[0], PermissionDenied, EndedBeforeAnswerWords, nil, &out)
	}
	out.replies = nil
	for _, q := range p.queue {
		if q.card {
			// An answer given and never written: its card says so.
			s.lostLocked(q, &out)
		}
	}
	pending := slices.Concat(p.queue, p.held)
	for _, q := range pending {
		out.unpin = append(out.unpin, q.seq)
	}
	for _, q := range p.held {
		// Never sent, and nobody is left to send it.
		s.reviseLocked(q.seq, func(e *TranscriptEntry) { e.State = PromptWithdrawn }, &out)
	}
	if p.inflight != nil {
		pending = append(pending, p.inflight)
	}
	p.queue, p.held, p.inflight, p.ownTurns = nil, nil, nil, nil
	for _, q := range pending {
		if q.timer != nil {
			q.timer.Stop()
		}
		if q.claim != 0 {
			out.settle = append(out.settle, questionClaim{id: q.sub.Question, token: q.claim})
		}
		out.finish(q, SubmitResult{}, ErrSessionEnded)
	}
	for _, t := range p.texts {
		if t.timer != nil {
			t.timer.Stop()
		}
	}
	p.cancel()
	return func() { s.sendApplied(out) }
}

// applied is what an event applied under the session's lock leaves to do
// once it is let go, in this order: the captured bytes to the
// copied-output check, the test's seam, the attention change, the
// activity entries, the entries' TRANSCRIPT frames (sendEntries), the
// requests' replies, the claims, the submissions' words, the sender woken.
type applied struct {
	event string
	id    string
	// anyWay sends its entries whichever way the session runs now: a
	// move's notice, made once the session runs its new way, the terminal
	// among them.
	anyWay   bool
	captured []capturedPiece
	attn     *attnChange
	records  []ActivityEntry
	// server are entries the server vouches for (RecordServer).
	server   []ActivityEntry
	replies  []verdictReply
	release  []questionClaim
	settle   []questionClaim
	finished []func()
	conv     string
	resumed  bool
	// kick is the chat whose sender is to look at its queue again.
	kick *protocolWay
	// entries are the seqs of the entries the event added or revised.
	entries []uint64
	// unpin are the seqs of the messages that wait no more: kept until
	// their last revision was sent (entries), then let go, so that the
	// ring's bounds never take a row's end from the windows that show it.
	unpin []uint64
	// own are the attention entries of a permission request shown,
	// recorded as the session's own; replay the attention changes kept
	// aside while requests showed, applied once none is open; changed
	// says what the session shows changed (OnChange).
	own     []ActivityEntry
	replay  []asideChange
	changed bool
}

// capturedPiece is bytes a driver captured (OnCaptured, whole), with the
// key the transcript keeps them under (OnTranscriptPiece, cut as kept).
type capturedPiece struct {
	key string
	b   []byte
	// again says the bytes reached OnCaptured already: they are only kept
	// under one more key (words that went on into a new entry).
	again bool
}

// pieceKey is a transcript piece's key: "<seq>/<part>".
func pieceKey(seq uint64, part string) string { return strconv.FormatUint(seq, 10) + "/" + part }

type attnChange struct {
	state   AttentionState
	message string
	kind    string
}

type verdictReply struct {
	d   Protocol
	ref string
	v   Verdict
}

// maxOwnTurns bounds the written lines that wait for their turn's end
// (protocolWay.ownTurns).
const maxOwnTurns = 16

// tookInLocked moves q's turn to the one that took it, the agent having
// named it: the one under way, else the next. The caller holds s.mu.
func (p *protocolWay) tookInLocked(q *queuedMessage) {
	if q.sub.Turn == nil {
		return
	}
	q.turn = p.turns + 1
	if p.inTurn {
		q.turn = p.turns
	}
}

// ownTurnsLocked tells the written lines whose turn (Submission.Turn) it
// is that turn p.turns began (ended false) or ended with kind: a line whose
// turn is this one is told its start, and at an end every line whose turn
// is this one or one before it (a turn whose start the agent did not
// tell) is told its end, its start first, and is done with. The caller
// holds s.mu.
func (p *protocolWay) ownTurnsLocked(ended bool, kind string, out *applied) {
	kept := p.ownTurns[:0]
	for _, q := range p.ownTurns {
		f := q.sub.Turn
		switch {
		case !ended && q.turn == p.turns && !q.turnBegun:
			q.turnBegun = true
			out.finished = append(out.finished, func() { f(false, "") })
		case ended && q.turn != 0 && q.turn <= p.turns:
			if !q.turnBegun {
				q.turnBegun = true
				out.finished = append(out.finished, func() { f(false, "") })
			}
			out.finished = append(out.finished, func() { f(true, kind) })
			continue
		}
		kept = append(kept, q)
	}
	clear(p.ownTurns[len(kept):])
	p.ownTurns = kept
}

// finish tells q's Finished res and err, once.
func (out *applied) finish(q *queuedMessage, res SubmitResult, err error) {
	if q.told {
		return
	}
	q.told = true
	if f := q.sub.Finished; f != nil {
		out.finished = append(out.finished, func() { f(res, err) })
	}
}

// sendApplied does what an applied event left to do (applied).
func (s *Local) sendApplied(out applied) {
	if hook := s.beforePieces.Load(); hook != nil && out.event != "" {
		(*hook)(out.event)
	}
	s.handPieces(&out)
	if hook := s.afterApply.Load(); hook != nil && out.event != "" {
		(*hook)(out.event)
	}
	if a := out.attn; a != nil {
		_ = s.setAttentionLooked(a.state, a.message, SourceProtocol, a.kind, nil, unlessEnded, anyTurn, 0, "")
	}
	for _, e := range out.records {
		s.Record(e)
	}
	for _, e := range out.server {
		s.RecordServer(e)
	}
	for _, e := range out.own {
		s.recordOwn(e, AttentionNeedsInput, KindPermission)
	}
	for _, c := range out.replay {
		if !c.hasOpt {
			_ = s.setAttentionLooked(c.state, c.message, c.source, c.kind, c.options, c.rules, c.turn, 0, c.plan)
			continue
		}
		_ = s.setAttentionLooked(c.state, c.message, c.source, c.kind, c.options, c.rules, c.turn, 0, c.plan, c.opt)
	}
	if out.changed {
		s.notifyChange()
	}
	if len(out.entries) > 0 {
		s.sendEntries(out.entries, out.anyWay)
	}
	if len(out.unpin) > 0 {
		s.mu.Lock()
		for _, seq := range out.unpin {
			if p := s.way.Load(); p != nil && slices.ContainsFunc(p.queue, func(q *queuedMessage) bool { return q.seq == seq }) {
				// Refused by the turn it was written into: it waits again.
				continue
			}
			s.transcript.pin(seq, false)
		}
		s.mu.Unlock()
	}
	for _, r := range out.replies {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), s.opts.StopGrace)
			defer cancel()
			_ = r.d.Reply(ctx, r.ref, r.v)
		}()
	}
	for _, c := range out.release {
		if c.token != 0 {
			s.release(c.id, c.token)
			s.claimSettled(c.id, c.token)
		}
	}
	for _, c := range out.settle {
		s.claimSettled(c.id, c.token)
	}
	if out.conv != "" {
		s.ReportAgentSession(out.conv, PolicyLatest, out.resumed)
	}
	for _, f := range out.finished {
		f()
	}
	if out.kick != nil {
		out.kick.wake()
	}
	// A move noted during the turn, made once the session is at rest
	// (move.go): the event may have ended what held it.
	s.tryNoted()
}

// handPieces hands the copied-output check what out captured and the keys
// the transcript let go since the last hand-over, under piecesMu, so that
// no other event's hand-over runs between: a piece is handed on only while
// the transcript still keeps what it belongs to (keeps, read with the keys
// let go in one hold of mu), and one handed on is let go after it, by the
// hand-over that takes its key. A piece whose entry or part went before
// its hand-over is not handed on. OnCaptured, which names no key, has
// every byte captured. Once the session is removed (StopPieces), nothing
// is handed on.
func (s *Local) handPieces(out *applied) {
	if !s.piecesMu.TryLock() {
		if hook := s.piecesWait.Load(); hook != nil {
			(*hook)()
		}
		s.piecesMu.Lock()
	}
	defer s.piecesMu.Unlock()
	if s.piecesStopped {
		return
	}
	var dropped []string
	var kept []bool
	pieces := s.opts.OnTranscriptPiece != nil && len(out.captured) > 0
	if s.opts.OnTranscriptDropped != nil || pieces || out.id == "" && len(out.captured) > 0 {
		s.mu.Lock()
		if s.opts.OnTranscriptDropped != nil {
			dropped = s.transcript.takeDropped()
		}
		if out.id == "" && (len(out.captured) > 0 || len(dropped) > 0) {
			out.id = s.info.ID
		}
		if pieces {
			kept = make([]bool, len(out.captured))
			for i, c := range out.captured {
				kept[i] = c.key != "" && s.transcript.keeps(c.key)
			}
		}
		s.mu.Unlock()
	}
	if hook := s.inPieces.Load(); hook != nil && out.event != "" {
		(*hook)(out.event)
	}
	for i, c := range out.captured {
		if len(c.b) == 0 {
			continue
		}
		if s.opts.OnCaptured != nil && !c.again {
			s.opts.OnCaptured(out.id, c.b)
		}
		if pieces && kept[i] {
			// What the transcript keeps of it: a part past its bound is
			// kept cut, and nothing past the cut is ever shown; a card's
			// text and a request's strings are kept whole, to their own
			// bounds (PieceKeep).
			b := c.b
			if keep := PieceKeep(c.key); len(b) > keep {
				b = b[:keep]
			}
			s.opts.OnTranscriptPiece(out.id, c.key, b)
		}
	}
	if len(dropped) > 0 {
		s.opts.OnTranscriptDropped(out.id, dropped)
	}
}

// addEntryLocked adds e to the transcript at the session's clock. The
// caller holds s.mu.
func (s *Local) addEntryLocked(e TranscriptEntry, out *applied) uint64 {
	out.id = s.info.ID
	seq := s.transcript.add(e, s.now())
	out.entries = append(out.entries, seq)
	return seq
}

// reviseLocked revises the entry seq. The caller holds s.mu.
func (s *Local) reviseLocked(seq uint64, change func(*TranscriptEntry), out *applied) bool {
	out.id = s.info.ID
	out.entries = append(out.entries, seq)
	return s.transcript.revise(seq, change)
}

// stepSummary is a tool step's summary as its entry keeps it and a page is
// sent it, cleaned once, before either: its control characters but tab and
// line feed dropped and a byte that is not UTF-8 read as U+FFFD (as
// CleanMessage reads them), cut to MaxAttentionMessage bytes on a
// character's boundary, every run of white space one space, within
// MaxEntrySummary. The wire's cleaning (wireText) leaves it as it is, so
// what its row draws is what stepShown keeps of it.
func stepSummary(s string) string {
	s = strings.Map(func(r rune) rune {
		if (r < 0x20 && r != '\n' && r != '\t') || r == 0x7f {
			return -1
		}
		return r
	}, s)
	return cutAt(strings.Join(strings.Fields(cutAt(s, MaxAttentionMessage)), " "), MaxEntrySummary)
}

// noticeLocked adds a notice of the session's own. The caller holds s.mu.
func (s *Local) noticeLocked(p *protocolWay, code, words string, out *applied) {
	s.addEntryLocked(TranscriptEntry{Kind: EntryNotice, Turn: p.turns, Code: cutAt(code, MaxNoticeCode), Words: cutAt(CleanMessage(words), MaxNoticeWords)}, out)
}

// closePermissionLocked closes the open request r with state and why, its
// entry and input let go; reply, when set, is the verdict its driver is
// sent. The caller holds s.mu.
func (s *Local) closePermissionLocked(p *protocolWay, r *openPermission, state, why string, reply *Verdict, out *applied) {
	s.removePermissionLocked(p, r, out)
	if r.standing {
		// No request of the agent's waits for a word.
		if r.seq != 0 {
			s.reviseLocked(r.seq, func(e *TranscriptEntry) { e.State, e.Why = state, why }, out)
			s.unpinLocked(r)
		}
		return
	}
	s.reviseLocked(r.seq, func(e *TranscriptEntry) { e.State, e.Why = state, why }, out)
	s.unpinLocked(r)
	v := Verdict{Message: why}
	if reply != nil {
		v = *reply
	}
	if v.Allow {
		// Never: no end allows (I11).
		v = Verdict{Message: why}
	}
	if r.held != nil {
		// Its POST is answered at once, never allow.
		select {
		case r.held.verdict <- heldVerdict{v: v}:
		default:
		}
		return
	}
	out.replies = append(out.replies, verdictReply{d: p.driver, ref: r.ref, v: v})
}

// endTurnLocked is a turn's end (TurnEnded, or the session's own as it
// restarts a child): the open texts closed, an interrupted turn's steps
// interrupted, the open requests withdrawn, the turn's entry, and the
// attention done (KindInterrupted for an interrupted turn). The caller
// holds s.mu.
func (s *Local) endTurnLocked(p *protocolWay, outcome string, u Usage, out *applied) {
	switch outcome {
	case "done", "interrupted", "error", "limit":
	default:
		outcome = "error"
	}
	if !p.inTurn {
		// A turn whose start the agent did not tell.
		p.turns++
		p.turnAt = s.now()
	}
	for _, ref := range append([]string(nil), p.textOrder...) {
		if t := p.texts[ref]; t != nil {
			s.flushTextLocked(p, ref, t, true, out)
		}
	}
	if outcome == "interrupted" {
		for _, ref := range append([]string(nil), p.toolOrder...) {
			if t := p.tools[ref]; t != nil {
				s.reviseLocked(t.seq, func(e *TranscriptEntry) { e.Status = ToolInterrupted }, out)
				s.forgetToolLocked(p, ref)
			}
		}
	}
	why := AnsweredByAgentWords
	if outcome == "interrupted" {
		why = TurnStoppedWords
	}
	for _, r := range slices.Clone(p.perms) {
		if r.standing && outcome != "interrupted" {
			// Its answer waits for no turn (standing.go).
			continue
		}
		w := why
		if r.kind == PermissionServer && outcome != "interrupted" {
			// What was seen, never the agent's rules: no call was asked about.
			w = ServerTurnEndedWords
		}
		w = r.endWords(p, w)
		s.closePermissionLocked(p, r, PermissionWithdrawn, w, &Verdict{Cancel: true, Message: w}, out)
	}
	// A request waiting for its call is denied: the turn it named ended.
	p.turnEnds++
	clear(p.asked)
	clear(p.resulted)
	p.turnCountsLocked()
	p.announceLocked()
	d := s.now().Sub(p.turnAt).Milliseconds()
	if d < 0 {
		d = 0
	}
	e := TranscriptEntry{Kind: EntryTurn, Turn: p.turns, Phase: "end", Outcome: outcome, DurationMs: &d}
	if u != (Usage{}) {
		e.Usage = &TurnUsage{InputTokens: u.InputTokens, OutputTokens: u.OutputTokens, CostUSD: u.CostUSD}
	}
	s.addEntryLocked(e, out)
	message := ""
	if re := s.transcript.find(p.lastText); re != nil && re.e.Turn == p.turns {
		message = cutAt(CleanMessage(re.e.Text), maxTurnMessage)
	}
	kind := KindDone
	if outcome == "interrupted" {
		kind = KindInterrupted
	}
	out.attn = &attnChange{state: AttentionDone, message: message, kind: kind}
	p.ownTurnsLocked(true, kind, out)
	p.inTurn, p.accepted, p.turnAsked, p.turnRefused, p.ended = false, false, false, false, true
	if s.info.AgentSession != nil {
		out.conv, out.resumed = s.info.AgentSession.ID, true
	}
	out.kick = p
}

// flushTextLocked applies a streamed text's pending words to its entry,
// an agent's message past MaxEntryText going on in the next entry with
// the same ref; final closes it. The caller holds s.mu.
func (s *Local) flushTextLocked(p *protocolWay, ref string, t *openText, final bool, out *applied) {
	pending := t.pending
	t.pending = ""
	if re := s.transcript.find(t.seq); re != nil {
		take := cutAt(pending, MaxEntryText-len(re.e.Text))
		pending = pending[len(take):]
		if take != "" || final && pending == "" {
			s.reviseLocked(t.seq, func(e *TranscriptEntry) {
				e.Text += take
				e.Final = final && pending == ""
			}, out)
		}
	}
	for pending != "" {
		chunk := cutAt(pending, MaxEntryText)
		if chunk == "" {
			// Not a character boundary within reach: drop the rest.
			break
		}
		pending = pending[len(chunk):]
		t.seq = s.addEntryLocked(TranscriptEntry{Kind: EntryText, Turn: p.turns, Ref: ref, Text: chunk, Final: final && pending == ""}, out)
		out.captured = append(out.captured, capturedPiece{key: pieceKey(t.seq, "text"), b: []byte(chunk), again: true})
	}
	p.lastText = t.seq
	t.lastChange = s.now()
	if final {
		if t.timer != nil {
			t.timer.Stop()
		}
		s.forgetTextLocked(p, ref)
	}
}

func (s *Local) forgetTextLocked(p *protocolWay, ref string) {
	delete(p.texts, ref)
	for i, r := range p.textOrder {
		if r == ref {
			p.textOrder = append(p.textOrder[:i], p.textOrder[i+1:]...)
			break
		}
	}
}

func (s *Local) forgetToolLocked(p *protocolWay, ref string) {
	delete(p.tools, ref)
	for i, r := range p.toolOrder {
		if r == ref {
			p.toolOrder = append(p.toolOrder[:i], p.toolOrder[i+1:]...)
			break
		}
	}
}

// flushTextTimer applies a streamed text's pending words once
// TextCoalesce has passed since its entry's last change, by the
// session's clock.
func (s *Local) flushTextTimer(p *protocolWay, gen uint64, ref string, t *openText) {
	var out applied
	out.event = "text"
	s.mu.Lock()
	if p.gen != gen || p.texts[ref] != t || t.pending == "" || s.info.Status.Ended() {
		s.mu.Unlock()
		return
	}
	if wait := TextCoalesce - s.now().Sub(t.lastChange); wait > 0 {
		t.timer = time.AfterFunc(wait, func() { s.flushTextTimer(p, gen, ref, t) })
		s.mu.Unlock()
		return
	}
	t.timer = nil
	s.flushTextLocked(p, ref, t, false, &out)
	s.mu.Unlock()
	s.sendApplied(out)
}

// protocolEvents is the session's side of a driver (ProtocolEvents), for
// the child of generation gen: what an older child sends is dropped.
type protocolEvents struct {
	s   *Local
	p   *protocolWay
	gen uint64
}

// begin takes the session's lock for an event: false, the lock let go,
// when the event is to be dropped.
func (e protocolEvents) begin() bool {
	e.s.mu.Lock()
	if e.p.gen != e.gen || e.s.info.Status.Ended() {
		e.s.mu.Unlock()
		return false
	}
	e.p.lastEvent = time.Now()
	return true
}

func (e protocolEvents) Conversation(id string) {
	if len(id) > MaxAgentSessionID || !agentSessionShape.MatchString(id) || !e.begin() {
		return
	}
	resumed := e.p.ended
	e.s.mu.Unlock()
	e.s.sendApplied(applied{event: "conversation", conv: id, resumed: resumed})
}

func (e protocolEvents) Accepted(ref string) { e.accepted(ref, true) }

// AcceptedUnnamed is Accepted for an acknowledgement that named no
// message, which the driver took for the oldest it wrote, ref.
func (e protocolEvents) AcceptedUnnamed(ref string) { e.accepted(ref, false) }

func (e protocolEvents) accepted(ref string, named bool) {
	if !e.begin() {
		return
	}
	s, p := e.s, e.p
	out := applied{event: "accepted"}
	p.othersTakenLocked(ref, named)
	q := p.inflight
	switch {
	case q != nil && q.msg.Ref == ref:
		if q.timer != nil {
			q.timer.Stop()
		}
		p.inflight = nil
		if !q.now {
			p.accepted = true
		}
		// The next that goes into the turn under way can.
		out.kick = p
		q.state = PromptAccepted
		s.promptLocked(q, PromptAccepted, 0, &out)
		if named {
			p.tookInLocked(q)
		}
		out.finish(q, SubmitResult{Entered: true}, nil)
	default:
		// An acknowledgement after AcceptWait: the message was taken, and
		// its word (unconfirmed) stands.
		for i, u := range p.unconfirmed {
			if u.msg.Ref == ref {
				p.unconfirmed = append(p.unconfirmed[:i], p.unconfirmed[i+1:]...)
				p.accepted = p.accepted || !u.now
				s.promptLocked(u, PromptAccepted, 0, &out)
				if named {
					p.tookInLocked(u)
				}
				break
			}
		}
	}
	s.mu.Unlock()
	s.sendApplied(out)
}

func (e protocolEvents) TurnStarted(string) {
	if !e.begin() {
		return
	}
	s, p := e.s, e.p
	out := applied{event: "turn_started"}
	if !p.inTurn {
		p.turns++
		p.inTurn = true
		p.turnAt = s.now()
		s.addEntryLocked(TranscriptEntry{Kind: EntryTurn, Turn: p.turns, Phase: "start"}, &out)
		out.attn = &attnChange{state: AttentionWorking}
		p.ownTurnsLocked(false, "", &out)
	}
	s.mu.Unlock()
	s.sendApplied(out)
}

func (e protocolEvents) Text(ref, delta string, final bool) {
	if !e.begin() {
		return
	}
	s, p := e.s, e.p
	out := applied{event: "text"}
	ref = cutAt(ref, MaxEntryRef)
	t := p.texts[ref]
	if t == nil {
		chunk := cutAt(delta, MaxEntryText)
		t = &openText{pending: delta[len(chunk):]}
		t.seq = s.addEntryLocked(TranscriptEntry{Kind: EntryText, Turn: p.turns, Ref: ref, Text: chunk, Final: final && len(chunk) == len(delta)}, &out)
		t.lastChange = s.now()
		p.lastText = t.seq
		p.texts[ref] = t
		p.textOrder = append(p.textOrder, ref)
		if len(p.textOrder) > maxOpenSteps {
			s.forgetTextLocked(p, p.textOrder[0])
		}
		switch {
		case t.pending != "":
			// Past one entry's text: it goes on in the next.
			s.flushTextLocked(p, ref, t, final, &out)
		case final:
			// Whole and closed as it came.
			s.forgetTextLocked(p, ref)
		}
	} else {
		t.pending += delta
		if final || s.now().Sub(t.lastChange) >= TextCoalesce {
			s.flushTextLocked(p, ref, t, final, &out)
		}
	}
	if !final && t.pending != "" && t.timer == nil && p.texts[ref] == t {
		gen := e.gen
		t.timer = time.AfterFunc(TextCoalesce, func() { s.flushTextTimer(p, gen, ref, t) })
	}
	// Kept under the entry the words end in for now; words that go on
	// into a new entry are kept under it too as it is made
	// (flushTextLocked).
	out.captured = append(out.captured, capturedPiece{key: pieceKey(t.seq, "text"), b: []byte(delta)})
	s.mu.Unlock()
	s.sendApplied(out)
}

func (e protocolEvents) ToolStarted(t ToolStep) {
	if hook := e.s.beforeToolStarted.Load(); hook != nil {
		(*hook)()
	}
	if !e.begin() {
		return
	}
	s, p := e.s, e.p
	out := applied{event: "tool_started"}
	ref := cutAt(t.Ref, MaxEntryRef)
	name := cutAt(CleanMessage(t.Name), MaxEventTool)
	summary := t.Summary
	if summary == "" {
		summary = compactJSON(t.Input)
	}
	summary = stepSummary(summary)
	seq := s.addEntryLocked(TranscriptEntry{
		Kind: EntryTool, Turn: p.turns, Ref: ref, Parent: cutAt(t.Parent, MaxEntryRef), Tool: name, Summary: summary,
		InputBytes: len(t.Input), InputSha256: inputDigest(t.Name, t.Input), Status: "running",
	}, &out)
	s.transcript.putPart(seq, PartInput, t.Input, false, false)
	out.captured = append(out.captured, capturedPiece{key: pieceKey(seq, PartInput), b: t.Input}, capturedPiece{key: pieceKey(seq, "text"), b: []byte(summary), again: true})
	// Its summary as its row draws it, counted in the session's budget.
	if shown := stepShown(summary); shown != nil {
		out.captured = append(out.captured, capturedPiece{key: pieceKey(seq, PartShown), b: shown, again: true})
		s.keepShownLocked(seq, len(shown))
	}
	if ref != "" {
		if _, open := p.tools[ref]; open {
			s.forgetToolLocked(p, ref)
		}
		p.tools[ref] = &openTool{seq: seq, name: name, at: s.now(), rawName: t.Name, digest: inputDigest(t.Name, t.Input), turn: p.turns}
		p.toolOrder = append(p.toolOrder, ref)
		if len(p.toolOrder) > maxOpenSteps {
			s.forgetToolLocked(p, p.toolOrder[0])
		}
		// A request waiting for this call takes it now.
		p.announceLocked()
	}
	s.mu.Unlock()
	s.sendApplied(out)
}

func (e protocolEvents) ToolEnded(ref string, r ToolResult) {
	if !e.begin() {
		return
	}
	s, p := e.s, e.p
	out := applied{event: "tool_ended"}
	ref = cutAt(ref, MaxEntryRef)
	t := p.tools[ref]
	if t == nil {
		s.mu.Unlock()
		return
	}
	s.forgetToolLocked(p, ref)
	status := r.Status
	switch status {
	case ToolOK, ToolError, ToolDenied, ToolInterrupted:
	default:
		status = ToolOK
	}
	var exit *int
	if r.Exit != nil {
		x := *r.Exit
		exit = &x
	}
	output, cut := r.Output, r.Cut
	if typed, ok := p.typed[ref]; ok && typed.digest == t.digest {
		// The result repeats the person's words: the transcript keeps none.
		output, cut = []byte(typed.words), false
	}
	measured := ""
	ms := r.Duration.Milliseconds()
	if r.Duration <= 0 {
		ms, measured = max(s.now().Sub(t.at).Milliseconds(), 0), "conductor"
	}
	s.reviseLocked(t.seq, func(e *TranscriptEntry) {
		e.Status, e.Exit, e.DurationMs, e.Measured, e.OutputBytes = status, exit, &ms, measured, len(output)
	}, &out)
	s.transcript.putPart(t.seq, PartOutput, output, cut, false)
	out.captured = append(out.captured, capturedPiece{key: pieceKey(t.seq, PartOutput), b: output})
	// The stream showed the call's result: a request about it was
	// answered by the agent's own rules, or a Stop ended it.
	for _, pr := range append([]*openPermission(nil), p.perms...) {
		if pr.call != "" && pr.call == ref {
			why := pr.endWords(p, AnsweredByAgentWords)
			s.closePermissionLocked(p, pr, PermissionWithdrawn, why, &Verdict{Cancel: true, Message: why}, &out)
		}
	}
	if len(p.resulted) >= 2*MaxTranscriptEntries {
		clear(p.resulted)
	}
	p.resulted[ref] = true
	p.announceLocked()
	// Activity as the hook mappers make it (internal/notify).
	entry := ActivityEntry{Type: ActivityToolUse, Tool: t.name, ByName: "agent"}
	switch status {
	case ToolDenied:
		entry.Type = ActivityToolDenied
	case ToolError:
		entry.Type = ActivityError
		entry.Message = cutAt(firstLine(string(output)), maxTurnMessage)
	}
	out.records = append(out.records, CleanEntry(entry))
	s.mu.Unlock()
	s.sendApplied(out)
}

func (e protocolEvents) FileChanged(f FileChange) {
	if !e.begin() {
		return
	}
	s, p := e.s, e.p
	out := applied{event: "file_changed"}
	op := f.Op
	switch op {
	case ChangeCreate, ChangeEdit, ChangeDelete:
	default:
		op = ChangeEdit
	}
	step := cutAt(f.Tool, MaxEntryRef)
	rel, outside := s.relativeLocked(f.Path)
	seq := s.addEntryLocked(TranscriptEntry{
		Kind: EntryFile, Turn: p.turns, Path: rel, Outside: outside, Op: op,
		Added: max(f.Added, 0), Removed: max(f.Removed, 0), Tool: step,
	}, &out)
	if len(f.Diff) > 0 {
		s.transcript.putPart(seq, PartDiff, f.Diff, false, false)
		out.captured = append(out.captured, capturedPiece{key: pieceKey(seq, PartDiff), b: f.Diff})
	}
	activityOp := FileOpEdit
	switch op {
	case ChangeCreate:
		activityOp = FileOpWrite
	case ChangeDelete:
		activityOp = FileOpDelete
	}
	if path := strings.TrimSpace(f.Path); path != "" {
		out.records = append(out.records, CleanEntry(ActivityEntry{Type: ActivityFile, Op: activityOp, Path: path, Tool: s.toolNameLocked(p, step), ByName: "agent"}))
	}
	s.mu.Unlock()
	s.sendApplied(out)
}

// relativeLocked is path relative to the session's folder, and whether it
// is outside it (then no path). The caller holds s.mu.
func (s *Local) relativeLocked(path string) (string, bool) {
	path = strings.TrimSpace(strings.Map(dropControl, path))
	if path == "" || len(path) > MaxEventPath {
		return "", true
	}
	rel := path
	if filepath.IsAbs(path) {
		if s.info.Cwd == "" {
			return "", true
		}
		r, err := filepath.Rel(s.info.Cwd, path)
		if err != nil {
			return "", true
		}
		rel = r
	}
	rel = filepath.Clean(rel)
	if !filepath.IsLocal(rel) {
		return "", true
	}
	return filepath.ToSlash(rel), false
}

// toolNameLocked is the name of the step ref, open or kept. The caller
// holds s.mu.
func (s *Local) toolNameLocked(p *protocolWay, ref string) string {
	if t := p.tools[ref]; t != nil {
		return t.name
	}
	if ref == "" {
		return ""
	}
	for i := len(s.transcript.entries) - 1; i >= 0; i-- {
		if e := s.transcript.entries[i].e; e.Kind == EntryTool && e.Ref == ref {
			return e.Tool
		}
	}
	return ""
}

func (e protocolEvents) Permission(r PermissionRequest) {
	if r.Kind != PermissionCall || r.Server != "" || r.Message != "" {
		// A request a tool server passes on names no call and is never
		// judged as one; any other sort, or a call's request carrying a
		// server's fields, is refused.
		e.serverRequest(r)
		return
	}
	// The walk of a call's strings is for calls that come in an agent's
	// stream, and is made here, on the driver's goroutine, before the
	// session's lock is taken: it reads the session's folder and the deny
	// list, needing no lock, and is bounded (streamFloored). The lock is
	// then held for the bound, the binding and the rest of the floor.
	walked := ""
	if len(r.Input) <= MaxTranscriptPart {
		walked = e.s.streamFloored(r.Input)
	}
	if !e.begin() {
		return
	}
	s, p := e.s, e.p
	out := applied{event: "permission"}
	// An in-stream request is judged at once (the driver hands events in
	// order): a digest of one form, the bound, the call it names as the
	// stream announced it (bindLocked, as a request to the prompt tool is
	// bound, with no wait: a call not yet shown is none this session is
	// making), the floor; then it is the session's question as a request to
	// the prompt tool is.
	canon, clean := strictCanonical(r.Input)
	digest := inputDigest(r.Tool, r.Input)
	if clean {
		digest = digestOf(r.Tool, canon)
	}
	// The announced call's digest, which the binding compares: the step
	// input's where the request names one, and it is canonical and held
	// whole in the input shown (a member shown can stand in for none of the
	// step's); else the input's own.
	stepDigest, stepHeld := digest, true
	if r.StepInput != nil {
		stepCanon, stepClean := strictCanonical(r.StepInput)
		stepHeld = stepClean && clean && holdsMembers(canon, stepCanon)
		stepDigest = digestOf(r.Tool, stepCanon)
	}
	entry := s.permissionEntryLocked(p, r.Call, r.Tool, r.Input, digest, r.Cwd)
	entry.Ref = cutAt(r.Ref, MaxEntryRef)
	why := ""
	var call string
	req := cardRequest{tool: r.Tool, cwd: r.Cwd, input: r.Input}
	switch {
	case s.skillRefusedLocked(p, r.Tool):
		// Before any other check: refused with no entry, whatever else it
		// is.
		why = SkillOwnLineWords
	case len(r.Input) > MaxTranscriptPart:
		// Kept whole or not shown: a part past its bound would be cut
		// under a digest of the whole.
		why = TooLargeWords
	case !clean:
		why = NotExactWords
	case !stepHeld:
		why = NotACallWords
	case p.requests+p.inStreamLocked() >= MaxPendingPermissions:
		// Past the bound: denied, never left waiting.
		why = TooManyRequestsWords
	default:
		call, why = s.bindInStreamLocked(p, r.Call, r.Tool, stepDigest)
		if why == "" && walked != "" {
			why = walked
		}
		if why == "" && s.flooredLocked(r.Tool, r.Input) {
			why = FloorWords
		}
	}
	if why == SkillOwnLineWords {
		// Refused, nothing put to anyone and no entry: the agent told why.
		out.replies = append(out.replies, verdictReply{d: p.driver, ref: r.Ref, v: Verdict{Message: why}})
		s.mu.Unlock()
		s.sendApplied(out)
		return
	}
	// Its head, then, for a request to be taken, its card: a request whose
	// head is not made is refused with fixed words alone, one whose card is
	// not made with its head.
	head, in, err := headSafely(req, entry, s.cardMaker.Load())
	if err != nil {
		why = headRefusal(why, false)
		s.addEntryLocked(unshownEntry(entry, why), &out)
		out.replies = append(out.replies, verdictReply{d: p.driver, ref: r.Ref, v: Verdict{Message: why}})
		s.mu.Unlock()
		s.sendApplied(out)
		return
	}
	entry.Head = head
	texts := cardTexts{head: head}
	if why == "" {
		if texts.card, err = cardSafely(req, entry, head, in, s.cardMaker.Load()); err != nil {
			why = cardRefusal(err, false)
		}
	}
	// The budget's door, before anything of it is kept, taken or refused.
	if !s.shownFitsLocked(texts) {
		s.notShownLocked(p, &out)
		out.replies = append(out.replies, verdictReply{d: p.driver, ref: r.Ref, v: Verdict{Message: ShownFullWords}})
		s.mu.Unlock()
		s.sendApplied(out)
		return
	}
	if why != "" {
		entry.State, entry.Why = PermissionDenied, why
		seq := s.addEntryLocked(entry, &out)
		s.keepRequestLocked(seq, entry, r.Input, false, texts, &out)
		out.replies = append(out.replies, verdictReply{d: p.driver, ref: r.Ref, v: Verdict{Message: why}})
		s.mu.Unlock()
		s.sendApplied(out)
		return
	}
	// One request per call: a second for it is "Already asked."
	p.asked[call] = true
	entry.Call = cutAt(call, MaxEntryRef)
	if r.OffersSession {
		entry.OffersSession = true
		entry.Choices = permissionChoicesOf(true)
	}
	entry.DenyStopsTurn, entry.DenyNoMessage = r.DenyStopsTurn, r.DenyNoMessage
	taken := s.takeLocked(p, entry, call, r.Ref, r.Input, texts, nil, &out)
	taken.offersSession, taken.stepDigest = r.OffersSession, stepDigest
	s.mu.Unlock()
	s.sendApplied(out)
}

// bindInStreamLocked is the call an in-stream request names, bound as a
// request to the prompt tool is (bindLocked: a tool call of the current
// turn that the stream showed, with that call id, the same name and input
// digest, no result yet, not asked about before), judged at once: a call
// the stream has not shown is none this session is making. It returns the
// call's ref, or the words the request is denied with. The caller holds
// s.mu.
func (s *Local) bindInStreamLocked(p *protocolWay, call, tool, digest string) (ref, words string) {
	if p.stopping {
		// Every open request was denied as the stop began: none is taken
		// after.
		return "", EndedBeforeAnswerWords
	}
	if call == "" {
		// An in-stream request names its call: one that names none is no
		// call this session is making.
		return "", NotACallWords
	}
	if tool == permissionToolName || len(call) > MaxEntryRef || len(tool) > MaxEventTool || !p.isReady || p.restarting || s.moveDone != nil {
		return "", NotACallWords
	}
	ref, words = s.bindLocked(p, call, tool, digest)
	if words == "" && ref == "" {
		words = NotACallWords
	}
	return ref, words
}

func (e protocolEvents) PermissionWithdrawn(ref string) {
	if !e.begin() {
		return
	}
	s, p := e.s, e.p
	out := applied{event: "permission_withdrawn"}
	for _, r := range p.perms {
		if r.ref == ref {
			why := AnsweredByAgentWords
			if r.kind == PermissionServer {
				// What was seen: the program took it back.
				why = ServerWithdrawnWords
			}
			s.closePermissionLocked(p, r, PermissionWithdrawn, r.endWords(p, why), nil, &out)
			// The agent took it back itself: nothing to answer.
			out.replies = nil
			break
		}
	}
	s.mu.Unlock()
	s.sendApplied(out)
}

func (e protocolEvents) Background(running bool) {
	if !e.begin() {
		return
	}
	e.p.background = running
	e.s.mu.Unlock()
	e.s.tryNoted()
}

func (e protocolEvents) TurnEnded(outcome string, u Usage) {
	if !e.begin() {
		return
	}
	out := applied{event: "turn_ended"}
	e.s.endTurnLocked(e.p, outcome, u, &out)
	// A restart the driver asked for during the turn: no queued message is
	// written to the child that ends, and the next one takes them.
	restart := e.p.restartAtEnd && !e.p.restarting && !e.p.stopping
	if restart {
		e.p.restartAtEnd, e.p.restarting, out.kick = false, true, nil
	}
	e.s.mu.Unlock()
	e.s.sendApplied(out)
	if restart {
		go e.s.restartProtocol(e.p)
	}
}

// RestartProtocol has a session in the protocol way end its child and start
// it again on the same conversation, a notice of code and words written once
// it is: at the end of the turn under way (before any queued message is
// written), or at once when none is. A driver asks it for a reason of its
// own (Claude Code's: what it wrote reached its bound). ErrNotProtocol on a
// session in its terminal; nil when a restart or a stop is under way.
func (s *Local) RestartProtocol(code, words string) error {
	p := s.way.Load()
	if p == nil {
		return ErrNotProtocol
	}
	s.mu.Lock()
	if s.info.Status.Ended() || p.restarting || p.stopping || !p.isReady {
		s.mu.Unlock()
		return nil
	}
	p.restartCode, p.restartWords = cutAt(code, MaxNoticeCode), cutAt(CleanMessage(words), MaxNoticeWords)
	if p.inTurn || p.accepted || p.inflight != nil || p.sending {
		p.restartAtEnd = true
		s.mu.Unlock()
		return nil
	}
	p.restarting = true
	s.mu.Unlock()
	go s.restartProtocol(p)
	return nil
}

// endNoticer is a driver's Read error that says how the session tells its
// end: the notice's code and words in place of the unreadable one, or an
// empty code when the driver has told it already.
type endNoticer interface{ EndNotice() (code, words string) }

// backToTerminal is a driver's Read error that says the chat cannot go on
// and its terminal can (Claude Code not signed in): the session moves back
// to its terminal on the same conversation (readProtocol).
type backToTerminal interface{ BackToTerminal() bool }

func (e protocolEvents) Notice(code, words string) {
	if !e.begin() {
		return
	}
	out := applied{event: "notice"}
	e.s.noticeLocked(e.p, code, words, &out)
	e.s.mu.Unlock()
	e.s.sendApplied(out)
}

// ProtocolName is the protocol a session in the protocol way speaks (its
// driver's Name) and whether its driver sends a message as written
// (Verbatim); "" and false for a session in its terminal.
func (s *Local) ProtocolName() (name string, verbatim bool) {
	if p := s.way.Load(); p != nil {
		return p.name, p.verbatim
	}
	return "", false
}

// BackgroundWork says the protocol way's agent reported work it started
// that still runs after its turn; false for a session in its terminal.
func (s *Local) BackgroundWork() bool {
	p := s.way.Load()
	if p == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return p.background
}

// compactJSON is input as compact JSON, or as it is when it is none.
func compactJSON(input []byte) string {
	var b bytes.Buffer
	if json.Compact(&b, input) != nil {
		return string(input)
	}
	return b.String()
}

// inputDigest is SHA-256 over the tool's name, a newline and the input's
// canonical JSON (numbers as written, keys sorted, no space), lowercase
// hex; of the input's bytes as they are when they are not JSON.
func inputDigest(tool string, input []byte) string {
	h := sha256.New()
	h.Write([]byte(tool))
	h.Write([]byte{'\n'})
	h.Write(canonicalJSON(input))
	return hex.EncodeToString(h.Sum(nil))
}

func canonicalJSON(input []byte) []byte {
	dec := json.NewDecoder(bytes.NewReader(input))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil || dec.More() {
		return input
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if enc.Encode(v) != nil {
		return input
	}
	return bytes.TrimSuffix(b.Bytes(), []byte{'\n'})
}

// plainOf is the closed set of a request's plain words by its tool.
func plainOf(tool string) string {
	if skillTool(tool) {
		return "skill"
	}
	switch strings.ToLower(tool) {
	case "bash", "shell", "exec", "command", "commandexecution", "execute":
		return "command"
	case "edit", "write", "multiedit", "notebookedit", "filechange", "delete", "move":
		return "file"
	case "read", "grep", "glob", "ls", "search":
		return "read"
	}
	return "tool"
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return CleanMessage(s)
}
