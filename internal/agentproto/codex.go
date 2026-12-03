package agentproto

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/version"
)

// CodexAppServer is Codex's app server on stdio (`codex app-server --listen
// stdio://`): JSON-RPC 2.0, the header left out, one message a line.
const CodexAppServer = "codex-app-server"

// CodexMinVersion is the oldest Codex the driver was qualified against: the
// version whose stable schema (`codex app-server generate-json-schema`,
// without --experimental) the driver and its fixtures were written to
// (testdata/codex/README.md), and whose source was read for what the
// experimentalApi capability changes for this client (Begin). There is no
// maximum: a later version that asks less asks less in its terminal too,
// and one that sends what the closed shapes do not know has that request
// declined or its resume refused. A later version's source is read again
// for the capability's effects before this one is moved.
const CodexMinVersion = "0.172.0"

// codexMoves is Codex's Moves: set on the by-hand observation of a thread
// handed from the terminal to the app server and back with Codex 0.172.0,
// one process on the thread at a time (docs/plans/chat-or-terminal.md,
// row 10's As built).
const codexMoves = true

// codexVerbatim is Codex's Verbatim: its app server's pages state no mark
// that a message's text is taken as written (no /command run, no @path
// expanded), so the chat does not claim it (row 10).
const codexVerbatim = false

// Bounds of the Codex driver.
const (
	// CodexInitWait bounds Begin's wait for the initialize answer and the
	// thread's resume together: the resume starts the thread's MCP servers,
	// Conductor's among them. Well inside the session's own bound on a
	// start.
	CodexInitWait = 30 * time.Second
	// maxCodexRequests bounds the app server's requests the driver keeps
	// until they are answered or cleared (the session holds at most
	// MaxPendingPermissions of them open).
	maxCodexRequests = 256
	// maxCodexServerRequests bounds the requests of tool servers among
	// them, those whose refusal waits to be written too, so that a
	// command's or a file change's approval always finds one of the rest.
	// One past it is answered at once by the reader itself, as every
	// refusal at once is: while the writer is held the reader waits for
	// it and reads nothing more, so nothing is queued and nothing grows.
	maxCodexServerRequests = 64
	// maxCodexReplyWaits bounds the replies waiting for the writer, each
	// keeping its place until it is written or given up. A request holds
	// at most one, and a reply whose request is cleared or replaced gives
	// up its wait at once; the reader refuses a request itself while the
	// bound is reached, as it does one past the requests' bound. A reply
	// that finds no place ends the chat (ErrCodexBack): a program that
	// keeps the writer held while this many replies wait is not one a chat
	// can serve, and no answer is left unwritten while the program waits.
	maxCodexReplyWaits = maxCodexRequests
	// maxCodexCalls bounds the driver's own requests waiting for their
	// answers.
	maxCodexCalls = 64
)

// The words of the Codex driver's answers (the plan's design 13, for Codex).
const (
	CodexNotQualifiedWords = "This version of Codex can only run in its terminal."
	CodexNotStartedWords   = "Codex did not start a chat."
	CodexNotSignedInWords  = "Codex is not signed in; sign in from its terminal."
	CodexUnreadableWords   = "Codex sent something Conductor cannot read; the session ended."
	// CodexAutoReviewerWords refuse a conversation whose
	// approvals go to Codex's automatic reviewer.
	CodexAutoReviewerWords = "Codex did not start a chat: this conversation's approvals go to an automatic reviewer."
	// CodexNeverAsksWords refuse a conversation that never asks, in a
	// session not launched with yolo.
	CodexNeverAsksWords = "Codex did not start a chat: this conversation is set to never ask."
	// CodexBackWords end a chat whose request the driver cannot read whole
	// or answer, a line past the bound among them: the session goes back to
	// its terminal, where the person continues (the activity says the move).
	CodexBackWords = "Codex sent something a chat cannot read or answer; continue in its terminal."
	// CodexBackEndedWords are the same end's where the session
	// cannot go back to its terminal (it did not come into its chat by a
	// move, or something else is under way): it ends.
	CodexBackEndedWords = "Codex sent something a chat cannot read or answer; the session ended. Resume it to continue in its terminal."
	// CodexNotTakenWords is the notice of a message the app server refused.
	CodexNotTakenWords = "Codex did not take the message."
	// CodexDeclinedWords is the notice of a request of Codex's that a chat
	// does not put to a person: declined.
	CodexDeclinedWords = "Codex asked for something a chat cannot show here; Conductor declined it."
	// CodexStoppedWords is the notice of a request a chat cannot answer
	// and the program offers no refusal of: the turn was stopped (its own
	// line says so).
	CodexStoppedWords = "Codex asked for something a chat cannot answer. Continue in the terminal."
	// NoticeAgentError is the code of an error the agent reported, and
	// NoticeNotTaken and NoticeDeclined the codes of the two above.
	NoticeAgentError = "agent_error"
	NoticeNotTaken   = "not_taken"
	NoticeDeclined   = "declined"
)

// kindBackToTerminal is a Read's end that leaves the session's terminal
// able to go on (BackToTerminal).
const kindBackToTerminal = "back_to_terminal"

var (
	// ErrCodexNotQualified is Begin's answer for a Codex below
	// CodexMinVersion: the session stays in its terminal.
	ErrCodexNotQualified error = &words{s: CodexNotQualifiedWords, kind: kindNotQualified}
	// ErrCodexNotStarted is Begin's answer for an initialize answer that is
	// missing or fails the shape check, and for a thread not resumed or
	// whose resume's answer fails its check.
	ErrCodexNotStarted error = &words{s: CodexNotStartedWords, kind: kindNotStarted}
	// ErrCodexAutoReviewer and ErrCodexNeverAsks are Begin's answers for a
	// resumed conversation a chat does not take.
	ErrCodexAutoReviewer error = &words{s: CodexAutoReviewerWords, kind: kindNotStarted}
	ErrCodexNeverAsks    error = &words{s: CodexNeverAsksWords, kind: kindNotStarted}
	// ErrCodexNotSignedIn is Read's answer when the app server says, before
	// a first answer, that it is not signed in: the session goes back to
	// its terminal.
	ErrCodexNotSignedIn error = &words{s: CodexNotSignedInWords, kind: kindNotSignedIn}
	// ErrCodexBack is Read's answer for a line too long to read whole and
	// for a request it cannot answer by any response the program lists: the
	// session goes back to its terminal.
	ErrCodexBack error = &words{s: CodexBackWords, code: NoticeDeclined, kind: kindBackToTerminal, ended: CodexBackEndedWords}
	// ErrCodexUnreadable is Read's answer for a line that is not a JSON
	// object.
	ErrCodexUnreadable error = &words{s: CodexUnreadableWords, code: "unreadable"}
)

// CodexOptions are a Codex driver's.
type CodexOptions struct {
	// Resume is the thread Begin resumes.
	Resume CodexResume
	// Folder is the session's folder: the resume's answer must name it.
	Folder string
	// Yolo says the session was launched with yolo: only then is a
	// conversation that never asks taken.
	Yolo bool
	// InitWait bounds Begin, CodexInitWait when 0 (a test's knob).
	InitWait time.Duration
}

// The states of a request of the server's the driver holds.
const (
	reqOpen    = iota // handed to the session, unanswered
	reqWriting        // its answer is being written
)

// Codex is the driver of Codex's app server on stdio (session.Protocol). It
// declares the capability experimentalApi and no other, and sends nothing of
// the experimental surface: initialize, initialized, thread/resume,
// turn/start and turn/interrupt as the stable surface has them, and its
// answers to the server's requests.
// The resume states nothing but the thread: the conversation runs under
// what it holds, as its terminal does, and its answer is checked before
// anything of it reaches the session. Three requests are answered through
// the session's permission question: a command's approval and a file
// change's, each bound to the item of the open turn it names, and a tool's
// approval the program passes on from a tool server, which names no call
// and is put to the person as that server's request. Every other request is
// declined, or, where the program lists no refusal, the turn is stopped. It
// never reads, passes or keeps a credential: the child runs on the sign-in
// its program already has, and it names itself conductor.
type Codex struct {
	in       io.WriteCloser
	out      io.Reader
	resume   CodexResume
	folder   string
	yolo     bool
	initWait time.Duration

	// writer is the writes' token: a write holds it, one at a time; a reply
	// waits for it in a select it leaves once its request is gone.
	writer chan struct{}
	// cmu guards closed: CloseInput never waits for a write that blocks.
	cmu    sync.Mutex
	closed bool
	// ended is closed once the driver ends the chat by itself (endChat: a
	// reply that found no place): Read returns ErrCodexBack, and nothing
	// waits for the writer any more.
	ended   chan struct{}
	endOnce sync.Once

	mu sync.Mutex
	// nextID is the driver's next request id.
	nextID int64
	// calls are the driver's requests waiting for their answers, by id.
	calls map[string]*codexCall
	// begun says Begin was called; thread is the thread resumed, set once
	// its resume's answer passed its check.
	begun  bool
	thread string
	// turn is the turn under way ("" between turns, or until it is named),
	// turning that a message was taken or a turn started and has not
	// ended, interruptWanted that an interrupt waits for the turn's id.
	turn            string
	turning         bool
	interruptWanted bool
	// requests are the server's requests handed to the session, by the ref
	// the session answers under; byKey the same by their typed id
	// (requestKey).
	requests map[string]*codexRequest
	byKey    map[string]string
	reqSeq   int
	// replyWaits counts the replies that hold a place, from their request
	// found open until written or given up (maxCodexReplyWaits).
	replyWaits int
	// writers counts the goroutines that wait for the writer or hold it.
	writers int
	// replyGaveUp, when set, runs as a reply leaves its wait because its
	// request was cleared or replaced, before it gives its place back (a
	// test's seam).
	replyGaveUp func()
	// refused are the items of the open turn whose own request the driver
	// answered with a refusal: a step of one that ends declined is denied.
	refused map[string]bool
	// afterRead, when set, is called once the reader has applied a line (a
	// test's seam).
	afterRead func()
	// resolve follows a path's symbolic links (filepath.EvalSymlinks; a
	// test's fake folders are resolved as written).
	resolve func(string) (string, error)

	readDone chan struct{}
	readOnce sync.Once

	// What only Read's goroutine touches.
	r codexRead
}

type codexCall struct {
	method string
	// ref is the session's ref of the message a turn/start carries.
	ref    string
	answer chan codexAnswer
}

type codexAnswer struct {
	result json.RawMessage
	err    *codexError
	// refused is the resume's answer's check, failed.
	refused error
}

type codexError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// codexRequest is a request of the server's the session answers.
type codexRequest struct {
	// id is the request's id as the server spelled it, written back as is.
	id     json.RawMessage
	key    string
	method string
	// turn and item are the open turn and the item it was bound to.
	turn, item string
	state      int
	// refusal is the decision a refusal writes: decline where the request
	// lists it, else cancel.
	refusal string
	// replying says a reply holds this request's place; gone is closed
	// once the request is let go (dropLocked), and ends that reply's wait.
	replying bool
	gone     chan struct{}
}

// codexElicitation is the method of a request a tool server passes on.
const codexElicitation = "mcpServer/elicitation/request"

// codexRead is the state of the stream as Read follows it.
type codexRead struct {
	// answered says a turn has ended done: a sign-in failure after it is the
	// turn's error, not a start's.
	answered bool
	// streamed is what each agent message streamed, by its item id.
	streamed map[string]int
	// tools are the steps of the open turn announced and not ended, by item
	// id, in the order they opened.
	tools   map[string]codexTool
	toolSeq []string
	// total is the thread's token use at the last report, before the turn's
	// start the use the turn began at.
	total, before codexTokens
	// errorTold says the turn's error was told as a notice.
	errorTold bool
}

type codexTool struct {
	name  string
	input []byte
	// bindable says a request may name it: an item of a closed shape the
	// driver reads whole, announced in progress with no result yet.
	bindable bool
}

type codexTokens struct{ in, out int64 }

// NewCodex is the driver of a Codex app server whose input is in and output
// out.
func NewCodex(in io.WriteCloser, out io.Reader, opts CodexOptions) *Codex {
	initWait := opts.InitWait
	if initWait <= 0 {
		initWait = CodexInitWait
	}
	return &Codex{
		in: in, out: out, resume: opts.Resume, folder: opts.Folder, yolo: opts.Yolo, initWait: initWait,
		calls: map[string]*codexCall{}, requests: map[string]*codexRequest{}, byKey: map[string]string{}, refused: map[string]bool{},
		writer: make(chan struct{}, 1), ended: make(chan struct{}),
		readDone: make(chan struct{}), resolve: filepath.EvalSymlinks,
		r: codexRead{streamed: map[string]int{}, tools: map[string]codexTool{}},
	}
}

var _ session.Protocol = (*Codex)(nil)

// Name is CodexAppServer.
func (c *Codex) Name() string { return CodexAppServer }

// Verbatim is codexVerbatim: no documented as-written mark.
func (c *Codex) Verbatim() bool { return codexVerbatim }

// OperatorOnly is true: a Codex chat takes the operator's own chat
// connection's lines alone (session.ErrOperatorOnly for every other), until
// what the program does with a $name or a /name in another's line is
// settled.
func (c *Codex) OperatorOnly() bool { return true }

// codexClientInfo is how the driver names itself: "Use clientInfo.name to
// identify your client" (the app-server page).
func codexClientInfo() map[string]any {
	return map[string]any{"name": "conductor", "title": "Conductor", "version": version.Version}
}

// codexCapabilities are the capabilities initialize declares:
// experimentalApi alone. With it the app server takes nothing out of a
// command's approval: for a connection without it, its outgoing filter
// removes the field additionalPermissions (the only field it removes) and
// holds back the notifications marked experimental. The driver reads an
// approval's parameters through its closed table, where
// additionalPermissions present and not null makes the request one it does
// not read; it refuses a request method it does not know, and ignores a
// notification method it does not know, those the capability lets through
// among them. Nothing else the capability allows (an experimental method,
// an experimental field of a request) is ever sent. What it changes was
// read from CodexMinVersion's source.
func codexCapabilities() map[string]any { return map[string]any{"experimentalApi": true} }

// Begin writes initialize (clientInfo, and the capabilities
// {"experimentalApi": true} and nothing else; codexCapabilities), checks
// its answer's shape (a
// userAgent; a version in it below CodexMinVersion is ErrCodexNotQualified),
// writes initialized, and resumes the terminal's thread stating nothing but
// its id (thread/resume with its turns left out). The resume's answer is
// checked before anything of it reaches the session (checkResume); a failed
// check closes the child's input. nil once the thread is resumed. It waits
// for nothing the server writes only after a first message, and returns by
// ctx's end, InitWait's, or the output's, at the latest.
func (c *Codex) Begin(ctx context.Context) error {
	c.mu.Lock()
	if c.begun {
		c.mu.Unlock()
		return errors.New("agentproto: Begin was called already")
	}
	c.begun = true
	c.mu.Unlock()
	if !conversationShape(c.resume.Thread) {
		return fmt.Errorf("%w (no thread to resume)", ErrCodexNotStarted)
	}
	ctx, cancel := context.WithTimeout(ctx, c.initWait)
	defer cancel()
	init, err := c.call(ctx, "initialize", map[string]any{"clientInfo": codexClientInfo(), "capabilities": codexCapabilities()}, "")
	if err != nil {
		return err
	}
	if err := checkCodexInitialize(init); err != nil {
		return err
	}
	if err := c.writeJSON(map[string]any{"method": "initialized"}); err != nil {
		return fmt.Errorf("%w (initialized was not written: %v)", ErrCodexNotStarted, err)
	}
	if _, err := c.call(ctx, "thread/resume", map[string]any{"threadId": c.resume.Thread, "excludeTurns": true}, ""); err != nil {
		_ = c.CloseInput()
		return err
	}
	return nil
}

// call writes the request method with params and waits for its answer,
// under ctx: its result, or ErrCodexNotStarted with why.
func (c *Codex) call(ctx context.Context, method string, params any, ref string) (json.RawMessage, error) {
	id, answer, err := c.request(method, params, ref)
	if err != nil {
		return nil, fmt.Errorf("%w (%s was not written: %v)", ErrCodexNotStarted, method, err)
	}
	result := func(a codexAnswer) (json.RawMessage, error) {
		switch {
		case a.refused != nil:
			return nil, a.refused
		case a.err != nil:
			return nil, fmt.Errorf("%w (%s was refused: %s)", ErrCodexNotStarted, method, cutWords(a.err.Message))
		}
		return a.result, nil
	}
	select {
	case a := <-answer:
		return result(a)
	case <-ctx.Done():
		c.forget(id)
		return nil, fmt.Errorf("%w (no answer to %s: %v)", ErrCodexNotStarted, method, ctx.Err())
	case <-c.readDone:
		select {
		case a := <-answer:
			return result(a)
		default:
		}
		return nil, fmt.Errorf("%w (its output ended before it answered %s)", ErrCodexNotStarted, method)
	}
}

// request writes a request under a new id and returns the id and where its
// answer goes.
func (c *Codex) request(method string, params any, ref string) (string, chan codexAnswer, error) {
	c.mu.Lock()
	if len(c.calls) >= maxCodexCalls {
		c.mu.Unlock()
		return "", nil, errors.New("too many requests wait for their answers")
	}
	c.nextID++
	id := strconv.FormatInt(c.nextID, 10)
	call := &codexCall{method: method, ref: ref, answer: make(chan codexAnswer, 1)}
	c.calls[id] = call
	c.mu.Unlock()
	msg := map[string]any{"id": json.Number(id), "method": method}
	if params != nil {
		msg["params"] = params
	}
	if err := c.writeJSON(msg); err != nil {
		c.forget(id)
		return "", nil, err
	}
	return id, call.answer, nil
}

func (c *Codex) forget(id string) {
	c.mu.Lock()
	delete(c.calls, id)
	c.mu.Unlock()
}

// checkCodexInitialize is the shape check of an initialize answer: an
// object with a userAgent, and the version it names, when it names one, at
// or above CodexMinVersion. The user agent's form ("<client>/0.172.0
// (...)") is not documented: one that names no version passes, the probed
// version having been checked before the start. Nothing else of it is kept
// (its codexHome is a path of the person's).
func checkCodexInitialize(raw json.RawMessage) error {
	m := object(raw)
	if m == nil {
		return fmt.Errorf("%w (its initialize answer is not an object)", ErrCodexNotStarted)
	}
	var ua string
	field(m, "userAgent", &ua)
	if ua == "" {
		return fmt.Errorf("%w (its initialize answer has no userAgent)", ErrCodexNotStarted)
	}
	if v := codexUserAgentVersion.FindStringSubmatch(ua); v != nil && !versionAtLeast(v[1], CodexMinVersion) {
		return fmt.Errorf("%w (version %s; a chat needs %s or later)", ErrCodexNotQualified, v[1], CodexMinVersion)
	}
	return nil
}

// codexUserAgentVersion finds the version in a user agent: the numbers
// after the first slash.
var codexUserAgentVersion = regexp.MustCompile(`^[^/\s]+/(\d+\.\d+\.\d+)`)

// codexApprovalPolicies are the approval policies a resumed conversation
// may hold for a chat to take it (AskForApproval's strings; a granular
// policy is an object the driver does not read).
var codexApprovalPolicies = []string{"untrusted", "on-request", "never"}

// checkResume is the check of the resume's answer, made before anything of
// it is published: the thread asked for, the session's folder, the person
// as reviewer, a known approval policy and sandbox, a permission profile
// absent, null or of its shape, and, for a session not launched with yolo,
// a policy that asks. Its thread's id is returned. Nothing is ranked: the
// conversation runs under what it holds, as its terminal does.
func (c *Codex) checkResume(raw json.RawMessage) (string, error) {
	if !session.KeysOnce(raw) {
		return "", fmt.Errorf("%w (its resume's answer names a key twice)", ErrCodexNotStarted)
	}
	m := object(raw)
	id := threadOf(raw)
	if m == nil || id == "" || id != c.resume.Thread {
		return "", fmt.Errorf("%w (its resume's answer names another thread)", ErrCodexNotStarted)
	}
	var cwd string
	if !fieldIs(m, "cwd", &cwd) || !c.sameFolder(cwd) {
		return "", fmt.Errorf("%w (its resume's answer names another folder)", ErrCodexNotStarted)
	}
	var reviewer string
	if !fieldIs(m, "approvalsReviewer", &reviewer) || reviewer != "user" {
		return "", ErrCodexAutoReviewer
	}
	if !oneOf(codexApprovalPolicies...)(m["approvalPolicy"]) {
		return "", fmt.Errorf("%w (its resume's answer holds an approval policy a chat does not read)", ErrCodexNotStarted)
	}
	if !codexSandbox(m["sandbox"]) {
		return "", fmt.Errorf("%w (its resume's answer holds a sandbox a chat does not read)", ErrCodexNotStarted)
	}
	if p, ok := m["activePermissionProfile"]; ok && !isNull(p) && !codexProfile.read(p) {
		return "", fmt.Errorf("%w (its resume's answer holds a permission profile a chat does not read)", ErrCodexNotStarted)
	}
	var policy string
	field(m, "approvalPolicy", &policy)
	if policy == "never" && !c.yolo {
		return "", ErrCodexNeverAsks
	}
	return id, nil
}

// sameFolder says the folder a resume's answer names is the session's,
// like with like: the session's folder is the one its launch resolved
// (every symbolic link followed), so each path is resolved the same way
// before they are compared, and a project reached through a link is the
// folder it leads to. A path that is not absolute or cannot be resolved,
// and any other folder, is not the session's.
func (c *Codex) sameFolder(answer string) bool {
	if answer == "" || c.folder == "" || !filepath.IsAbs(answer) || !filepath.IsAbs(c.folder) {
		return false
	}
	a, err := c.resolve(filepath.Clean(answer))
	if err != nil {
		return false
	}
	f, err := c.resolve(filepath.Clean(c.folder))
	if err != nil {
		return false
	}
	return a == f
}

// threadOf is the id of a thread/resume answer's thread.
func threadOf(raw json.RawMessage) string {
	var id string
	field(object(get(object(raw), "thread")), "id", &id)
	return id
}

// Send writes m as a new turn's input (turn/start with one text input, the
// text as written: encoded as JSON, nothing added or taken out). The answer
// to it is the server taking the message (Accepted with m.Ref); a refusal
// is told as a notice, and the message stays unconfirmed.
func (c *Codex) Send(_ context.Context, m session.Message) error {
	c.mu.Lock()
	thread := c.thread
	c.mu.Unlock()
	if thread == "" {
		return errors.New("agentproto: no thread is resumed")
	}
	params := map[string]any{"threadId": thread, "input": []map[string]any{{"type": "text", "text": m.Text}}}
	// A turn is under way from before the write: its answer, and its end,
	// may come before the write returns.
	c.mu.Lock()
	c.turning = true
	c.mu.Unlock()
	_, _, err := c.request("turn/start", params, m.Ref)
	if err != nil {
		c.mu.Lock()
		c.turning = c.turn != ""
		c.mu.Unlock()
	}
	return err
}

// Interrupt writes turn/interrupt for the turn under way; "the turn
// finishes with status: interrupted" (the app-server page), which arrives as
// its turn/completed. Asked before the turn's id is known, it is written as
// the id arrives.
func (c *Codex) Interrupt(context.Context) error {
	c.mu.Lock()
	thread, turn := c.thread, c.turn
	if turn == "" {
		if c.turning {
			c.interruptWanted = true
		}
		c.mu.Unlock()
		return nil
	}
	c.mu.Unlock()
	_, _, err := c.request("turn/interrupt", map[string]any{"threadId": thread, "turnId": turn}, "")
	return err
}

// interruptNow writes the interrupt asked before the turn had an id, once
// it has one. Read's goroutine calls it.
func (c *Codex) interruptNow() {
	c.mu.Lock()
	want, thread, turn := c.interruptWanted, c.thread, c.turn
	if want && turn != "" {
		c.interruptWanted = false
	}
	c.mu.Unlock()
	if want && turn != "" {
		go func() { _, _, _ = c.request("turn/interrupt", map[string]any{"threadId": thread, "turnId": turn}, "") }()
	}
}

// Reply answers the request ref: accept for an allow; for anything else
// (a deny, and a withdrawal the session makes) the refusal the request
// lists, decline before cancel. A reply takes its request's one place
// among the replies waiting for the writer (another reply to it while one
// waits answers nothing), and leaves the wait at once, answering nothing,
// when the request is cleared or replaced meanwhile. The answer and every
// clear of the request (its turn's end, its resolution, its item's
// completion, a request that replaces it) are one serialized step: Reply
// holds the writer, then checks under the driver's lock that the request
// is still open, of the open turn, its item unfinished, and only then
// writes. A request cleared before that check is answered with nothing
// (ErrNoRequest): the session records it withdrawn. A reply that finds the
// replies waiting at their bound ends the chat (endChat) and answers
// ErrCodexBack, as does every reply once the chat has ended, and every
// write it was making then: the session goes back to its terminal, or
// ends, with nothing left waiting for the writer.
func (c *Codex) Reply(_ context.Context, ref string, v session.Verdict) error {
	c.mu.Lock()
	if c.endedNow() {
		c.mu.Unlock()
		return ErrCodexBack
	}
	r := c.requests[ref]
	if r == nil || r.state != reqOpen || r.replying {
		c.mu.Unlock()
		return ErrNoRequest
	}
	if c.replyWaits >= maxCodexReplyWaits {
		// No place: the chat ends, and the request with it.
		c.dropLocked(ref, r)
		c.mu.Unlock()
		c.endChat()
		return ErrCodexBack
	}
	r.replying = true
	c.replyWaits++
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		r.replying = false
		c.replyWaits--
		c.mu.Unlock()
	}()
	if err := c.takeWriter(r.gone); err != nil {
		if errors.Is(err, errRequestGone) {
			// Cleared or replaced while it waited: the verdict reaches no
			// request.
			c.mu.Lock()
			seam := c.replyGaveUp
			c.mu.Unlock()
			if seam != nil {
				seam()
			}
			return ErrNoRequest
		}
		return err
	}
	defer c.dropWriter()
	c.mu.Lock()
	if c.requests[ref] != r || r.state != reqOpen || r.turn == "" || r.turn != c.turn {
		c.mu.Unlock()
		// Answered, cleared or replaced already: the verdict reaches no
		// request.
		return ErrNoRequest
	}
	result, ok := codexResult(r, v)
	if !ok {
		// A verdict this request does not take (an answer for the session
		// where none is offered): nothing is written.
		c.dropLocked(ref, r)
		c.mu.Unlock()
		return ErrNoRequest
	}
	r.state = reqWriting
	if !(v.Allow && !v.Cancel) && r.item != "" {
		c.refused[r.item] = true
	}
	c.mu.Unlock()
	b, err := encodeLine(map[string]any{"id": r.id, "result": result})
	if err == nil {
		err = c.writeLocked(b)
	}
	c.mu.Lock()
	c.dropLocked(ref, r)
	if err != nil && c.endedNow() {
		// The write the chat's end cut short.
		err = ErrCodexBack
	}
	c.mu.Unlock()
	return err
}

// errRequestGone is takeWriter's answer when the request a reply waits for
// is let go.
var errRequestGone = errors.New("agentproto: the request is gone")

// takeWriter waits for the writer: nil once it holds it (dropWriter lets it
// go); without it, errRequestGone once gone is closed and ErrCodexBack once
// the chat has ended. Every goroutine that waits for the writer or holds it
// is counted (writers).
func (c *Codex) takeWriter(gone <-chan struct{}) error {
	c.mu.Lock()
	c.writers++
	c.mu.Unlock()
	var err error
	select {
	case c.writer <- struct{}{}:
		return nil
	case <-gone:
		err = errRequestGone
	case <-c.ended:
		err = ErrCodexBack
	}
	c.mu.Lock()
	c.writers--
	c.mu.Unlock()
	return err
}

// dropWriter lets the writer go.
func (c *Codex) dropWriter() {
	<-c.writer
	c.mu.Lock()
	c.writers--
	c.mu.Unlock()
}

// endChat ends the chat by the driver's own decision: Read returns
// ErrCodexBack, and nothing waits for the writer any more.
func (c *Codex) endChat() { c.endOnce.Do(func() { close(c.ended) }) }

// endedNow says the chat has ended (endChat).
func (c *Codex) endedNow() bool {
	select {
	case <-c.ended:
		return true
	default:
		return false
	}
}

// onWriter is how many goroutines wait for the writer or hold it (a
// test's read).
func (c *Codex) onWriter() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.writers
}

// codexResult is the line's result a verdict writes for r, false for a
// verdict r does not take. A tool server's request: an allow accepts; the
// person's refusal cancels with the terminal's own reason; any other
// refusal (a close the session made) cancels with none; an answer for the
// session is never written. A command's or a file change's: an allow
// accepts; an answer for the session writes acceptForSession for a file
// change alone; a refusal writes the one the request lists.
func codexResult(r *codexRequest, v session.Verdict) (map[string]any, bool) {
	allow := v.Allow && !v.Cancel
	if r.method == codexElicitation {
		switch {
		case v.ForSession:
			return nil, false
		case allow:
			return map[string]any{"action": "accept", "content": nil, "_meta": nil}, true
		case v.ByPerson && !v.Cancel:
			return map[string]any{"action": "cancel", "content": nil, "_meta": map[string]any{"codex_approval_cancellation_reason": "user"}}, true
		}
		return map[string]any{"action": "cancel", "content": nil, "_meta": nil}, true
	}
	switch {
	case v.ForSession && allow && r.method == "item/fileChange/requestApproval":
		return map[string]any{"decision": "acceptForSession"}, true
	case v.ForSession:
		return nil, false
	case allow:
		return map[string]any{"decision": "accept"}, true
	}
	return map[string]any{"decision": r.refusal}, true
}

// dropLocked lets the request ref go, and ends the wait of a reply to it.
// The caller holds c.mu.
func (c *Codex) dropLocked(ref string, r *codexRequest) {
	if c.requests[ref] == r {
		delete(c.requests, ref)
		close(r.gone)
	}
	if c.byKey[r.key] == ref {
		delete(c.byKey, r.key)
	}
}

// replyWaiting is how many replies hold a place now (a test's read).
func (c *Codex) replyWaiting() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.replyWaits
}

// CloseInput ends the child's input; nothing is written after it.
func (c *Codex) CloseInput() error {
	c.cmu.Lock()
	if c.closed {
		c.cmu.Unlock()
		return nil
	}
	c.closed = true
	c.cmu.Unlock()
	return c.in.Close()
}

// encodeLine is v as one line, HTML characters as they are.
func encodeLine(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// writeJSON writes v as one line.
func (c *Codex) writeJSON(v any) error {
	b, err := encodeLine(v)
	if err != nil {
		return err
	}
	if err := c.takeWriter(nil); err != nil {
		return err
	}
	defer c.dropWriter()
	return c.writeLocked(b)
}

// writeLocked writes b. The caller holds the writer.
func (c *Codex) writeLocked(b []byte) error {
	if c.endedNow() {
		return ErrCodexBack
	}
	c.cmu.Lock()
	closed := c.closed
	c.cmu.Unlock()
	if closed {
		return errInputClosed
	}
	_, err := c.in.Write(b)
	return err
}

// Read reads the app server's output a line at a time and hands the
// session each event in order, each applied before the next line is read.
// It returns io.EOF at the output's end, ctx's error once ctx ends,
// ErrCodexUnreadable for a line that is not a JSON object, ErrCodexBack for
// a line past session.MaxProtocolLine (nothing is inferred from its cut
// start: a request in it could be answered by nobody), for an answer that
// names a key twice, for a request no response the program lists
// answers, and once a reply found no place (Reply); ErrCodexNotSignedIn
// when the server says before a first answer that it is not signed in. Unknown
// methods, and every event of another thread or turn, change nothing.
func (c *Codex) Read(ctx context.Context, e session.ProtocolEvents) error {
	defer c.readOnce.Do(func() { close(c.readDone) })
	lines := make(chan line)
	quit := make(chan struct{})
	defer close(quit)
	go readLines(c.out, lines, quit)
	for {
		if c.endedNow() {
			return ErrCodexBack
		}
		var l line
		select {
		case l = <-lines:
		case <-ctx.Done():
			return ctx.Err()
		case <-c.ended:
			// A reply found no place (Reply): the chat ends, nothing more
			// of it applied.
			return ErrCodexBack
		}
		if l.err != nil {
			return l.err
		}
		if l.cut {
			return ErrCodexBack
		}
		if len(bytes.TrimSpace(l.b)) == 0 {
			continue
		}
		if err := c.handle(l.b, e); err != nil {
			return err
		}
		if c.afterRead != nil {
			c.afterRead()
		}
	}
}

// handle hands the session what one message says: a notification, a
// request of the server's, or the answer to one of the driver's.
func (c *Codex) handle(b []byte, e session.ProtocolEvents) error {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil || m == nil {
		if err == nil {
			err = errors.New("not an object")
		}
		return fmt.Errorf("%w (%v)", ErrCodexUnreadable, err)
	}
	var method string
	field(m, "method", &method)
	id, hasID := m["id"]
	params := object(m["params"])
	switch {
	case method != "" && hasID:
		return c.serverRequest(method, id, b, params, e)
	case method != "":
		return c.notification(method, b, params, e)
	case hasID:
		// An answer is read whole, every key once, before anything is
		// taken from it: a line that names its id, its result or its
		// error twice, or a key twice inside them, answers no call of
		// the driver's it could be told apart from. Nothing of it is
		// told; the chat goes back to its terminal, and a start waiting
		// for it fails (its output ended before it answered).
		if !session.KeysOnce(b) {
			return ErrCodexBack
		}
		c.answer(id, m, e)
	}
	return nil
}

// answer is the answer to one of the driver's requests.
func (c *Codex) answer(id json.RawMessage, m map[string]json.RawMessage, e session.ProtocolEvents) {
	key, ok := requestKey(id)
	if !ok || !strings.HasPrefix(key, "n:") {
		return
	}
	key = strings.TrimPrefix(key, "n:")
	c.mu.Lock()
	call := c.calls[key]
	delete(c.calls, key)
	c.mu.Unlock()
	if call == nil {
		return
	}
	a := codexAnswer{result: m["result"]}
	if raw, ok := m["error"]; ok && !isNull(raw) {
		a.err = &codexError{}
		field(object(raw), "message", &a.err.Message)
		field(object(raw), "code", &a.err.Code)
	}
	switch call.method {
	case "thread/resume":
		if a.err == nil {
			// Nothing of the answer reaches the session before its check.
			t, err := c.checkResume(a.result)
			if err != nil {
				a.refused = err
				break
			}
			c.mu.Lock()
			c.thread = t
			c.mu.Unlock()
			e.Conversation(t)
		}
	case "turn/start":
		if a.err != nil {
			c.mu.Lock()
			c.turning = c.turn != ""
			c.mu.Unlock()
			e.Notice(NoticeNotTaken, CodexNotTakenWords)
			break
		}
		e.Accepted(call.ref)
		var turn string
		field(object(get(object(a.result), "turn")), "id", &turn)
		c.mu.Lock()
		if c.turn == "" && turn != "" && c.turning {
			c.turn = turn
		}
		c.mu.Unlock()
		c.interruptNow()
	}
	call.answer <- a
}

func isNull(raw json.RawMessage) bool {
	t := bytes.TrimSpace(raw)
	return len(t) == 0 || bytes.Equal(t, []byte("null"))
}

// ofThread says params name the thread resumed. A message that names none,
// or any before the resume's answer passed its check, is of no thread of
// the chat's.
func (c *Codex) ofThread(params map[string]json.RawMessage) bool {
	var t string
	if !fieldIs(params, "threadId", &t) || t == "" {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.thread != "" && t == c.thread
}

// ofTurn says params name the open turn.
func (c *Codex) ofTurn(params map[string]json.RawMessage) bool {
	var t string
	if !fieldIs(params, "turnId", &t) || t == "" {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.turn != "" && t == c.turn
}

// notification is one of the server's notifications. Each the driver reads
// names the chat's thread; an item's, also the open turn.
func (c *Codex) notification(method string, line []byte, p map[string]json.RawMessage, e session.ProtocolEvents) error {
	if !c.ofThread(p) {
		return nil
	}
	switch method {
	case "turn/started":
		var turn string
		field(object(p["turn"]), "id", &turn)
		if turn == "" {
			return nil
		}
		c.mu.Lock()
		if c.turn != "" && c.turn != turn {
			// A turn while another is open: none of the chat's.
			c.mu.Unlock()
			return nil
		}
		c.turn, c.turning = turn, true
		c.mu.Unlock()
		c.r.before, c.r.errorTold = c.r.total, false
		e.TurnStarted(turn)
		c.interruptNow()
	case "item/started":
		if c.ofTurn(p) {
			c.itemStarted(line, p, e)
		}
	case "item/agentMessage/delta":
		if !c.ofTurn(p) {
			return nil
		}
		var item, delta string
		field(p, "itemId", &item)
		field(p, "delta", &delta)
		if item == "" || delta == "" {
			return nil
		}
		if _, open := c.r.streamed[item]; !open && len(c.r.streamed) >= maxStreamed {
			return nil
		}
		c.r.streamed[item] += len(delta)
		e.Text(item, delta, false)
	case "item/completed":
		if c.ofTurn(p) {
			c.itemCompleted(object(p["item"]), e)
		}
	case "thread/tokenUsage/updated":
		total := object(get(object(p["tokenUsage"]), "total"))
		var in, out int64
		field(total, "inputTokens", &in)
		field(total, "outputTokens", &out)
		c.r.total = codexTokens{in: in, out: out}
	case "serverRequest/resolved":
		key, ok := requestKey(p["requestId"])
		if !ok {
			return nil
		}
		c.mu.Lock()
		ref, open := c.byKey[key]
		var r *codexRequest
		if open {
			r = c.requests[ref]
			open = r != nil && r.state == reqOpen
		}
		if open {
			c.dropLocked(ref, r)
		}
		c.mu.Unlock()
		if open {
			e.PermissionWithdrawn(ref)
		}
	case "error":
		var retry bool
		field(p, "willRetry", &retry)
		info, message := turnError(object(p["error"]))
		if retry {
			return nil
		}
		if info == "unauthorized" && !c.r.answered {
			return c.notSignedIn(e)
		}
		if message != "" && !c.r.errorTold {
			c.r.errorTold = true
			e.Notice(NoticeAgentError, message)
		}
	case "turn/completed":
		turn := object(p["turn"])
		var id string
		field(turn, "id", &id)
		c.mu.Lock()
		ours := id != "" && id == c.turn
		c.mu.Unlock()
		if !ours {
			return nil
		}
		return c.turnCompleted(turn, e)
	}
	return nil
}

// turnError is a turn error's codexErrorInfo, where it is one of the named
// ones, and its message.
func turnError(err map[string]json.RawMessage) (info, message string) {
	field(err, "codexErrorInfo", &info)
	field(err, "message", &message)
	return info, message
}

// notSignedIn ends the read: the agent is not signed in.
func (c *Codex) notSignedIn(e session.ProtocolEvents) error {
	e.Notice(NoticeNotSignedIn, CodexNotSignedInWords)
	return ErrCodexNotSignedIn
}

// turnCompleted is the open turn's end: its requests cleared before the
// session is told (a reply on its way after this writes nothing), the texts
// still open closed, its outcome and what it used.
func (c *Codex) turnCompleted(turn map[string]json.RawMessage, e session.ProtocolEvents) error {
	var status string
	field(turn, "status", &status)
	info, message := turnError(object(turn["error"]))
	if status == "failed" && info == "unauthorized" && !c.r.answered {
		return c.notSignedIn(e)
	}
	c.mu.Lock()
	for ref, r := range c.requests {
		if r.state == reqOpen {
			c.dropLocked(ref, r)
		}
	}
	c.turn, c.turning, c.interruptWanted = "", false, false
	clear(c.refused)
	c.mu.Unlock()
	clear(c.r.tools)
	c.r.toolSeq = nil
	for _, ref := range slices.Sorted(maps.Keys(c.r.streamed)) {
		e.Text(ref, "", true)
	}
	clear(c.r.streamed)
	outcome := "error"
	switch status {
	case "completed":
		outcome = "done"
	case "interrupted":
		outcome = "interrupted"
	case "failed":
		switch info {
		case "usageLimitExceeded", "contextWindowExceeded", "sessionBudgetExceeded":
			outcome = "limit"
		}
		if message != "" && !c.r.errorTold {
			e.Notice(NoticeAgentError, message)
		}
	}
	if outcome == "done" {
		c.r.answered = true
	}
	u := session.Usage{}
	if t, b := c.r.total, c.r.before; t.in >= b.in && t.out >= b.out {
		u.InputTokens, u.OutputTokens = t.in-b.in, t.out-b.out
	}
	c.r.before, c.r.errorTold = c.r.total, false
	e.TurnEnded(outcome, u)
	return nil
}

// itemStarted is an item of the open turn begun: a step announced with its
// input. A message's words come as its deltas and its completion.
func (c *Codex) itemStarted(line []byte, p map[string]json.RawMessage, e session.ProtocolEvents) {
	item := object(p["item"])
	var id, kind string
	field(item, "id", &id)
	field(item, "type", &kind)
	if id == "" {
		return
	}
	name, input, summary, ok := codexStep(kind, item)
	if !ok {
		return
	}
	c.announce(id, name, input, summary, codexBindable(kind, line, p["item"]), e)
}

// announce tells the session of a step, once.
func (c *Codex) announce(id, name string, input []byte, summary string, bindable bool, e session.ProtocolEvents) {
	r := &c.r
	if _, open := r.tools[id]; open {
		return
	}
	r.toolSeq = append(r.toolSeq, id)
	if len(r.toolSeq) > maxOpenTools {
		delete(r.tools, r.toolSeq[0])
		r.toolSeq = r.toolSeq[1:]
	}
	r.tools[id] = codexTool{name: name, input: input, bindable: bindable}
	e.ToolStarted(session.ToolStep{Ref: id, Name: name, Input: bytes.Clone(input), Summary: summary})
}

// codexStep is the step an item is, by its type: its name, its input as the
// session keeps it and the person is asked about, and its one line.
// Messages, reasoning, plans and the rest are no step.
func codexStep(kind string, item map[string]json.RawMessage) (name string, input []byte, summary string, ok bool) {
	switch kind {
	case "commandExecution":
		var command, cwd string
		field(item, "command", &command)
		field(item, "cwd", &cwd)
		return "commandExecution", commandInput(command, cwd), command, true
	case "fileChange":
		var changes []json.RawMessage
		field(item, "changes", &changes)
		in, first := changesInput(changes)
		return "fileChange", in, first, true
	case "mcpToolCall":
		var server, tool string
		field(item, "server", &server)
		field(item, "tool", &tool)
		return "mcp__" + server + "__" + tool, argumentsOf(item), "", true
	case "dynamicToolCall":
		var tool string
		field(item, "tool", &tool)
		return tool, argumentsOf(item), "", tool != ""
	case "webSearch":
		var query string
		field(item, "query", &query)
		b, _ := marshal(map[string]any{"query": query})
		return "webSearch", b, query, true
	}
	return "", nil, "", false
}

// commandInput is a command's input as the session keeps it: its command
// line and its folder.
func commandInput(command, cwd string) []byte {
	b, _ := marshal(map[string]any{"command": command, "cwd": cwd})
	return b
}

// changesInput is a file change's input: each change's path, its kind
// (its type, and the place it moves the file to where it moves one) and its
// diff; and the first path.
func changesInput(changes []json.RawMessage) ([]byte, string) {
	list := make([]map[string]any, 0, len(changes))
	first := ""
	for _, raw := range changes {
		ch := object(raw)
		var path, diff, kind, moveTo string
		field(ch, "path", &path)
		field(ch, "diff", &diff)
		field(object(ch["kind"]), "type", &kind)
		field(object(ch["kind"]), "move_path", &moveTo)
		if first == "" {
			first = path
		}
		k := map[string]any{"type": kind}
		if moveTo != "" {
			k["move_path"] = moveTo
		}
		list = append(list, map[string]any{"path": path, "kind": k, "diff": diff})
	}
	b, _ := marshal(map[string]any{"changes": list})
	return b, first
}

// codexBindable says a command's or a file change's item, as announced, may
// be named by a request: a line with no key twice, the item of its closed
// shape (codexCommandItem, codexFileChangeItem), in progress, with no result
// yet (a command's output, exit, duration and end all null; a change's end
// null and at least one change).
func codexBindable(kind string, line []byte, raw json.RawMessage) bool {
	if !session.KeysOnce(line) {
		return false
	}
	item := object(raw)
	var status string
	field(item, "status", &status)
	if status != "inProgress" {
		return false
	}
	switch kind {
	case "commandExecution":
		if !codexCommandItem.read(raw) {
			return false
		}
		for _, k := range []string{"aggregatedOutput", "exitCode", "durationMs", "completedAtMs"} {
			if !isNull(item[k]) {
				return false
			}
		}
		var command string
		field(item, "command", &command)
		return command != ""
	case "fileChange":
		if !codexFileChangeItem.read(raw) || !isNull(item["completedAtMs"]) {
			return false
		}
		var changes []json.RawMessage
		field(item, "changes", &changes)
		return len(changes) > 0
	}
	return false
}

// argumentsOf is a tool call's arguments as the server gave them, {} for
// none.
func argumentsOf(item map[string]json.RawMessage) []byte {
	if raw, ok := item["arguments"]; ok && !isNull(raw) {
		return bytes.Clone(raw)
	}
	return []byte("{}")
}

// marshal is json.Marshal with HTML characters as they are.
func marshal(v any) ([]byte, error) {
	b, err := encodeLine(v)
	if err != nil {
		return nil, err
	}
	return bytes.TrimRight(b, "\n"), nil
}

// fieldIs is field, saying whether m[key] was there and of dst's type.
func fieldIs[T any](m map[string]json.RawMessage, key string, dst *T) bool {
	raw, ok := m[key]
	if !ok {
		return false
	}
	return json.Unmarshal(raw, dst) == nil
}

// itemCompleted is an item's final state ("treat this as the
// authoritative state"): a message's words closed, a step's result, the
// files a change wrote. A request bound to the item is cleared first: a
// reply on its way after this writes nothing.
func (c *Codex) itemCompleted(item map[string]json.RawMessage, e session.ProtocolEvents) {
	var id, kind string
	field(item, "id", &id)
	field(item, "type", &kind)
	if id == "" {
		return
	}
	if kind == "agentMessage" {
		var text string
		field(item, "text", &text)
		streamed, was := c.r.streamed[id]
		if !was && text == "" {
			return
		}
		delete(c.r.streamed, id)
		rest := text
		switch {
		case !was:
		case streamed <= len(text):
			rest = text[streamed:]
		default:
			rest = ""
		}
		e.Text(id, rest, true)
		return
	}
	name, input, summary, ok := codexStep(kind, item)
	if !ok {
		return
	}
	c.mu.Lock()
	for ref, r := range c.requests {
		if r.item == id && r.state == reqOpen {
			c.dropLocked(ref, r)
		}
	}
	refused := c.refused[id]
	c.mu.Unlock()
	// A step whose start was not told is announced as it ends.
	c.announce(id, name, input, summary, false, e)
	delete(c.r.tools, id)
	var status string
	field(item, "status", &status)
	res := session.ToolResult{Status: session.ToolOK}
	switch status {
	case "failed":
		res.Status = session.ToolError
	case "declined":
		// Denied only where the driver refused this item's own request.
		res.Status = session.ToolError
		if refused {
			res.Status = session.ToolDenied
		}
	}
	var ms int64
	field(item, "durationMs", &ms)
	if ms > 0 {
		res.Duration = time.Duration(ms) * time.Millisecond
	}
	switch kind {
	case "commandExecution":
		var exit *int
		field(item, "exitCode", &exit)
		res.Exit = exit
		if exit != nil && *exit != 0 && res.Status == session.ToolOK {
			res.Status = session.ToolError
		}
		var output string
		field(item, "aggregatedOutput", &output)
		res.Output = []byte(output)
	case "mcpToolCall":
		var message string
		field(object(item["error"]), "message", &message)
		if message != "" {
			res.Output = []byte(message)
		} else {
			var content json.RawMessage
			field(object(item["result"]), "content", &content)
			res.Output = resultText(content)
		}
	case "dynamicToolCall":
		var success *bool
		field(item, "success", &success)
		if success != nil && !*success && res.Status == session.ToolOK {
			res.Status = session.ToolError
		}
		var content json.RawMessage
		field(item, "contentItems", &content)
		res.Output = resultText(content)
	}
	e.ToolEnded(id, res)
	if kind == "fileChange" && res.Status == session.ToolOK {
		var changes []json.RawMessage
		field(item, "changes", &changes)
		for _, raw := range changes {
			for _, f := range codexFileChanges(id, object(raw)) {
				e.FileChanged(f)
			}
		}
	}
}

// codexFileChange is a change a file change item made: its path, its op by
// its kind, the lines its diff adds and removes, and the diff. A diff with
// no line marked added or removed (the form Codex gives a whole file added
// or deleted) counts every line of it for an add or a delete.
func codexFileChange(tool string, ch map[string]json.RawMessage) (session.FileChange, bool) {
	var path, diff, kind string
	field(ch, "path", &path)
	field(ch, "diff", &diff)
	field(object(ch["kind"]), "type", &kind)
	if path == "" {
		return session.FileChange{}, false
	}
	var moveTo string
	field(object(ch["kind"]), "move_path", &moveTo)
	if moveTo != "" {
		// A move: the change lands at its destination.
		path = moveTo
	}
	f := session.FileChange{Tool: tool, Path: path, Op: session.ChangeEdit}
	switch kind {
	case "add":
		f.Op = session.ChangeCreate
	case "delete":
		f.Op = session.ChangeDelete
	}
	lines := strings.Split(strings.TrimSuffix(diff, "\n"), "\n")
	for _, l := range lines {
		switch {
		case strings.HasPrefix(l, "+++"), strings.HasPrefix(l, "---"):
		case strings.HasPrefix(l, "+"):
			f.Added++
		case strings.HasPrefix(l, "-"):
			f.Removed++
		}
	}
	if diff != "" && f.Added == 0 && f.Removed == 0 {
		switch f.Op {
		case session.ChangeCreate:
			f.Added = len(lines)
		case session.ChangeDelete:
			f.Removed = len(lines)
		}
	}
	if diff != "" {
		f.Diff = []byte(diff)
	}
	return f, true
}

// codexFileChanges are the files a change made: its file changed, and for a
// move the file at its destination and the one it left, deleted.
func codexFileChanges(tool string, ch map[string]json.RawMessage) []session.FileChange {
	f, ok := codexFileChange(tool, ch)
	if !ok {
		return nil
	}
	out := []session.FileChange{f}
	var from string
	field(ch, "path", &from)
	if from != f.Path {
		out = append(out, session.FileChange{Tool: tool, Path: from, Op: session.ChangeDelete})
	}
	return out
}

// serverRequest is a request the server makes of the driver. A request
// whose id names nothing (null, a fraction, an object) cannot be answered:
// the chat goes back to its terminal. A request named by the id of one the
// driver holds clears that one and closes its card before anything else. A command's or a file change's
// approval is the approval path's; an elicitation, toolRequest's. The
// program's own question to a person and its request for more permissions
// take no refusal a chat could give: the open turn is stopped, and the chat
// says to continue in the terminal. Every other request is refused as a
// method the driver does not answer (none of them is asked of a client like
// this one: a client tool's call, a sign-in's tokens, an attestation, the
// older approvals).
func (c *Codex) serverRequest(method string, id json.RawMessage, line []byte, p map[string]json.RawMessage, e session.ProtocolEvents) error {
	key, ok := requestKey(id)
	if !ok {
		return ErrCodexBack
	}
	// A request named by the id of one the driver holds replaces it,
	// whatever becomes of the new one: the old one is cleared and its card
	// closed first, so that no verdict on it is written under an id that
	// now names the new one. One whose answer is being written is let go,
	// its answer the program's to settle.
	c.mu.Lock()
	old, reused := c.byKey[key]
	if reused {
		if r := c.requests[old]; r != nil {
			reused = r.state == reqOpen
			c.dropLocked(old, r)
		} else {
			reused = false
		}
	}
	c.mu.Unlock()
	if reused {
		e.PermissionWithdrawn(old)
	}
	switch method {
	case "item/commandExecution/requestApproval", "item/fileChange/requestApproval":
		return c.approval(method, id, key, line, p, e)
	case codexElicitation:
		c.toolRequest(id, key, line, p, e)
	case "item/tool/requestUserInput", "item/permissions/requestApproval":
		return c.stopFor(p, e)
	default:
		c.refuse(id)
	}
	return nil
}

// toolRequest takes a request the program passes on from a tool server: a
// tool's approval asking for nothing, every key of it as the table reads it
// (readServerRequest), naming the chat's thread and the open turn. It is
// handed to the session as a request of its own sort, which names no call
// (session.PermissionServer): the server's name as the program registered
// it, the server's message and claimed tool and arguments, in one
// canonical object. Any other is answered at once with the notice: one
// that carries the mark (codexMarked) and is not shown (it fails the table,
// names another thread or turn, or comes past a bound) is cancelled with no
// reason, as the session refuses one it was handed; an elicitation without
// the mark is declined.
func (c *Codex) toolRequest(id json.RawMessage, key string, line []byte, p map[string]json.RawMessage, e session.ProtocolEvents) {
	ask, ok := readServerRequest(line, get(object(line), "params"))
	c.mu.Lock()
	full := len(c.requests) >= maxCodexRequests || c.serverRequestsLocked() >= maxCodexServerRequests || c.replyWaits >= maxCodexReplyWaits
	c.mu.Unlock()
	if !ok || full || !c.ofThread(p) || !c.ofTurn(p) {
		action := "decline"
		if codexMarked(line) {
			action = "cancel"
		}
		_ = c.writeJSON(map[string]any{"id": id, "result": map[string]any{"action": action, "content": nil, "_meta": nil}})
		e.Notice(NoticeDeclined, CodexDeclinedWords)
		return
	}
	c.mu.Lock()
	c.reqSeq++
	ref := "codex-req-" + strconv.Itoa(c.reqSeq)
	c.requests[ref] = &codexRequest{id: bytes.Clone(id), key: key, method: codexElicitation, turn: c.turn, state: reqOpen, gone: make(chan struct{})}
	c.byKey[key] = ref
	c.mu.Unlock()
	e.Permission(session.PermissionRequest{Ref: ref, Kind: session.PermissionServer, Tool: ask.tool, Input: ask.input, Server: ask.server, Message: ask.message, DenyNoMessage: true})
}

// serverRequestsLocked is how many of the requests the driver holds a
// tool server's are. The caller holds c.mu.
func (c *Codex) serverRequestsLocked() int {
	n := 0
	for _, r := range c.requests {
		if r.method == codexElicitation {
			n++
		}
	}
	return n
}

// stopFor stops the open turn for a request of it that no response a chat
// may give answers, and tells the session so; a request of no open turn of
// the chat's cannot be stopped: the chat goes back to its terminal.
func (c *Codex) stopFor(p map[string]json.RawMessage, e session.ProtocolEvents) error {
	if !c.ofThread(p) || !c.ofTurn(p) {
		return ErrCodexBack
	}
	c.mu.Lock()
	thread, turn := c.thread, c.turn
	c.mu.Unlock()
	if _, _, err := c.request("turn/interrupt", map[string]any{"threadId": thread, "turnId": turn}, ""); err != nil {
		return ErrCodexBack
	}
	e.Notice(NoticeDeclined, CodexStoppedWords)
	return nil
}

// refuse answers a request with JSON-RPC's method-not-found.
func (c *Codex) refuse(id json.RawMessage) {
	_ = c.writeJSON(map[string]any{"id": id, "error": map[string]any{"code": -32601, "message": "Conductor does not answer this request"}})
}

// codexRefusal is the refusal a command's approval lists (its
// availableDecisions): decline, which refuses and lets the turn go on,
// before cancel, which also stops it; "" where it lists neither. A file
// change's request carries no list: its schema's decisions are its list,
// and it is refused decline. allow says the request lists accept.
func codexRefusal(method string, p map[string]json.RawMessage) (refusal string, allow bool) {
	if method == "item/fileChange/requestApproval" {
		return "decline", true
	}
	var list []json.RawMessage
	_ = json.Unmarshal(p["availableDecisions"], &list)
	for _, d := range list {
		var s string
		if json.Unmarshal(d, &s) != nil {
			continue
		}
		switch s {
		case "accept":
			allow = true
		case "decline":
			refusal = "decline"
		case "cancel":
			if refusal == "" {
				refusal = "cancel"
			}
		}
	}
	return refusal, allow
}

// approval takes a command's or a file change's approval. It is handed to
// the session only when all of this holds: its params are of their closed
// shape (codexCommandApproval, codexFileChangeApproval) with no key twice;
// it names the chat's thread and the open turn; the item it names was
// announced in that turn, of its kind, of its closed shape, in progress and
// unfinished; a command's line and folder are its item's, exactly; and the
// request lists accept and a refusal. Otherwise it is refused at once, by
// the refusal it lists, and the session is told nothing but a notice; where
// it lists none, the open turn is stopped. A command's request that carries
// a reason is put to the person with it: its input is the command, the
// folder and the reason (shownCommandInput), what the card shows and the
// answer names, and its step's input is the command and the folder alone,
// what the session binds it to the announced step by (StepInput).
func (c *Codex) approval(method string, id json.RawMessage, key string, line []byte, p map[string]json.RawMessage, e session.ProtocolEvents) error {
	refusal, allow := codexRefusal(method, p)
	shape := codexFileChangeApproval
	kind := "fileChange"
	if method == "item/commandExecution/requestApproval" {
		shape, kind = codexCommandApproval, "commandExecution"
	}
	var item string
	field(p, "itemId", &item)
	step, announced := c.r.tools[item]
	read := session.KeysOnce(line) && shape.read(get(object(line), "params")) && c.ofThread(p) && c.ofTurn(p) &&
		announced && step.bindable && step.name == kind
	input, stepInput := step.input, []byte(nil)
	if read && kind == "commandExecution" {
		var command, cwd string
		field(p, "command", &command)
		field(p, "cwd", &cwd)
		read = bytes.Equal(commandInput(command, cwd), step.input)
		if reason, ok := reasonOf(p); read && ok {
			input, stepInput = shownCommandInput(command, cwd, reason), step.input
		}
	}
	c.mu.Lock()
	full := len(c.requests) >= maxCodexRequests || c.replyWaits >= maxCodexReplyWaits
	c.mu.Unlock()
	if !read || !allow || refusal == "" || full {
		return c.refuseAtOnce(id, item, refusal, p, e)
	}
	c.mu.Lock()
	c.reqSeq++
	ref := "codex-req-" + strconv.Itoa(c.reqSeq)
	c.requests[ref] = &codexRequest{id: bytes.Clone(id), key: key, method: method, turn: c.turn, item: item, state: reqOpen, refusal: refusal, gone: make(chan struct{})}
	c.byKey[key] = ref
	c.mu.Unlock()
	// A file change's request offers an answer for the rest of the child's
	// session (its decisions' type holds acceptForSession); a command's,
	// in this version, does not.
	// A deny writes the request's refusal alone, with no message; where
	// that refusal is cancel (the request lists no decline) it stops the
	// turn.
	e.Permission(session.PermissionRequest{Ref: ref, Call: item, Tool: kind, Input: bytes.Clone(input), StepInput: bytes.Clone(stepInput), Cwd: cwdOf(kind, p),
		OffersSession: kind == "fileChange", DenyStopsTurn: refusal == "cancel", DenyNoMessage: true})
	return nil
}

// reasonOf is the reason a command's request carries, as its string
// decodes, and false where it carries none (absent or null). The table
// took only a string of at most MaxCodexReason bytes decoded.
func reasonOf(p map[string]json.RawMessage) (string, bool) {
	raw, present := p["reason"]
	if !present || isNull(raw) {
		return "", false
	}
	var reason string
	if json.Unmarshal(raw, &reason) != nil {
		return "", false
	}
	return reason, true
}

// shownCommandInput is a command's input as the person is asked about it
// when its request carries a reason: its command line, its folder and the
// reason, untrimmed (an empty one too).
func shownCommandInput(command, cwd, reason string) []byte {
	b, _ := marshal(map[string]any{"command": command, "cwd": cwd, "reason": reason})
	return b
}

// cwdOf is the folder a command's request names, "" for a file change's.
func cwdOf(kind string, p map[string]json.RawMessage) string {
	if kind != "commandExecution" {
		return ""
	}
	var cwd string
	field(p, "cwd", &cwd)
	return cwd
}

// refuseAtOnce answers a request the session is not asked: by the refusal
// it lists, with the notice (the refusal noted against the item it names,
// so that its step ends denied); where it lists none, by stopping the open
// turn it names, or, where that is no open turn of the chat's, by going
// back to the terminal.
func (c *Codex) refuseAtOnce(id json.RawMessage, item, refusal string, p map[string]json.RawMessage, e session.ProtocolEvents) error {
	if refusal == "" {
		return c.stopFor(p, e)
	}
	if item != "" && c.ofThread(p) && c.ofTurn(p) {
		c.mu.Lock()
		c.refused[item] = true
		c.mu.Unlock()
	}
	_ = c.writeJSON(map[string]any{"id": id, "result": map[string]any{"decision": refusal}})
	e.Notice(NoticeDeclined, CodexDeclinedWords)
	return nil
}

// object is raw as an object's fields, nil when it is none.
func object(raw json.RawMessage) map[string]json.RawMessage {
	if !isObject(raw) {
		return nil
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	return m
}

// get is m's key, nil for none.
func get(m map[string]json.RawMessage, key string) json.RawMessage {
	if m == nil {
		return nil
	}
	return m[key]
}
