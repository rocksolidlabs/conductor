package session

import (
	"bytes"
	"context"
	"errors"
	"regexp"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/rocksolidlabs/conductor/internal/proto"
)

// Submitting a line. What Conductor types itself (a crew member's role
// prompt, a handoff, a broadcast) and what a person sends from a reply box
// reach the program the way a terminal sends a paste followed by a key press:
// the text, wrapped in the bracketed-paste markers while the program has that
// mode on, then, SubmitPause later, a carriage return written on its own. A
// TUI that reads the text and its carriage return in one read takes the
// carriage return as part of a paste (Codex's paste-burst detector turns it
// into a newline; Claude Code collapses a read of over 800 bytes into a
// pasted block); written apart, it is Enter. A person's own keystrokes (Input)
// stay raw.

// Defaults of the submission routine (Options.SubmitPause, Options.ConfirmWait).
const (
	// SubmitPause is the pause between the text and its Enter.
	SubmitPause = 250 * time.Millisecond
	// ConfirmWait is how long Submit waits, for a prompt whose agent reports
	// taking it (Options.ConfirmSubmit and Submission.Confirm), before it
	// presses Enter once more.
	ConfirmWait = 3 * time.Second
	// EchoWait is how long the Enter of a line that must be seen in the
	// agent's prompt (Submission.PromptHoldsText) waits for the agent to
	// draw it there.
	EchoWait = time.Second
)

// The bracketed-paste markers a terminal wraps a paste in.
const (
	pasteStart = "\x1b[200~"
	pasteEnd   = "\x1b[201~"
)

// MaxSubmitText bounds the text of a submission, in bytes: with the paste
// markers around it, it fits one INPUT frame.
const MaxSubmitText = proto.MaxInput - len(pasteStart) - len(pasteEnd)

// TrustQuestionWords say why a person's typed text is refused while the
// agent's trust question, or another of its startup questions, shows: its
// Enter would pick whatever the dialog highlights (Claude Code highlights
// "No, exit"), or reach a screen that waits for something else (its
// sign-in, for a pasted code). The question's own choices
// (Options.TrustAnswers) or the terminal answer it.
const TrustQuestionWords = "the agent asks a startup question (whether to trust the folder, its sign-in, an update): answer with the question's choices, or in its terminal"

// ErrTrustQuestion is Submit's refusal of a person's text while the trust
// question shows.
var ErrTrustQuestion = errors.New(TrustQuestionWords)

// ErrNotAtPrompt is Submit's refusal of a line typed only at the agent's
// prompt (promptOnly) while the agent's screen is not its prompt
// (atPrompt): nothing of it was written. A person is told its words with
// not_sent (NotSentWords).
var ErrNotAtPrompt error = sentence(NotAtPromptWords)

// sentence is an error whose words are a whole sentence a person reads,
// its last stop included.
type sentence string

func (w sentence) Error() string { return string(w) }

// NotAtPromptWords say why a line typed only at the agent's prompt was
// refused, nothing typed: the screen, read as the writer took the line,
// was not that prompt (a screen of another shape, a dialog's choice, half
// a frame), and its terminal shows what it is.
const NotAtPromptWords = "the agent's screen is not recognised as its prompt: nothing was typed. Look at its terminal."

// StartupChoiceWords say why a line is refused, whole, while the startup
// questions' watch lasts and the agent's screen shows a numbered choice
// and no startup question the session knows: a key of the line could pick
// it (startupLine).
const StartupChoiceWords = "the agent's screen shows what may be a question: nothing was typed; answer it in its terminal"

// StartupNotAtPromptWords say why a line is refused, whole, while the
// startup questions' watch lasts and the agent's screen is not its prompt
// (startupLine): a frame not finished or cut, or a screen its prompt's
// shape does not match.
const StartupNotAtPromptWords = "the agent is not at its prompt yet: nothing was typed"

// startupRefusal is a line refused whole during the startup questions'
// watch with words of its own (startupLine): a kind of ErrTrustQuestion, so
// that whatever waits for a startup question to be dealt with (a crew's
// prompt, a decision's answer) waits for it as for one, and what tells a
// person why says these words (NotSentWords).
type startupRefusal struct{ words string }

func (e *startupRefusal) Error() string { return e.words }

// Is makes a startup refusal a kind of ErrTrustQuestion.
func (e *startupRefusal) Is(target error) bool { return target == ErrTrustQuestion }

var (
	// ErrStartupChoice is the refusal with StartupChoiceWords.
	ErrStartupChoice error = &startupRefusal{StartupChoiceWords}
	// ErrStartupNotAtPrompt is the refusal with StartupNotAtPromptWords.
	ErrStartupNotAtPrompt error = &startupRefusal{StartupNotAtPromptWords}
)

// NotSentWords returns the words a person is told for a line refused with
// err, nothing of it typed (the not_sent kind): a startup question or a
// startup screen (ErrTrustQuestion and its kinds), a question asked
// during the work (ErrQuestion), or a screen that is not the agent's
// prompt (ErrNotAtPrompt); false for any other error.
func NotSentWords(err error) (string, bool) {
	var r *startupRefusal
	switch {
	case errors.As(err, &r):
		return r.words, true
	case errors.Is(err, ErrNotAtPrompt):
		return ErrNotAtPrompt.Error(), true
	case errors.Is(err, ErrTrustQuestion):
		return TrustQuestionWords, true
	case errors.Is(err, ErrQuestion):
		return QuestionWords, true
	}
	return "", false
}

// QuestionWords say why a person's typed text is refused while a question
// the agent asks during its work shows (source "question"): its letters
// would reach the dialog's keys (Codex's command approval takes y, p and
// Esc) and its Enter would pick what the dialog highlights (Yes, proceed).
const QuestionWords = "the agent asks a question on its screen: answer with the question's choices, or in its terminal"

// ErrQuestion is Submit's refusal of a person's text while a question asked
// during the work shows.
var ErrQuestion = errors.New(QuestionWords)

// ErrBadSubmit is a submit past its bounds (proto.Submit.Valid): refused
// with bad_frame, the request named when its id is within its own.
var ErrBadSubmit = errors.New("submit: text past 4096 bytes, or a request id past 32 bytes of printable ASCII")

// HeldWords say why the session needs input while its turn is held for a
// submission's text typed without its Enter, whatever kept the Enter out
// (its link no longer opening the session, a reply's question come in its
// pause, a screen that is not the agent's prompt: holdTyped, source
// SourceSubmit): the text waits in the program's input, and the next
// submission waits for a person to type into the terminal.
const HeldWords = "A line was typed and not entered: type in the terminal to continue"

// EditHeldWords are HeldWords for the hold that follows a line typed after
// text that stood in the agent's prompt box (holdEdit): only a person's
// Enter to the agent's prompt ends it.
const EditHeldWords = "A line was typed after text in the prompt box and not entered: edit it in the terminal and press Enter"

// heldWordsLocked is the words of the hold of the session's turn standing
// or about to (HeldWords, EditHeldWords). The caller holds s.mu.
func (s *Local) heldWordsLocked() string {
	if s.holdEdit {
		return EditHeldWords
	}
	return HeldWords
}

// Submission is a line to submit (Local.Submit).
type Submission struct {
	// Text is the line. Submit makes each line break, carriage return and
	// tab a space and drops the other control characters, so that the text
	// can neither end the paste early nor press a key of its own. Empty, only
	// the Enter is written.
	Text string
	// By is the controller who sends it, from a reply box; nil for what
	// Conductor types itself, recorded as ByName (cleaned as a display name).
	By     *Subscription
	ByName string
	// From is the connection whose request this is when By is not set (a
	// run's chat sent to another member's agent, recorded as ByName): its
	// link's revoke or expiry withdraws the submission as By's does
	// (revoked). Nil for what Conductor types on its own.
	From *Subscription
	// UnlessWaiting writes nothing while the session waits on a prompt: for
	// what must never answer one (handoffs, broadcasts).
	UnlessWaiting bool
	// UnlessHeld writes nothing while the session's turn is held for a
	// person after a line typed and not entered (TurnHeld, holdTyped), and
	// returns a zero result at once, as UnlessWaiting does for a prompt:
	// looked at as Submit begins, and while it waits for the turn, given up
	// as such a hold begins (Holding). For a line a person sent to see it
	// typed or told why not now (the run's message bar), never for one that
	// waits for the hold to end on purpose (a handoff). A wait for a turn
	// some other line holds goes on as any.
	UnlessHeld bool
	// Confirm presses Enter once more when the session's agent reports
	// taking a prompt (Options.ConfirmSubmit) and has not done so within
	// ConfirmWait: a role prompt typed while the program was still starting
	// can sit in its input box. Never for a reply.
	Confirm bool
	// BeforeEnter, when set, runs just before the Enter is written, outside
	// the session's lock: the run engine stamps a member prompted there, so
	// that a done reported before the Enter never counts for the prompt.
	BeforeEnter func()
	// Finished, when set, is told how a submission accepted while its
	// program took it slowly (ErrSubmitPending) ended, once it has: its
	// result (Entered, or typed without its Enter) and the error that
	// ended it, if any.
	Finished func(SubmitResult, error)
	// Turn, when set, is told of the agent's turn the line went into, in a
	// chat: its start (ended false) and its end (ended true, kind KindDone
	// or KindInterrupted), each once, outside the session's lock. The turn
	// is the one after those under way when the line was written, or the
	// one under way when the agent named the line it took; a turn that
	// began before the line was written is another's, and is not told. A
	// line never written (withdrawn, the session ended) is told nothing,
	// nor is one whose session ends before its turn does.
	Turn func(ended bool, kind string)
	// Question, when set, makes the line a reply to the question of that id
	// (Attention.ID, as the person was shown it): it is typed only while
	// that question is the one shown, nobody is answering it and nobody
	// answered it in the terminal, looked at as the submission begins and
	// again, together with claiming the question, as the writer takes its
	// text (its Enter, for a line with no text); ErrQuestionAnswered
	// otherwise, nothing written. Its Enter resolves the question; a line
	// typed whose Enter is not written lets the claim go (ErrLineStranded,
	// the turn held). A line naming no question answers nothing.
	Question string
	// ReqID is the request id of the reply the line is (proto.Answer.ReqID),
	// kept with the question's result when the line answers it.
	ReqID string
	// Withdrawn, when set, is closed once whoever sent the submission no
	// longer stands (an extension's Host whose try was given up): as a
	// revoked link does for By or From, it withdraws the submission
	// (a kind of ErrRevoked) while it waits for the session's turn and
	// until its text's write begins, looked at as the writer takes the
	// text; once the text is typed, its Enter is left out and the
	// session's turn is held for a person (holdTyped), a reply's claim let
	// go as the hold shows. A closed channel is seen at once: nothing
	// waits for it to be passed on.
	Withdrawn <-chan struct{}
	// WithdrawnByKeys says Withdrawn is closed by a person's keys at the
	// program's text (PersonTyped: a launch's first message): withdrawn
	// once its text is typed, its Enter is left out and the session's turn
	// is not held (holdTyped), since the person at the keyboard has the
	// text in front of them and their own keys already went after it; the
	// session shows what the agent reports.
	WithdrawnByKeys bool
	// Hold, when set, is the sender's credential held while each of the
	// submission's writes is under way (writeWait.hold): a decision link's,
	// so the write of its text and of its Enter is begun only while the
	// link stands, checked as the writer takes each and again at each
	// write's commit boundary, and held until that write has returned (its
	// link's end waits for it, up to its bound). A nil Held with no error lets
	// the write begin with nothing to hold.
	// Hold must not call the session and must not wait.
	Hold func() (Held, error)
	// Decision, when set, names the durable decision whose answer the line
	// is ("dr-<n>"; the run engine's application alone sets it): with
	// Question, it may answer the question that mirrors that decision
	// (Local.TryAskDecision), which refuses every other reply; with
	// UnlessWaiting, it waits only for a question no decision mirrors, so
	// that one decision's answer is typed past another decision's
	// question, and a question that mirrors a decision coming during its
	// pause does not hold its Enter back.
	Decision string
	// OnlyAtPrompt types the line, and presses its Enter, only into the
	// agent's prompt: each looked at as the writer takes it, on the screen
	// as it is then (atPrompt). Its text refused, nothing is written
	// (ErrNotAtPrompt); its Enter refused, it is left out, as for a prompt
	// come in the pause. A Brakeman turn's line (#714). In a session whose
	// agent has a prompt shape every line that names no question is typed
	// so, set or not (promptOnly).
	OnlyAtPrompt bool
	// PromptHoldsText, with OnlyAtPrompt, writes the line's Enter only
	// while the screen is the agent's prompt holding the line's own text
	// (atPromptHolding), waited for up to Options.EchoWait after the pause
	// and judged again as the writer takes the Enter: a prompt shape
	// judges the prompt as it is at rest, and some text in its input row
	// reads otherwise. Else the Enter is left out (SubmitResult.NotAtPrompt).
	// A launch's first message.
	PromptHoldsText bool
	// EmptyBox types the line only into the agent's prompt box empty: while
	// the box visibly begins with what was typed into it (boxRefusal,
	// inputbox.go), it is refused (ErrBoxHoldsText, or
	// ErrBoxHoldsEditedText for text edited with keys the session does not
	// follow), nothing written, looked at before the text and again as the
	// writer takes it. An agent with no prompt shape is never held.
	// A crew member's prompt and a Brakeman turn's line (#1142).
	EmptyBox bool
	// Row makes the line a crew's short one (promptrow.go), for a session
	// that takes one (TakesRow): not typed into a box that holds what a
	// person typed (ErrBoxHoldsText), and entered only where the agent's
	// prompt shows it and nothing else. One that cannot be entered yet comes
	// back typed and not entered, with no error and no hold of the turn, to
	// be submitted again.
	Row bool
	// Pressed says that an earlier try wrote the Row line's Enter
	// (SubmitResult.Unconfirmed): its text is never typed again. Standing
	// alone in the prompt it is entered again; gone from it, the agent took it
	// (Entered, nothing written).
	Pressed bool
	// Expand asks that a chat send the line without the as-written mark,
	// for the agent's own program to expand (docs/plans/chat-or-terminal.md,
	// I19): a submit's expand, as its socket got it (internal/api/ws_viewer.go,
	// internal/hostagent/peer.go). The session honours it only where By is
	// the operator's own chat connection (operatorChatLocked), the line
	// names no question and no decision and relays nobody, and the driver
	// has a mark; everywhere else, and on a terminal session, the line is
	// refused (ErrNoExpand), nothing written. Read in submitProtocol and,
	// for the terminal's refusal, in Submit (expand_walk_test.go).
	Expand bool
	// RunDelivered says the line is one a crew's run delivers to its member
	// as part of the run's own working: the member's prompt, a task's line,
	// a handoff from another member or a managed run's message, a
	// decision's answer and what goes with it, the reminder, and the
	// operator's line from the run's message bar (a route only the admin
	// principal reaches). Only the call sites for those lines set it
	// (internal/crew, the broadcast route in internal/api), never from the line's
	// text, a display name or anything a request's body holds, and never
	// for a run of Brakeman's class. Such a line can carry words that are
	// neither the operator's nor the crew's author's (another member's
	// agent wrote a handoff, a person who may answer the run's decisions
	// wrote an answer); so, in a chat, a skill call in a turn of such lines
	// is put to the operator, by the skill's name, where a turn with any
	// other line not the operator's own refuses it without a question
	// (skillRefusedLocked). It counts only with no sender (By nil) and
	// relaying nobody (From nil), on a session that is a member of a run
	// that is not Brakeman's (runMemberLocked); everywhere else the line
	// counts as any other line not the operator's own.
	RunDelivered bool
	// ByPerson says ByName is the display name of the person whose words
	// the line carries (the run's message bar's sender, a decision's
	// answerer), not a label of Conductor's own ("crew", "launch"): the
	// chat's prompt entry says so (TranscriptEntry.ByPerson), and the page
	// signs the line "<name>, through Conductor" by it, never by the name.
	// Only the call sites whose name is a person's set it; it says nothing
	// of who may answer anything.
	ByPerson bool
	// Entry, when set, is called once with the seq of the transcript entry
	// the line made, in the step that makes the entry and queues the line,
	// before the entry's frame goes to any viewer (submitProtocol, under
	// the session's lock): a socket tells its sender which entry its line
	// made (proto.SubmitEntry), so the word comes before the entry on the
	// sender's connection. Never in a terminal, which makes no entry, nor
	// for a line refused or not queued. Only the sockets that read a
	// submit asking wantEntry set it. Entry must not call the session and
	// must not wait: it only queues a frame (Local.Send).
	Entry func(seq uint64)
}

// promptOnly reports whether sub is typed only at the agent's prompt: its
// text as the writer takes it, and its Enter as the writer takes that,
// each where the screen read whole is the agent's prompt (atPrompt; the
// Enter atPromptForEnter), nothing written anywhere else. That is a line
// marked so (OnlyAtPrompt), and, in a session whose agent has a prompt
// shape (Options.PromptShape), for the whole of the session, every line
// that names no question (a person's line, a link's, a crew's message, a
// handoff, a broadcast, a decision's line) and every reply to a question
// the session does not read off the screen (questionOnScreen: the agent's
// own question, a decision's, a report of the agent's), which the agent
// takes at its prompt. A reply to a question read off the screen is
// judged by its question; a session whose agent has no prompt shape types
// its other lines as it always did.
func (s *Local) promptOnly(sub Submission) bool {
	if sub.OnlyAtPrompt {
		return true
	}
	if s.opts.PromptShape == nil {
		return false
	}
	return sub.Question == "" || !s.questionOnScreen(sub.Question)
}

// questionOnScreen reports whether the question of id is one the session
// shows now as read off the screen: a startup question (SourceTrust) or a
// question asked during the work (SourceQuestion).
func (s *Local) questionOnScreen(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	att := s.info.Attention
	return att.ID == id && (att.Source == SourceTrust || att.Source == SourceQuestion)
}

// ErrSubmitPending says a submission's text was being taken when its time
// ran out: the program has not read it all yet. The submission is accepted:
// it is finished as the program reads (its Enter, as it would have been),
// holding the session's turn until then, and it is never typed again. Its
// word comes once it is finished (Submission.Finished): never before.
var ErrSubmitPending = errors.New("session: the program is taking its input slowly; the line is entered once it has")

// LineStrandedWords say why a reply's line answered nothing: its text was
// typed and its Enter not written (a question came in its pause, or its
// link went), and the session's turn is held until a person types in the
// terminal (holdTyped).
const LineStrandedWords = "the line was typed and not entered: type in the terminal to continue"

// ErrLineStranded is a reply's word when its line was typed and its Enter
// not written: its claim let go, the question held over by the hold of the
// turn (Submit).
var ErrLineStranded = errors.New(LineStrandedWords)

// LineEditWords are LineStrandedWords for a line typed after text that
// stood in the agent's prompt box (SubmitResult.TextBefore).
const LineEditWords = "the line was typed after text in the prompt box and not entered: edit it in the terminal and press Enter"

// errLineStrandedEdit is ErrLineStranded for a line typed after text that
// stood in the agent's prompt box, in its words (LineEditWords): a kind of
// ErrLineStranded.
var errLineStrandedEdit error = lineStrandedEdit{}

type lineStrandedEdit struct{}

func (lineStrandedEdit) Error() string        { return LineEditWords }
func (lineStrandedEdit) Is(target error) bool { return target == ErrLineStranded }

// strandedWords is the words a sender is told of err, a kind of
// ErrLineStranded: LineEditWords for a line typed after text in the box,
// else LineStrandedWords.
func strandedWords(err error) string {
	if errors.Is(err, errLineStrandedEdit) {
		return LineEditWords
	}
	return LineStrandedWords
}

// AnswerWord is the word a reply's line gets once finished (a transport's
// Submission.Finished): err when it ended with one, nil when it was
// entered, ErrLineStranded when its text was typed and its Enter not.
func AnswerWord(res SubmitResult, err error) error {
	switch {
	case err != nil:
		return err
	case res.Entered:
		return nil
	}
	return ErrLineStranded
}

// submitState is what a submission carries from its text to its Enter.
// aside is the id of the agent's own question set aside as the submission
// began (own): shown again at its turn's done before the Enter, it is no
// prompt that leaves the Enter out (comesAfter). claim is the token of the
// claim a reply's text or Enter made on its question (Submission.Question)
// as the writer took it (claimQuestion), 0 for none: the reply resolves
// the question once its Enter is written (resolve), or lets the claim go
// when its line is stranded (release).
type submitState struct {
	promptSince *time.Time
	byName      string
	typedAt     time.Time
	wait        writeWait
	aside       string
	claim       *atomic.Uint64
	// decision is the decision the line answers (Submission.Decision).
	decision string
	// echo, for a line typed only into an empty box (Submission.EmptyBox),
	// is the box's input region as its text's guard passed, just before
	// the text was written (boxEcho): a frame that still reads so shows
	// nothing of this write.
	echo *boxEcho
	// standing says a Row line stood in the prompt already, typed by an
	// earlier try: this one writes its Enter alone.
	standing bool
}

// claimed reports whether the submission holds a claim on its question.
func (st submitState) claimed() bool { return st.claim != nil && st.claim.Load() != 0 }

// settle gives up the claim the submission holds, resolved or not, as it
// ends (claimSettled): a claim it resolved is gone already, and one it
// handed on (strand) is no longer its own.
func (st submitState) settle(s *Local, sub Submission) {
	if st.claim != nil {
		s.claimSettled(sub.Question, st.claim.Swap(0))
	}
}

// strand is the submission's line typed and its Enter not written for
// good: its claim is taken from it and kept as the stranded line's
// (strandedClaim, with holdPending), to be let go as the hold of the turn
// shows in the question's place (holdTyped, in one step with it: let go
// before, a reply could claim the question and write its keys after the
// text) or as keys typed in the terminal deal with the text before the
// hold (rawKeys, endHoldTyped), so that the question, held over, can be
// answered again once a person's keys show it. res and err are how the
// line ended; it reports whether the line is stranded (the hold follows),
// and ErrLineStranded is the word for one that ended with no error.
func (st submitState) strand(s *Local, sub Submission, res SubmitResult, err error) (bool, error) {
	if !res.Typed || res.Entered && !res.TextBefore || sub.Row {
		// Not typed, or entered; but a line whose confirming Enter was left
		// out for text that stood before it in the box is held as one whose
		// first Enter was. A Row line is submitted again instead.
		return false, err
	}
	// A line typed only at the agent's prompt whose Enter the screen
	// refused (SubmitResult.NotAtPrompt; a first message, PromptHoldsText,
	// is its caller's to tell) leaves its text in the agent's input: the
	// turn is held as for any text typed without its Enter, so that no
	// later line joins it.
	stranded := errors.Is(err, ErrRevoked) || err == nil && (st.claimed() || res.NotAtPrompt && !sub.PromptHoldsText)
	if !stranded || sub.WithdrawnByKeys && errors.Is(err, errWithdrawn) {
		// Not stranded; or withdrawn by a person's keys, who deal with the
		// text themselves: no hold.
		return false, err
	}
	var claim questionClaim
	if st.claim != nil {
		if token := st.claim.Swap(0); token != 0 {
			claim = questionClaim{id: sub.Question, token: token}
		}
	}
	s.mu.Lock()
	s.strandedClaim, s.holdPending = claim, true
	// A line typed after text that stood in the box: the person edits it,
	// and only their Enter ends the hold (endHoldTyped).
	s.holdEdit = res.TextBefore
	// No claimant resolves it now: its Enter is not written for good.
	delete(s.claiming, claim.token)
	s.mu.Unlock()
	if err == nil {
		err = ErrLineStranded
		if res.TextBefore {
			err = errLineStrandedEdit
		}
	}
	return true, err
}

// comesAfter reports whether att is a prompt come since the submission
// began, which its Enter must not answer: needs_input, stamped otherwise
// than the attention it began with, and not the agent's own question it
// began with set aside (aside), shown again by its turn's done (a line
// typed while the agent worked, its Enter after the done): that Enter is
// written all the same, so that no text is left typed without it. A
// line naming no question answers nothing, and begins the next turn, whose
// work removes the question; a reply naming it claims and resolves it.
func (st submitState) comesAfter(att Attention) bool {
	if st.decision != "" && att.Decision != "" {
		// A decision's line is not held back by a question that mirrors a
		// decision (Submission.Decision).
		return false
	}
	return att.State == AttentionNeedsInput && att.Since != st.promptSince && !(st.aside != "" && att.ID == st.aside)
}

// SubmitResult says how far a submission went.
type SubmitResult struct {
	// Typed is set once the text was written, or its write begun: with an
	// error, the text may land when the program reads again (see
	// Local.Submit).
	Typed bool
	// Entered is set once its Enter was written. Typed without Entered: a
	// prompt appeared during the pause, and the text waits in the program's
	// input without its Enter; nothing is ever written again for it.
	Entered bool
	// Reentered is set when a second Enter was written (Confirm).
	Reentered bool
	// Unconfirmed is set, with Reentered, when the agent did not report
	// taking the line (Options.ConfirmSubmit) within ConfirmWait after the
	// second Enter either: nothing more is written for it, and whoever
	// typed it says so. For a Row line it is set without Entered: its Enter
	// was written, and nothing says yet that the agent took it.
	Unconfirmed bool
	// NotAtPrompt is set when the screen was not the agent's prompt for a
	// line typed only there (promptOnly) and no question came: with Typed
	// and not Entered, its Enter was left out (the prompt did not show, or
	// did not hold the text: Submission.PromptHoldsText), the text sitting
	// in the agent's input, not sent, the turn held for a person
	// (ErrLineStranded) but for a first message; with nothing typed, a line
	// with UnlessWaiting was held back.
	NotAtPrompt bool
	// TextBefore is set, with NotAtPrompt, when the Enter of a line typed
	// only into an empty prompt box (Submission.EmptyBox) was left out
	// because the box showed the line's text with something before it
	// (boxTextBefore): the line sits after that text, not sent.
	TextBefore bool
	// InTurn is set when, with UnlessWaiting, nothing was queued on a chat
	// because its turn is under way or lines wait before it, no question
	// showing: the skip's reason is the turn (NotSentInTurn), not a prompt.
	InTurn bool
	// Written is set, with ErrMoving, on a chat's message that a move
	// found already written to the agent and not yet acknowledged (the
	// move's leaving the chat finishes it, as every message it finds, with
	// ErrMoving): the agent may have it. Only a viewer's submit word reads
	// it (SubmitWord: the code unconfirmed); every other caller hears
	// ErrMoving, as from any move.
	Written bool
	// landed, when set, is the Enter's write begun and not finished when
	// its time ran out: the program has not taken it yet, and it gives the
	// write's result once it has (landEnter).
	landed <-chan error
	// read says that Enter has its reading still to pass as the last thing
	// before the write (a line typed only at the agent's prompt): it is
	// entered, and the startup watch ends, only once the write is made, and
	// the session's turn is kept until then (finishLanding).
	read bool
}

// Submit types sub.Text and presses Enter, as two writes Options.SubmitPause
// apart, one submission at a time per session. It holds no lock of the
// session across the pause, and a person's keystrokes are not held back
// meanwhile.
//
//   - With UnlessWaiting it writes nothing while the session waits on a
//     prompt, and returns a zero result.
//   - The Enter answers the prompt that was showing when Submit began, as
//     typing does; a prompt raised during the pause (one with a new Since) is
//     never answered: the Enter is left out. In a session with a trust
//     watcher the pause ends only once the watcher has looked at what was
//     drawn since the text (awaitLook), so a trust question drawn during the
//     pause holds the Enter back too; with a watcher for the questions asked
//     during the work, once it has looked at everything drawn so far.
//   - A submission is refused while a question the session holds shows,
//     a person's and Conductor's own alike (with UnlessWaiting it writes
//     nothing and returns a zero result, as for any prompt):
//     ErrTrustQuestion for a trust or startup question, ErrQuestion for
//     one asked during the work. A session with a watcher for the latter
//     looks at its screen first, so that a dialog drawn and not yet seen
//     quiet counts.
//   - In a session whose agent has a prompt shape, a line that names no
//     question is typed only at the agent's prompt, for the whole of the
//     session (promptOnly): its text where the screen, read whole as the
//     writer takes it, is that prompt, and its Enter where it is the
//     prompt or the prompt holding the line's text. Elsewhere nothing of
//     it is written (ErrNotAtPrompt; with UnlessWaiting a zero result),
//     and an Enter refused after the text is left out.
//   - It records one input entry: always, with the text, for what Conductor
//     types; for a controller's reply, the question it answered, when it
//     answered one.
//   - ctx ends the wait for the session's turn, the pause and each write;
//     a write also waits at most Options.InputWait for the program to take
//     it (ErrInputStalled), so a program that stops reading holds the
//     session's turn no longer than that, unless its text's write has
//     begun: then the submission is accepted and finished as the program
//     reads (ErrSubmitPending, Typed set), holding the turn till then; so
//     is one whose text is typed and whose Enter had no turn in time. An
//     Enter whose write began counts as entered, with no error: it lands
//     when the program reads, and Confirm presses nothing more for it.
//     BeforeEnter runs as the writer takes the Enter.
//
// Errors: ErrReadOnly for a view-role By, ErrTextTooLong for a text over
// MaxSubmitText bytes once cleaned, ErrSessionEnded, ctx's error,
// ErrInputStalled, ErrSubmitPending (accepted), ErrTooManyRequests, the
// process's write error, or why the session ended By (or From) for its
// link (ErrRevoked, ErrExpired), or its credential no longer stands, or
// its sender was withdrawn (Submission.Withdrawn, a kind of ErrRevoked),
// before its Enter was written. Before the text is typed, nothing of it
// is written. Once it is typed (or its write begun), its Enter is not
// written either, and the text cannot be taken back out of the program:
// the session's turn stays held (holdTyped), so that no other line is
// typed after the text and entered with it, until a person types into the
// terminal, who deals with the text, or the session ends. A submission
// whose sender only went (a reply box closes its connection once it has
// sent; one that failed or was too slow) or whose time ran out is
// finished as above.
func (s *Local) Submit(ctx context.Context, sub Submission) (SubmitResult, error) {
	var res SubmitResult
	if sub.By != nil && sub.By.Role != RoleControl {
		return res, ErrReadOnly
	}
	if s.Moving() {
		// Between ways (move.go): nothing takes it until the move ends.
		return res, ErrMoving
	}
	if p := s.way.Load(); p != nil {
		// A session in the protocol way: its own queue (protocol.go).
		return s.submitProtocol(p, sub)
	}
	if sub.Expand {
		// A terminal expands every line itself: a line that asks for it
		// was sent for a chat, and is refused, nothing typed (I19).
		return res, ErrNoExpand
	}
	text := SubmitLine(sub.Text)
	if len(text) > MaxSubmitText {
		return res, ErrTextTooLong
	}
	// A controller's submission goes on when the controller goes (a reply
	// box closes its connection once it has sent, and one that fails or is
	// too slow is no different), but not once the session has ended the
	// controller for its link (revoked or expired): until its Enter is
	// written, it waits with that in view. Once its text is typed, the
	// session's turn is held for a person instead of its Enter (holdTyped).
	from := sub.By
	if from == nil {
		from = sub.From
	}
	var fromEnded <-chan struct{}
	if from != nil {
		fromEnded = from.done
	}
	// A line that does not wait on a person's hold (UnlessHeld): refused
	// while one stands, and given up as one begins while it waits.
	var holding <-chan struct{}
	if sub.UnlessHeld {
		if s.TurnHeld() {
			return res, nil
		}
		holding = s.Holding()
	}
	if err := s.awaitTurn(ctx, from, fromEnded, sub.Withdrawn, holding); errors.Is(err, errHeldTurn) {
		return res, nil
	} else if err != nil {
		return res, err
	}
	// The turn is given back as Submit returns, unless the submission goes
	// on without its caller (ErrSubmitPending), which gives it back then.
	release := true
	defer func() {
		if release {
			s.giveTurn()
		}
	}()
	// Its link, or its sender, withdrawn while it waited for the turn (the
	// turn given back just as it was): nothing of it is written.
	if err := (writeWait{from: from, gone: sub.Withdrawn}).withdrawn(); err != nil {
		return res, err
	}

	// A dialog already drawn and not yet seen quiet takes a paste and drops
	// it (Codex routes a paste to its overlay): look at the screen before the
	// text, so that a handoff waits for the answer instead. A dialog on the
	// screen holds every submission, whatever the session shows.
	onScreen, err := s.lookAsked(ctx)
	if err != nil {
		return res, err
	}
	s.mu.Lock()
	ended := s.info.Status.Ended()
	// A move begun since Submit looked (move.go): it has its turn now, and
	// is refused here, under the lock the move begins under, before it
	// types anything into the terminal the move stops.
	moving := s.moveDone != nil || s.way.Load() != nil
	promptSince := s.info.Attention.Since
	showing := s.info.Attention.State == AttentionNeedsInput
	source := s.info.Attention.Source
	var gone error
	if sub.Question != "" {
		gone = s.waitsLocked(sub.Question, sub.Decision)
	}
	// A decision's line (Decision) waits for no question that mirrors a
	// decision: that is Conductor's record, not the program asking.
	if sub.Decision != "" && s.info.Attention.Decision != "" {
		showing = false
	}
	// The agent's own question set aside as the submission begins
	// (submitState.comesAfter): a person's line withdraws it as its text
	// is written (rawKeys); Conductor's own leaves it, and its Enter,
	// written after the done showed the question again, answers nothing.
	aside := s.asideOwn()
	turns := s.info.Turns
	s.mu.Unlock()
	if ended {
		return res, ErrSessionEnded
	}
	if sub.Row && turns && s.trust != nil {
		// A person's own Enter began its turns, and ends no watch: an agent
		// that has reported one is past its startup questions.
		s.trust.Stop()
	}
	if moving {
		return res, ErrMoving
	}
	// A reply to a question answered or gone (one before it in the
	// session's turn answered it) types nothing.
	if gone != nil {
		return res, gone
	}
	if sub.UnlessWaiting && showing {
		return res, nil
	}
	// Nothing is typed into a question the session holds, whoever types:
	// a person's reply, and Conductor's own text too (a crew's prompt, which
	// waits for the answer and is typed then).
	if showing && source == SourceTrust {
		return res, ErrTrustQuestion
	}
	if showing && source == SourceQuestion {
		return res, ErrQuestion
	}
	if onScreen {
		if sub.UnlessWaiting {
			return res, nil
		}
		return res, ErrQuestion
	}
	// A line typed only into an empty prompt box is held while the box
	// shows tracked input (boxShowsTracked), a box no prompt shape takes
	// among them (a digit in it): a veto alone, which changes nothing, so
	// every check after it runs as it would without it.
	if sub.EmptyBox {
		if _, occupied := s.promptReading(); occupied {
			return res, ErrBoxHoldsText
		}
	}
	// While the startup questions' watch lasts, the line is typed only at
	// the agent's prompt: never into a startup question the screen still
	// shows, answered or not, nor into what may be one (startupLine).
	if err := s.startupLine(sub.OnlyAtPrompt); err != nil {
		if sub.UnlessWaiting {
			return res, nil
		}
		return res, err
	}
	// A line typed only into an empty prompt box is never typed after text
	// already in it (boxRefusal).
	if sub.EmptyBox {
		if err := s.boxRefusal(); err != nil {
			return res, err
		}
	}
	st := submitState{
		promptSince: promptSince,
		byName:      CleanName(sub.ByName),
		typedAt:     time.Now(),
		// Each write waits Options.InputWait at most, is refused at once
		// while the program is known not to read, and is withdrawn when
		// the session ends its controller (not when the controller only
		// goes): its text, and its Enter once the text is typed.
		wait:     writeWait{wait: s.opts.InputWait, stall: s.opts.InputWait, from: from, gone: sub.Withdrawn, hold: sub.Hold, line: true},
		aside:    aside,
		claim:    new(atomic.Uint64),
		decision: sub.Decision,
	}
	if sub.EmptyBox && s.opts.PromptShape != nil {
		st.echo = new(boxEcho)
	}
	if sub.Question != "" && !s.promptOnly(sub) {
		// A reply to a question read off the screen: its text and its Enter
		// go to that dialog, not the agent's prompt box (inputBox).
		st.wait.toDialog = func() bool { return true }
	}
	if sub.Row {
		// Nobody waits on it but the run: its writes have no time of their own.
		st.wait.wait, st.wait.stall = 0, 0
	}
	// A claim the line made and did not resolve is given up as it ends
	// (claimSettled): here, or by the goroutine it is handed to.
	handed := false
	defer func() {
		if !handed {
			st.settle(s, sub)
		}
	}()
	if sub.Row && s.rowShows(text) {
		// Typed by an earlier try, and standing there alone: its Enter is left.
		res.Typed, st.standing = true, true
	} else if sub.Row && sub.Pressed {
		res.Entered = s.rowGone(text)
		return res, nil
	} else if text != "" {
		data := text
		if s.paste.on() {
			data = pasteStart + text + pasteEnd
		}
		// Looked at again as the writer takes the text: a question come
		// meanwhile, or a dialog drawn, holds it as one seen before does;
		// a reply's question is noted answered as it is written.
		textWait := st.wait
		textWait.guard = s.textGuard(sub, st)
		textWait.before = func() {
			keys, _, _ := s.keysWritten([]byte(data))
			if sub.Question == "" {
				// A line naming no question answers nothing: a person's
				// withdraws the agent's own question set aside (rawKeys).
				// A startup question the screen shows as the text is
				// written keeps a pending hold (startupMayShow); the guard
				// holds the text back while one shows (textGuard).
				s.rawKeys([]byte(data), keys, nil, s.startupMayShow(), false, sub.By != nil)
				if sub.By != nil || sub.From != nil {
					// A person's line at the program's text (PersonTyped).
					s.notePersonTyped()
					s.firstMessageKeys()
				}
			}
		}
		// Any submission's text written: a crew member's move to its chat
		// is refused from now on (MoveFresh). Set as the write is asked,
		// before the writer's guards: a line refused there counts too, the
		// safer mistake.
		s.submitted.Store(true)
		landed, err := s.writeProc(ctx, []byte(data), textWait)
		if errors.Is(err, errWaiting) {
			return res, nil
		}
		if errors.Is(err, errWaitingScreen) {
			res.NotAtPrompt = true
			return res, nil
		}
		if err != nil {
			if landed == nil || errors.Is(err, ErrSessionEnded) || s.isEnded() {
				return res, err
			}
			// Begun, the text lands when the program reads, and the
			// submission is finished then as it would have been, holding
			// the session's turn: no later submission's text joins it, and
			// it is never typed again. Its caller is answered now: the
			// session's end of its controller for its link, the turn held
			// for a person once the text lands (finishSubmission); else
			// accepted.
			res.Typed = true
			release = false
			handed = true
			go s.finishSubmission(landed, sub, text, st)
			if errors.Is(err, ErrRevoked) {
				return res, err
			}
			return res, ErrSubmitPending
		}
		res.Typed = true
		s.typedEntry(sub, text, st)
	}
	res, err = s.enter(ctx, sub, res, st)
	if err == nil && res.landed != nil && res.read {
		// Its Enter's write began, its reading still to pass, and its time
		// ran out: accepted, the turn kept until the Enter is written or
		// refused (finishLanding), and only then judged: stranded (its
		// sender withdrawn, a reply's claim, a screen that refused it) only
		// once its Enter is known not written.
		release = false
		handed = true
		go s.finishLanding(sub, res, st)
		res.landed, res.read = nil, false
		return res, ErrSubmitPending
	}
	err = st.withdrawnTyped(res, err)
	if stranded, why := st.strand(s, sub, res, err); stranded {
		// Its text is typed and its Enter not written for good (its link no
		// longer opens the session; a reply's, a question come in its
		// pause): the turn held for a person (holdTyped), who deals with
		// the text, its claim let go as the hold shows.
		release = false
		go func() {
			defer s.giveTurn()
			s.holdTyped()
		}()
		return res, why
	}
	if err == nil && res.landed != nil {
		// Its Enter's write began and its time ran out: accepted, entered
		// as the program reads, the question its claim holds resolved and
		// its word given then (finishEntered), never before the last byte
		// lands. The turn is given back: the Enter is in the writer's
		// hands ahead of whatever comes next.
		handed = true
		go s.finishEntered(sub, res, st)
		res.landed = nil
		return res, ErrSubmitPending
	}
	if sub.Row && errors.Is(err, errEnterLater) {
		return res, nil
	}
	if res.Typed && !res.Entered && (errors.Is(err, errEnterLater) || errors.Is(err, context.DeadlineExceeded)) {
		// Its text is typed and its time ran out before its Enter (in its
		// pause, its look, or another's write the program does not take
		// ahead of it): accepted, and the rest of the line finished as
		// the program reads, holding the turn till then, so no other line
		// joins its text.
		release = false
		handed = true
		go s.finishEnter(sub, res, st)
		return res, ErrSubmitPending
	}
	return res, err
}

// giveTurn gives the session's turn back, and makes a move noted while
// the turn was taken (move.go) once the session is at rest: a turn held
// for a person, or a line's Enter under way, gives it back after the
// attention change that would have made it. The turn given back is an
// event of the watch of the program's word back to rest (watchRestLocked).
func (s *Local) giveTurn() {
	<-s.submitting
	s.mu.Lock()
	s.watchRestLocked()
	s.mu.Unlock()
	s.tryNoted()
}

// maxTurnWaiters bounds the submissions that wait for the session's turn
// together, every caller's: one more is refused (ErrTooManyRequests). A
// turn held for a typed text (holdTyped) waits on a person, and what waits
// meanwhile, a connection's that has gone among it, stays bounded.
const maxTurnWaiters = 64

// awaitTurn takes the session's turn (submitting) for a submission of from
// (nil for Conductor's own), waiting until ctx ends, the session ends, the
// session ends from for its link (revoked) or gone closes (errWithdrawn,
// Submission.Withdrawn): their errors then; or until held closes
// (errHeldTurn: the turn held for a person, Holding; nil waits on no
// hold). ErrTooManyRequests when maxTurnWaiters wait already.
func (s *Local) awaitTurn(ctx context.Context, from *Subscription, fromEnded, gone, held <-chan struct{}) error {
	select {
	case s.submitting <- struct{}{}:
		return nil
	default:
	}
	if s.turnWaiters.Add(1) > maxTurnWaiters {
		s.turnWaiters.Add(-1)
		return ErrTooManyRequests
	}
	defer s.turnWaiters.Add(-1)
	for {
		select {
		case s.submitting <- struct{}{}:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		case <-s.ended:
			return ErrSessionEnded
		case <-gone:
			return errWithdrawn
		case <-held:
			return errHeldTurn
		case <-fromEnded:
			if err := revoked(from); err != nil {
				return err
			}
			fromEnded = nil
		}
	}
}

// errHeldTurn says the session's turn became held for a person while a
// submission that does not wait on such a hold (Submission.UnlessHeld)
// waited for it (awaitTurn): nothing of it is written.
var errHeldTurn = errors.New("session: the turn is held for a person")

// errEnterLater says a submission's text is typed and its Enter's write had
// no turn in time and was not made (enter): its Enter is to be pressed
// later, the turn held (finishEnter).
var errEnterLater = errors.New("session: the Enter is to be pressed later")

// finishEnter presses the Enter of a submission whose text is typed and
// whose Enter had no turn in time (errEnterLater): as long as the session
// lasts, holding its turn, with no second Enter, its caller having had its
// answer; then it gives the turn back. The checks before an Enter are made
// again, as for any.
func (s *Local) finishEnter(sub Submission, res SubmitResult, st submitState) {
	defer s.giveTurn()
	defer st.settle(s, sub)
	s.finishLine(sub, res, st)
}

// finishLine finishes a line whose text is typed, the session's turn held
// by its caller: its pause and looks again, then its Enter, with no time of
// its own and no second Enter, its caller having had its answer; and tells
// how it ended (finished). One whose link no longer opens the session by
// then has no Enter, and holds the turn for a person (holdTyped).
func (s *Local) finishLine(sub Submission, res SubmitResult, st submitState) {
	sub.Confirm = false
	st.wait.wait, st.wait.stall = 0, 0
	res, err := s.enter(context.Background(), sub, res, st)
	if errors.Is(err, errEnterLater) {
		res, err = s.pressEnterHeld(sub, res, st)
	}
	if err == nil && res.landed != nil {
		// Its Enter's write began and its time ran out: its word once the
		// Enter has landed, the turn held till then.
		res, err = s.landEnter(sub, res, st)
	}
	err = st.withdrawnTyped(res, err)
	stranded, err := st.strand(s, sub, res, err)
	s.finished(sub, res, err)
	if stranded {
		s.holdTyped()
	}
}

// withdrawnTyped is err for a submission that ended with res, err, its
// sender looked at once more when its text is typed and its Enter is not
// written, so that the turn is held for a person as for any typed text
// whose link went, rather than given to the next line, which would join
// the text. Its sender withdrawn (Submission.Withdrawn closed) makes it
// errWithdrawn whatever else ended it but the session's end or its link's
// (a sender whose context is its withdrawal ends both at once, and the
// pause or the look may see the context's end first: context.Canceled is
// no reason to give the turn back then). Its link is looked at when the
// Enter was left out with no error (a prompt come meanwhile, a dialog
// drawn on the screen): why it no longer opens the session then.
func (st submitState) withdrawnTyped(res SubmitResult, err error) error {
	if !res.Typed || res.Entered {
		return err
	}
	if st.wait.gone != nil && !errors.Is(err, ErrRevoked) && !errors.Is(err, ErrSessionEnded) {
		select {
		case <-st.wait.gone:
			return errWithdrawn
		default:
		}
	}
	if err == nil {
		if why := st.wait.withdrawn(); why != nil {
			return why
		}
	}
	return err
}

// endEditHold ends the hold for a line typed after text that stood in the
// agent's prompt box (holdEdit) as a person's keys are written: keys, as
// the key reader is sure of them, hold an Enter (sureEnter: a carriage
// return, or the kitty report of an Enter with no modifier, pressed or
// repeated; never Alt or Shift and Enter, ESC CR, a paste's line break or
// an Escape still held), and toDialog says the session reads them, as the
// writer takes them, as going to a dialog (asked or not yet, a startup
// question on the screen): those end nothing. Then the hold ends as any
// hold for typed text does (endHoldTyped).
func (s *Local) endEditHold(data []byte, keys, maybe [][]byte, toDialog bool) {
	if toDialog || !anyKey(keys, sureEnter) {
		return
	}
	s.mu.Lock()
	if !s.holdEdit {
		s.mu.Unlock()
		return
	}
	s.holdEdit = false
	if s.held == nil {
		// Before the hold was installed: none follows.
		if s.holdPending {
			s.holdPending = false
			s.releaseStrandedLocked()
		}
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	s.endHoldTyped(data, maybe)
}

// sureEnter reports whether k, a key the key reader is sure of, is a plain
// Enter: a carriage return, or the kitty keyboard protocol's report of
// Enter (13) with no modifier, a press or a repeat.
func sureEnter(k []byte) bool {
	switch string(k) {
	case "\r", "\x1b[13u", "\x1b[13;1u", "\x1b[13;1:1u", "\x1b[13;1:2u":
		return true
	}
	return false
}

// EditHeld reports whether the session's turn is held, or about to be,
// for a line typed after text that stood in the agent's prompt box, until a
// person's Enter in the terminal (holdEdit).
func (s *Local) EditHeld() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.holdEdit && (s.held != nil || s.holdPending)
}

// TurnHeld says the session's turn is held for a person after a text
// typed without its Enter (holdTyped), or is about to be: set as the
// submission ends, until a person's keys end it. That is before Submit
// returns, except for a line whose text the program was still taking when
// Submit answered (a withdrawal, a link's end, its time run out): it is
// finished as the text lands (finishSubmission), the session's turn kept
// until its hold is set, so no other line is typed meanwhile.
func (s *Local) TurnHeld() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.holdPending || s.held != nil
}

// holdTyped holds the session's turn, which its caller holds and gives
// back once it returns, after a submission whose text was typed and whose
// Enter was not written for good (its link no longer opening the session,
// a reply's question come in its pause, a screen that is not the agent's
// prompt: strand): no other
// submission (a person's reply, a crew's prompt, a handoff) is typed after
// the text, to be entered with it, until a person types into the terminal
// (input), who deals with what is left in the program's input, or the
// session ends. The session shows needs_input meanwhile, with HeldWords
// (source SourceSubmit), which the keys clear; another attention change is
// recorded and not shown, but for a question on the screen (setAttention).
func (s *Local) holdTyped() {
	if hook := s.beforeHold.Load(); hook != nil {
		(*hook)()
	}
	s.mu.Lock()
	if s.info.Status.Ended() || !s.holdPending {
		// Ended; or keys typed in the terminal dealt with the stranded
		// text before the hold was installed (rawKeys): none follows.
		s.holdPending, s.holdEdit = false, false
		s.releaseStrandedLocked()
		s.mu.Unlock()
		return
	}
	held := make(chan struct{})
	s.held = held
	s.heldOver = Attention{}
	if s.heldNext != nil {
		close(s.heldNext)
		s.heldNext = nil
	}
	// The stranded line's claim (strandedClaim, the empty claim for a line
	// naming no question) stands until the hold's words take the
	// question's place, and is let go in that step
	// (releaseStrandedLocked), so that no reply claims the question
	// meanwhile and writes its keys after the text. Keys that end the
	// hold before then (endHoldTyped) let it go themselves, the question
	// consumed when they entered the text.
	s.mu.Unlock()
	if hook := s.beforeHoldShown.Load(); hook != nil {
		(*hook)()
	}
	s.log.Info("a submission's text was typed and not entered; the next waits for keys typed in the terminal")
	s.mu.Lock()
	words := s.heldWordsLocked()
	s.mu.Unlock()
	s.setAttention(AttentionNeedsInput, words, SourceSubmit, "", nil, whileHeld)
	s.mu.Lock()
	// The hold's words refused (a question on the screen shows over the
	// hold, or keys ended the hold as it began): the claim goes now.
	s.holdPending = false
	s.releaseStrandedLocked()
	s.mu.Unlock()
	select {
	case <-held:
	case <-s.ended:
	}
	s.mu.Lock()
	if s.held == held {
		s.held = nil
		s.holdEdit = false
	}
	// Keys that ended the hold as it began, before it showed, answered
	// nothing: what it shows goes with it.
	shown := s.info.Attention.State == AttentionNeedsInput && s.info.Attention.Source == SourceSubmit
	if shown {
		s.info.Attention = Attention{State: AttentionNone, Source: SourceInput}
		s.settleLocked(s.info.Attention)
		s.signalAttention()
		s.hub.Broadcast(proto.MustControl(attentionMessage(s.attentionLocked())))
	}
	s.mu.Unlock()
	if shown {
		s.notifyChange()
	}
}

// endHoldTyped ends the hold of the session's turn for a typed text, if
// one stands, as a person's keys (data, read as maybe) are written: the
// question the hold took the place of (heldOver) shows again, with its id,
// OPEN (Ctrl+U, the held text killed: a reply to it waiting for the turn
// answers it), or consumed when the keys entered the held text or picked
// one of its choices (the program has its answer; a reply to it is refused
// until the agent moves on). A claim on it (a reply's, made before the hold
// or over it) stands: that reply resolves it. Keys that end the hold before
// its words show (holdPending) deal the same way with the question shown,
// the one the hold was to hold over, and let the stranded line's claim go.
func (s *Local) endHoldTyped(data []byte, maybe [][]byte) {
	s.mu.Lock()
	if s.holdEdit {
		// A line typed after text that stood in the box: its hold ends only
		// at a person's sure Enter to the agent's prompt, decided once the
		// keys' dialog is known (endEditHold).
		s.mu.Unlock()
		return
	}
	if s.held == nil {
		s.mu.Unlock()
		return
	}
	close(s.held)
	s.held = nil
	over := s.heldOver
	s.heldOver = Attention{}
	cur := s.info.Attention
	if s.holdPending {
		s.holdPending = false
		s.releaseStrandedLocked()
		if cur.State == AttentionNeedsInput && cur.ID != "" && cur.Source != SourceSubmit && !heldSource(cur.Source) && picksChoice(cur.Options, data, maybe) {
			s.consumeLocked(cur.ID)
		}
	}
	restore := over.ID != "" && cur.State == AttentionNeedsInput && cur.Source == SourceSubmit && !s.info.Status.Ended()
	if over.ID != "" && !restore && over.ID == s.own.ID && s.own.Decision != "" && !s.info.Status.Ended() {
		// A decision's question (TryAskDecision) waits for its decision:
		// set aside, it shows again at the next done.
		s.ownAside = true
	} else if over.ID != "" && !restore {
		// Gone with the hold (the session ended, or a question on the
		// screen took the hold's place and the agent's went meanwhile).
		reason := s.leftReasonLocked(over.ID)
		s.forgetLocked(over.ID)
		if over.ID == s.own.ID {
			// The agent's own, held over: it shows again nowhere now, so
			// the session keeps it no longer (Info.Kept), and its card in
			// the chat says it left (forgetLocked keeps the line of a
			// question the session keeps; dropOwnLocked writes it), told
			// by the notifyChange below.
			s.dropOwnLocked(reason)
		}
	}
	if restore {
		// Shown again, it is a wait a title that says the agent works may
		// settle from now (settleLocked); the agent's own question while
		// the session keeps it (own).
		over.ask = over.ID == s.own.ID
		s.info.Attention = over
		s.settleLocked(over)
		if picksChoice(over.Options, data, maybe) {
			s.consumeLocked(over.ID)
		}
		s.signalAttention()
		s.hub.Broadcast(proto.MustControl(attentionMessage(s.attentionLocked())))
	}
	s.mu.Unlock()
	// Shown again, or gone: either changes what the session shows or keeps
	// (Info.Kept), which the decision router hears of through OnChange.
	if restore || over.ID != "" {
		s.notifyChange()
	}
}

// TurnWaiters is how many submissions wait for the session's turn now
// (awaitTurn), at most maxTurnWaiters: a seam for whoever must know that
// one does before looking at what it has not written, as a test of a held
// turn does.
func (s *Local) TurnWaiters() int { return int(s.turnWaiters.Load()) }

// Held reports whether the session's turn is held for a submission's text
// typed without its Enter (holdTyped), until a person types into the
// terminal.
func (s *Local) Held() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.held != nil
}

// Holding returns a channel closed once the session's turn is held for a
// submission's text typed without its Enter (holdTyped): already closed
// while it is. Whoever waits on behalf of a connection that may have to
// type into the terminal to end the hold stops waiting then.
func (s *Local) Holding() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.held != nil {
		ch := make(chan struct{})
		close(ch)
		return ch
	}
	if s.heldNext == nil {
		s.heldNext = make(chan struct{})
	}
	return s.heldNext
}

// finished tells how a submission finished in the background ended: logged
// when it was not entered, and to its Finished.
func (s *Local) finished(sub Submission, res SubmitResult, err error) {
	if err != nil || !res.Entered {
		s.log.Info("a submission finished as its program read was typed without its Enter", "err", err)
	}
	if sub.Finished != nil {
		sub.Finished(res, err)
	}
}

// pressEnterHeld presses a submission's Enter, the session's turn held by
// its caller, as long as the session lasts: with no time of its own, and
// again a moment later while the writer's queue is full. It returns how
// that ended (not entered: the session's end, a prompt, its link).
func (s *Local) pressEnterHeld(sub Submission, res SubmitResult, st submitState) (SubmitResult, error) {
	sub.Confirm = false
	st.wait.wait, st.wait.stall = 0, 0
	for {
		got, err := s.pressEnter(context.Background(), sub, res, st)
		if errors.Is(err, errEnterLater) {
			select {
			case <-time.After(100 * time.Millisecond):
				continue
			case <-s.ended:
				return got, ErrSessionEnded
			}
		}
		return got, err
	}
}

// typedEntry records what Conductor typed itself (By unset), once its text
// is written. A line that names a question is an answer, whoever passed it
// on (a provider's Submit, a host's answer_as): its text may be a
// credential and is never recorded; its Enter's resolve records the
// answer as a reply's is, by the question's words. A decision's line (the
// run engine's application, Decision set) is recorded even when it answers
// the question that mirrors its decision: the engine wrote it, from the
// response the ledger already keeps, as it writes a crew's prompt.
func (s *Local) typedEntry(sub Submission, text string, st submitState) {
	if sub.By == nil && (sub.Question == "" || sub.Decision != "") {
		// A line Conductor typed (a crew's prompt, a broadcast), not an
		// answer to a question: Op says so (OpTyped), and the inspector
		// reads it as sent, not answered.
		s.Record(ActivityEntry{Type: ActivityInput, ByName: st.byName, Message: text, Op: OpTyped})
	}
}

// finishSubmission finishes a submission whose text was being taken when
// its caller was answered (ErrSubmitPending): once the text has landed, the
// pause and its Enter, as enter does, BeforeEnter included, with no second
// Enter, for its caller has had its answer. The Enter waits as long as the
// session lasts, with no time of its own: the submission holds the
// session's turn until then, so no other line joins its text, and gives it
// back. The session's end or a prompt come meanwhile ends it without its
// Enter, which is logged.
func (s *Local) finishSubmission(landed <-chan error, sub Submission, text string, st submitState) {
	defer s.giveTurn()
	defer st.settle(s, sub)
	select {
	case err := <-landed:
		if err != nil {
			s.finished(sub, SubmitResult{}, err)
			return
		}
	case <-s.ended:
		s.finished(sub, SubmitResult{}, ErrSessionEnded)
		return
	}
	s.typedEntry(sub, text, st)
	s.finishLine(sub, SubmitResult{Typed: true}, st)
}

// enter is the rest of a submission once its text is written (res.Typed),
// or when it has none: the pause and the look for a trust question after a
// text, then its Enter, unless a prompt came meanwhile (or, with no text,
// its controller's link no longer stands). Its sender withdrawn
// (Submission.Withdrawn) ends the pause: no Enter (errWithdrawn).
func (s *Local) enter(ctx context.Context, sub Submission, res SubmitResult, st submitState) (SubmitResult, error) {
	if res.Typed {
		t := time.NewTimer(s.opts.SubmitPause)
		select {
		case <-t.C:
		case <-st.wait.gone:
			t.Stop()
			return res, errWithdrawn
		case <-ctx.Done():
			t.Stop()
			return res, ctx.Err()
		case <-s.ended:
			t.Stop()
			return res, ErrSessionEnded
		}
	}
	// The screen watchers look before the Enter (awaitLook). A trust
	// question drawn during the pause is found only once the screen has
	// been quiet for patternQuiet: the trust watcher looks at what was drawn
	// since the text. A question asked during the work can be drawn at any
	// time, also just before the text, and an Enter that lands on it picks
	// what it highlights (Codex's "Yes, proceed"): its watcher waits for a
	// quiet screen, then looks at the screen as it is whether quiet or not
	// (a program that never stops drawing runs the wait out), so that a
	// dialog on the screen has raised the question before the Enter, text
	// or none.
	if s.asked != nil {
		if err := s.awaitLook(ctx, time.Time{}); err != nil {
			return res, err
		}
		if onScreen, err := s.lookAsked(ctx); err != nil || onScreen {
			return res, err
		}
	} else if res.Typed && s.trust != nil {
		if err := s.awaitLook(ctx, st.typedAt); err != nil {
			return res, err
		}
	}
	return s.pressEnter(ctx, sub, res, st)
}

// pressEnter writes a submission's Enter, unless the session has ended, its
// controller's link no longer stands (st.wait.from: why, its text typed or
// not) or a prompt came since the submission began; BeforeEnter runs as
// the writer takes it. An Enter whose
// write has begun counts as entered. With its text typed, an Enter whose
// write had no turn in time (its context's deadline, InputWait, a stall)
// and was not made is errEnterLater.
func (s *Local) pressEnter(ctx context.Context, sub Submission, res SubmitResult, st submitState) (SubmitResult, error) {
	if hook := s.beforeEnter.Load(); hook != nil {
		(*hook)()
	}
	wait := st.wait
	// A line typed only at the agent's prompt has its Enter written only
	// where the screen is that prompt (a Row line, where the prompt's row
	// shows it alone): the box is empty after it.
	wait.sends = sub.Row || s.opts.PromptShape != nil && s.promptOnly(sub)
	s.mu.Lock()
	ended := s.info.Status.Ended()
	att := s.info.Attention
	s.mu.Unlock()
	if ended {
		return res, ErrSessionEnded
	}
	if err := wait.withdrawn(); err != nil {
		// The session ended its controller for its link: nothing more of it
		// is written, and a text it typed holds the turn (holdTyped), a
		// prompt come meanwhile or not.
		return res, err
	}
	if st.comesAfter(att) {
		return res, nil
	}
	// As the writer takes the Enter it looks again: a prompt raised while
	// the Enter waited behind another write, or a dialog drawn on the
	// screen meanwhile, is never answered by it.
	wait.guard = s.enterGuard(st.comesAfter)
	// read is the Enter's reading of the screen for a line typed only at
	// the agent's prompt, nil for any other: asked as the writer takes the
	// Enter, after the other checks (a question or a dialog come meanwhile
	// refuses it first, as for any line), and again as the last thing
	// before the write, after the caller's BeforeEnter (wait.last).
	var read func() error
	holding := sub.OnlyAtPrompt && sub.PromptHoldsText && res.Typed
	if holding {
		// The prompt holding the line's text, as the agent draws it in
		// its own time.
		text := SubmitLine(sub.Text)
		s.awaitEcho(ctx, text)
		read = func() error {
			if !s.atPromptHolding(text) {
				return errNotHolding
			}
			return nil
		}
	} else if sub.Row {
		line := SubmitLine(sub.Text)
		if !st.standing {
			s.awaitRow(ctx, line)
		}
		read = func() error {
			if s.keyUndrawn() || !s.rowShows(line) {
				return errNotAtPromptEnter
			}
			return nil
		}
	} else if s.promptOnly(sub) {
		// The prompt, or the prompt holding the line's text
		// (atPromptForEnter). Anywhere else the Enter is left out, the
		// turn held for a person (errNotAtPromptEnter); a line that is an
		// Enter alone is refused, nothing written.
		typed := ""
		if res.Typed {
			typed = SubmitLine(sub.Text)
		}
		// A line typed only into an empty box is never entered together
		// with something that stood before it there (boxbefore.go): its
		// text waited for in the box as the agent draws it, its Enter is
		// left out where the box shows it after anything but spaces. That
		// only withholds an Enter; everything else is judged as before.
		emptyBox := sub.EmptyBox && res.Typed && st.echo != nil && len(strings.Fields(typed)) > 0
		if emptyBox {
			s.awaitBoxEcho(ctx, *st.echo)
		}
		read = func() error {
			at := false
			if emptyBox {
				// One reading of the frame for the refusal and the Enter's
				// permission.
				var before bool
				if before, at = s.enterAfterEcho(typed, *st.echo); before {
					return errTextBefore
				}
			} else {
				at = s.atPromptForEnter(typed)
			}
			switch {
			case at:
				return nil
			case res.Typed:
				return errNotAtPromptEnter
			case !sub.UnlessWaiting:
				return ErrNotAtPrompt
			}
			return errPromptCame
		}
	}
	if read != nil {
		enter := wait.guard
		wait.guard = func() error {
			if err := enter(); err != nil {
				return err
			}
			return read()
		}
	}
	if !res.Typed {
		// A line that is an Enter alone is judged, while the startup
		// questions' watch lasts, as a line's text is (startupLine), on
		// the screen as the writer takes it: never into a startup screen.
		// With UnlessWaiting it is left out, as for a prompt come.
		enter := wait.guard
		wait.guard = func() error {
			if err := s.startupLine(sub.OnlyAtPrompt); err != nil {
				if sub.UnlessWaiting {
					return errPromptCame
				}
				return err
			}
			return enter()
		}
	}
	if sub.Question != "" && !res.Typed {
		// A reply that is an Enter alone: its question still waits, and is
		// noted answered as the Enter is taken (its text did so for a line).
		enter := wait.guard
		wait.guard = func() error {
			if err := s.questionWaitsAs(sub.Question, sub.Decision); err != nil {
				return err
			}
			if err := enter(); err != nil {
				return err
			}
			if err := s.stillOnScreen(sub.Question); err != nil {
				return err
			}
			token, err := s.claimQuestionAs(sub.Question, sub.Decision)
			if err != nil {
				return err
			}
			st.claim.Store(token)
			return nil
		}
	} else if sub.Question != "" {
		// A reply's line, its text typed: its Enter is left out once the
		// screen shows another question in its question's place (a
		// startup question drawn in the pause, which the question's
		// waiting keeps from being asked).
		enter := wait.guard
		wait.guard = func() error {
			if err := enter(); err != nil {
				return err
			}
			if s.stillOnScreen(sub.Question) != nil {
				return errPromptCame
			}
			return nil
		}
	}
	// As the writer takes the Enter, never for one not written: the
	// caller's BeforeEnter, and what an Enter naming no question does to the
	// questions (rawKeys: a bell's wait withdrawn).
	// The Enter's reading made again once the caller's BeforeEnter has
	// run, the last thing before the write: refused then, the Enter is not
	// written and nothing of it is noted (wait.last).
	var late error
	wait.before = func() {
		if sub.BeforeEnter != nil {
			sub.BeforeEnter()
		}
		if read != nil {
			if late = read(); late != nil {
				return
			}
		}
		keys, _, _ := s.keysWritten([]byte{'\r'})
		if sub.Question == "" {
			// A startup question the screen shows as the Enter is written
			// keeps a pending hold (startupMayShow); the Enter's own guard
			// does not hold it back from such a dialog yet (#263).
			s.rawKeys([]byte{'\r'}, keys, nil, s.startupMayShow(), true, sub.By != nil)
		}
	}
	// The last reading, made again after the notes above, as the very last
	// thing before the write: the gap is the write call alone.
	wait.last = func() error {
		err := late
		if err == nil && read != nil {
			err = read()
		}
		if err == nil && res.Typed {
			// Written now: a numbered line the agent will show in its
			// history behind the prompt's mark is the session's own. It is
			// kept as the write is begun; a write that then fails is the
			// program gone or not reading, and a row kept for it only lets
			// a marked row with that very text, at least 24 characters of
			// the session's own words, read as the line it is.
			s.rememberEntered(SubmitLine(sub.Text))
		}
		return err
	}
	// Every check passed: the turn a done ended is behind.
	wait.made = s.nextTurn
	enterAt := time.Now().UTC()
	landed, err := s.writeProc(ctx, []byte{'\r'}, wait)
	pending := landed != nil
	if errors.Is(err, errPromptCame) {
		// Left out, as one seen before the Enter is.
		return res, nil
	}
	if errors.Is(err, errNotHolding) || errors.Is(err, errNotAtPromptEnter) || errors.Is(err, errTextBefore) {
		// Left out: the screen is not the agent's prompt (holding the
		// text), or the box shows the line after text that stood there.
		res.NotAtPrompt, res.TextBefore = true, errors.Is(err, errTextBefore)
		return res, nil
	}
	if err != nil && !pending && res.Typed && waitedOut(err) {
		return res, errEnterLater
	}
	if err != nil && (!pending || errors.Is(err, ErrSessionEnded) || s.isEnded()) {
		// Not begun, or the session ended under it: never entered.
		if pending && !errors.Is(err, ErrSessionEnded) {
			err = ErrSessionEnded
		}
		return res, err
	}
	if pending && read != nil {
		// Begun, its reading still to pass as the last thing before the
		// write: entered only once the write is made (landEnter), the
		// session's turn kept until then (finishLanding).
		s.log.Info("a submission's Enter waits for the program to take input")
		res.landed, res.read = landed, true
		return res, nil
	}
	// An Enter whose write has begun lands when the program reads again:
	// the submission is entered, and nothing more is pressed for it.
	res.Entered = true
	s.enteredLine(sub)
	if pending {
		// Begun, the Enter lands when the program reads again: the
		// question a reply's claim holds is resolved then, and the line's
		// word comes then (landEnter: through Submit's ErrSubmitPending,
		// or the held turn's finishLine), never before the last byte
		// lands.
		s.log.Info("a submission's Enter waits for the program to take input")
		res.landed = landed
		return res, nil
	}
	s.resolveLine(sub, st)
	if sub.Row {
		res.Entered = s.rowTaken(ctx, SubmitLine(sub.Text), enterAt)
		res.Unconfirmed = !res.Entered
	}
	if sub.Confirm && s.opts.ConfirmSubmit && !s.confirmed(ctx, enterAt) {
		var refused error
		res.Reentered, refused = s.enterAgain(ctx, func() error {
			ok := true
			switch {
			case sub.OnlyAtPrompt && sub.PromptHoldsText && res.Typed:
				// Pressed again only while the text still sits there.
				ok = s.atPromptHolding(SubmitLine(sub.Text))
			case s.promptOnly(sub) && res.Typed && st.echo != nil:
				// Never where the box shows an empty-box line after text
				// that stood there (boxbefore.go): that refusal is the
				// first Enter's own.
				before, at := s.enterAfterEcho(SubmitLine(sub.Text), *st.echo)
				if before {
					return errTextBefore
				}
				ok = at
			case s.promptOnly(sub) && res.Typed:
				ok = s.atPromptForEnter(SubmitLine(sub.Text))
			case s.promptOnly(sub):
				ok = s.atPrompt()
			}
			if !ok {
				return errPromptCame
			}
			return nil
		}, st.echo != nil && res.Typed)
		if errors.Is(refused, errTextBefore) {
			// Left out as a first Enter would be: the line said to stand
			// after text in the box, and the turn held for the person's edit
			// (strand, holdEdit), the first Enter's word kept.
			res.NotAtPrompt, res.TextBefore = true, true
		}
		// Pressed again, and still no word from the agent that it took
		// the line within ConfirmWait: nothing more is written, and the
		// result says so. Not for an agent the session shows in a turn
		// (working): it takes a typed line when it gets to it, and nothing
		// is waited for.
		res.Unconfirmed = res.Reentered && !s.inTurn() && !s.confirmed(ctx, enterAt)
	}
	return res, nil
}

// enteredLine is what follows a line's Enter written, or begun: the
// startup watch ends (a trust question comes before the first prompt,
// never after), and a controller's line stamps it typing.
func (s *Local) enteredLine(sub Submission) {
	if s.trust != nil {
		s.trust.Stop()
		if s.asked != nil && len(s.askedQuestions) == 0 {
			// The screen kept for the startup questions alone.
			s.asked.Stop()
		}
	}
	if sub.By != nil {
		s.stampTyping(sub.By)
	}
}

// resolveLine resolves the question a reply's line claimed (its text's
// write or its Enter: submitState.claim), by whoever sent it, once its
// Enter has landed; nothing for a line naming no question or whose claim
// was let go.
func (s *Local) resolveLine(sub Submission, st submitState) {
	token := st.claim.Load()
	if token == 0 {
		return
	}
	by, name := "", st.byName
	if sub.By != nil {
		by, name = sub.By.ID, sub.By.answerer()
	}
	// A line's text is never repeated in the chat (answerWords): the line resolves the question by whom alone.
	s.resolve(sub.Question, token, by, name, sub.ReqID, nil)
}

// landEnter waits for a submission's Enter whose write had begun when its
// time ran out (SubmitResult.landed) to land, as the program reads again
// or the session ends: entered then, the question its claim holds
// resolved (resolveLine); or never entered (the write failed: the session
// ended), its claim let go.
func (s *Local) landEnter(sub Submission, res SubmitResult, st submitState) (SubmitResult, error) {
	landed := res.landed
	res.landed = nil
	var err error
	select {
	case err = <-landed:
	case <-s.ended:
		select {
		case err = <-landed:
		default:
			err = ErrSessionEnded
		}
	}
	if errors.Is(err, errNotHolding) || errors.Is(err, errNotAtPromptEnter) || errors.Is(err, errTextBefore) {
		// Refused as the last thing before the write: not written, the
		// turn held for a person (strand), its claim with it.
		res.Entered, res.read, res.NotAtPrompt = false, false, true
		res.TextBefore = errors.Is(err, errTextBefore)
		return res, nil
	}
	if err != nil {
		res.Entered, res.read = false, false
		if token := st.claim.Swap(0); token != 0 {
			s.release(sub.Question, token)
		}
		return res, err
	}
	if res.read {
		// Written now: entered.
		res.Entered, res.read = true, false
		s.enteredLine(sub)
	}
	s.resolveLine(sub, st)
	return res, nil
}

// finishLanding finishes a line whose Enter's write began, its reading
// still to pass, when its time ran out (SubmitResult.read): its caller
// answered ErrSubmitPending, the session's turn held until the Enter is
// written or refused; refused, the turn is held for a person (strand,
// holdTyped) as for any Enter the screen refused, so that no later line
// joins the text.
func (s *Local) finishLanding(sub Submission, res SubmitResult, st submitState) {
	defer s.giveTurn()
	defer st.settle(s, sub)
	res, err := s.landEnter(sub, res, st)
	err = st.withdrawnTyped(res, err)
	stranded, err := st.strand(s, sub, res, err)
	s.finished(sub, res, err)
	if stranded {
		s.holdTyped()
	}
}

// finishEntered is landEnter for a submission accepted with its Enter
// pending (Submit's ErrSubmitPending): its word once the Enter has landed.
func (s *Local) finishEntered(sub Submission, res SubmitResult, st submitState) {
	defer st.settle(s, sub)
	res, err := s.landEnter(sub, res, st)
	s.finished(sub, res, err)
}

// lookAsked looks at the screen for a question asked during the work, quiet
// or not, and reports whether one is on it (false without that watcher).
// Right after a key that answers such a dialog (Hold), the screen is still
// the answered one: it waits until the program has drawn again or the end
// of a quiet period has looked, since the key may have done nothing (a
// digit past the dialog's lines); at most patternQuiet and a margin, after
// which it counts the dialog as on the screen.
func (s *Local) lookAsked(ctx context.Context) (bool, error) {
	if s.asked == nil {
		return false, nil
	}
	deadline := time.Now().Add(2 * patternQuiet)
	for s.asked.Held() {
		if time.Now().After(deadline) {
			return true, nil
		}
		t := time.NewTimer(10 * time.Millisecond)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return false, ctx.Err()
		case <-s.ended:
			t.Stop()
			return false, ErrSessionEnded
		}
	}
	return s.asked.CheckNow(), nil
}

// lookBudget bounds how long Submit waits, before its Enter, for the screen
// watchers to look at what the program drew: the echo of a paste moves the
// output, and a program that keeps drawing is not held up for longer than
// this.
const lookBudget = 2 * time.Second

// errWaiting refuses the text of a submission with UnlessWaiting that a
// prompt or a dialog come meanwhile would take (textGuard): Submit returns
// a zero result then, as for one seen before the text.
var errWaiting = errors.New("session: the session waits on a prompt")

// errWaitingScreen refuses the text of a submission with UnlessWaiting,
// typed only at the agent's prompt, while the screen is not that prompt
// (textGuard): Submit returns a result with nothing typed and NotAtPrompt
// set, so that whoever waits for it can say why.
var errWaitingScreen = errors.New("session: the agent's screen is not its prompt")

// errNotAtPromptEnter refuses the Enter of a line typed only at the
// agent's prompt (promptOnly), its text typed, where the screen is not
// that prompt as the writer takes the Enter (pressEnter): it is left out,
// the result says so (SubmitResult.NotAtPrompt) and the turn is held for a
// person (strand).
var errNotAtPromptEnter = errors.New("session: the screen is not the agent's prompt for the Enter")

// textGuard is a submission's text's guard (writeWait.guard), asked as the
// writer takes it: what Submit refuses before the text, looked at again,
// for a question or a dialog come while the text waited behind another
// write. With UnlessWaiting, any prompt (errWaiting), and a screen that is
// not the agent's prompt for a line typed only there (errWaitingScreen);
// else a startup
// question (ErrTrustQuestion), a question asked during the work or a
// dialog on the screen now or Held (ErrQuestion); for a line typed only
// at the agent's prompt (promptOnly), a screen that is not that prompt
// (ErrNotAtPrompt); for a line typed only into an empty prompt box
// (EmptyBox), a box that may hold text (ErrBoxHoldsText). A reply to a question
// (Question) is refused once that question no longer waits
// (ErrQuestionAnswered), and passing, it claims the question in the same
// critical section (claimQuestion), the claim kept in st.
func (s *Local) textGuard(sub Submission, st submitState) func() error {
	return func() error {
		if sub.Question != "" {
			if err := s.questionWaitsAs(sub.Question, sub.Decision); err != nil {
				return err
			}
		}
		dialog := s.asked != nil && (s.asked.Held() || s.asked.CheckNow())
		s.mu.Lock()
		att := s.info.Attention
		s.mu.Unlock()
		showing := att.State == AttentionNeedsInput && !(sub.Decision != "" && att.Decision != "")
		startup := s.startupLine(sub.OnlyAtPrompt)
		var notAtPrompt bool
		var echo boxEcho
		if st.echo != nil {
			// One reading of the frame for the text's judgement and the
			// box's region kept as it was before the write (boxbefore.go).
			frame, _, uncut, _, _ := s.shot.Frame()
			notAtPrompt = s.promptOnly(sub) && !(uncut && s.promptRead(frame))
			if uncut {
				echo = boxEchoOn(frame, s.opts.PromptShape)
			}
			if hook := s.afterGuardRead.Load(); hook != nil {
				(*hook)()
			}
		} else {
			notAtPrompt = s.promptOnly(sub) && !s.atPrompt()
		}
		switch {
		case sub.UnlessWaiting && (showing || dialog || startup != nil):
			return errWaiting
		case sub.UnlessWaiting && notAtPrompt:
			// What must never answer a prompt writes nothing where the
			// screen is not the agent's prompt either, and waits.
			return errWaitingScreen
		case showing && att.Source == SourceTrust || startup == ErrTrustQuestion:
			return ErrTrustQuestion
		case dialog || showing && att.Source == SourceQuestion:
			return ErrQuestion
		case startup != nil:
			return startup
		case notAtPrompt:
			return ErrNotAtPrompt
		}
		if sub.Row {
			if err := s.rowRefusal(SubmitLine(sub.Text)); err != nil {
				return err
			}
		}
		if sub.EmptyBox {
			// Text went into the agent's input since the look before the
			// text: the line waits for the box to be empty again.
			if err := s.boxRefusal(); err != nil {
				return err
			}
			if st.echo != nil {
				// What the box shows as the text goes in: the echo of this
				// write is what differs from it (boxbefore.go).
				*st.echo = echo
			}
		}
		if sub.Question != "" {
			// The screen still shows the question, and no other drawn in
			// its place (a startup question its own waiting keeps from
			// being asked), which the line would reach.
			if err := s.stillOnScreen(sub.Question); err != nil {
				return err
			}
			token, err := s.claimQuestionAs(sub.Question, sub.Decision)
			if err != nil {
				return err
			}
			st.claim.Store(token)
			return nil
		}
		return nil
	}
}

// errPromptCame refuses a submission's Enter that a prompt raised since the
// submission began would take (pressEnter's guard).
var errPromptCame = errors.New("session: a prompt came before the Enter")

// errNotHolding refuses the Enter of a line whose text must be seen in the
// agent's prompt (Submission.PromptHoldsText) while the screen is not that
// prompt holding it, no question come.
var errNotHolding = errors.New("session: the screen is not the prompt holding the text")

// enterGuard is an Enter's guard (writeWait.guard), asked as the writer
// takes it: errPromptCame when the session's attention is one waits says
// the Enter must not answer, or when a dialog asked during the work is on
// the screen as it is now (looked at whether quiet or not, and fired
// then), or a key that answered one has not been followed by a look yet
// (Held), or a startup question may show (startupMayShow: the screen
// shows one, or is half a frame or cut by a window made smaller, so that
// what it shows is not known, or shows a choice of the one the tail saw
// last; a wait showing keeps the question from being raised,
// unlessWaiting, so the attention alone does not tell of it, #263): the
// Enter would pick what the dialog highlights.
func (s *Local) enterGuard(waits func(Attention) bool) func() error {
	return func() error {
		if s.asked != nil && (s.asked.Held() || s.asked.CheckNow()) {
			return errPromptCame
		}
		if s.startupMayShow() {
			return errPromptCame
		}
		s.mu.Lock()
		att := s.info.Attention
		s.mu.Unlock()
		if waits(att) {
			return errPromptCame
		}
		return nil
	}
}

// waitedOut says a write was not made for want of a turn in time: its
// context's deadline, InputWait, a stall, a full queue; not its sender's
// withdrawal, its context's cancel or the session's end.
func waitedOut(err error) bool {
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrInputStalled) || errors.Is(err, ErrTooManyRequests)
}

// awaitLook waits until the screen watchers have had their quiet period
// (patternQuiet) after the last output, when that output came after since,
// so that a question drawn meanwhile has raised needs_input before the
// Enter is written; at most lookBudget, or until ctx or the session ends.
func (s *Local) awaitLook(ctx context.Context, since time.Time) error {
	deadline := time.Now().Add(lookBudget)
	for {
		last := s.LastOutputAt()
		if !last.After(since) {
			return nil
		}
		wait := time.Until(last.Add(patternQuiet + 50*time.Millisecond))
		if wait <= 0 {
			return nil
		}
		if left := time.Until(deadline); left < wait {
			if left <= 0 {
				return nil
			}
			wait = left
		}
		t := time.NewTimer(wait)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-s.ended:
			t.Stop()
			return ErrSessionEnded
		}
	}
}

// confirmed waits up to Options.ConfirmWait for the agent to show that it
// took what was submitted at enterAt: an attention change stamped after it
// that typing did not make (Claude Code's UserPromptSubmit hook reports
// working). It returns true when ctx ends or the session ends meanwhile:
// nothing is pressed then.
func (s *Local) confirmed(ctx context.Context, enterAt time.Time) bool {
	s.confirmWaits.Add(1)
	deadline := time.NewTimer(s.opts.ConfirmWait)
	defer deadline.Stop()
	for {
		s.mu.Lock()
		att := s.info.Attention
		changed := s.attnChanged
		s.mu.Unlock()
		if att.Since != nil && att.Since.After(enterAt) && att.Source != SourceInput {
			return true
		}
		select {
		case <-changed:
		case <-deadline.C:
			return false
		case <-ctx.Done():
			return true
		case <-s.ended:
			return true
		}
	}
}

// inTurn reports whether the session shows its agent in a turn: its
// attention working, whatever reported it.
func (s *Local) inTurn() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.info.Attention.State == AttentionWorking
}

// enterAgain writes one more carriage return, unless the session has ended or
// waits on a prompt, which the Enter must not answer, or atPrompt, asked as
// the writer takes it, says the screen is not the one the line's first
// Enter was judged by (the agent's prompt, or its prompt holding the
// line's text); atPrompt says why it is not, errTextBefore among its words
// (a line typed only into an empty box after text that stood there), which
// enterAgain returns. With last, atPrompt is asked again as the very last
// thing before the write. It records nothing.
func (s *Local) enterAgain(ctx context.Context, atPrompt func() error, last bool) (bool, error) {
	s.mu.Lock()
	skip := s.info.Status.Ended() || s.info.Attention.State == AttentionNeedsInput
	s.mu.Unlock()
	if skip {
		return false, nil
	}
	// Looked at again as the writer takes it: no prompt or dialog come
	// meanwhile is answered by it.
	guard := s.enterGuard(func(att Attention) bool {
		return att.State == AttentionNeedsInput
	})
	again := writeWait{wait: s.opts.InputWait, stall: s.opts.InputWait, line: true, guard: func() error {
		if err := atPrompt(); err != nil {
			return err
		}
		return guard()
	}, before: func() { s.keysWritten([]byte{'\r'}) }}
	if last {
		// Read again as the very last thing before the write (a line typed
		// only into an empty box: never entered after text that stood
		// there, boxbefore.go).
		again.last = atPrompt
	}
	if _, err := s.writeProc(ctx, []byte{'\r'}, again); err != nil {
		if errors.Is(err, errTextBefore) {
			return false, err
		}
		return false, nil
	}
	s.log.Info("pressed Enter again: the agent did not report taking the prompt", "after", s.opts.ConfirmWait)
	return true, nil
}

// SubmitLine is the text Submit writes for text: valid UTF-8, each line
// break, carriage return and tab a space, every other control character (ESC
// among them, so the text cannot end a paste early) dropped, trimmed.
func SubmitLine(text string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		switch {
		case r == '\r' || r == '\n' || r == '\t':
			return ' '
		case unicode.IsControl(r):
			return -1
		}
		return r
	}, strings.ToValidUTF8(text, "")))
}

// pasteMode follows the bracketed-paste mode a program sets in its output
// (ESC[?2004h on, ESC[?2004l off), as a terminal does, carrying the end of a
// chunk over to the next so a sequence split between two reads still counts.
// Only the pump writes it; anyone reads it.
type pasteMode struct {
	state atomic.Int32 // 0 never set, 1 on, 2 off
	tail  []byte       // the pump's alone
}

var (
	pasteOnSeq  = []byte("\x1b[?2004h")
	pasteOffSeq = []byte("\x1b[?2004l")
)

// feed takes a chunk of output. Only the pump calls it.
func (p *pasteMode) feed(chunk []byte) {
	data := append(p.tail, chunk...)
	on, off := bytes.LastIndex(data, pasteOnSeq), bytes.LastIndex(data, pasteOffSeq)
	switch {
	case on > off:
		p.state.Store(1)
	case off > on:
		p.state.Store(2)
	}
	n := min(len(data), len(pasteOnSeq)-1)
	p.tail = append(p.tail[:0], data[len(data)-n:]...)
}

func (p *pasteMode) on() bool { return p.state.Load() == 1 }

// BracketedPaste reports whether the program has turned bracketed paste on
// at least once (seen) and whether it is on now. A program that turned it on
// and then off again is between screens (Claude Code does while it starts):
// the run engine does not type into it then.
func (s *Local) BracketedPaste() (seen, on bool) {
	if s.way.Load() != nil {
		return false, false
	}
	st := s.paste.state.Load()
	return st != 0, st == 1
}

// titleOnly matches output that only sets the window title (OSC 0 or 2), as
// an agent that animates a spinner in its title does while it waits (Codex
// with terminal_title set): such output does not move LastOutputAt, so the
// program is seen to be quiet. A title sequence cut between two reads is
// output like any other.
var titleOnly = regexp.MustCompile(`^(?:\x1b\][02];[^\x07\x1b]*(?:\x07|\x1b\\))+$`)

// SubmitEntryWord tells the connection that sent the submit reqID which
// transcript entry its line made (proto.SubmitEntry): nil for a submit
// that named no request, which asked nothing.
func SubmitEntryWord(reqID string, seq uint64) []byte {
	if reqID == "" || seq == 0 {
		return nil
	}
	return proto.MustControl(proto.SubmitEntry{T: proto.CtlSubmitEntry, ReqID: reqID, Seq: seq})
}

// SubmitWord is the owner's word on a submit that named a request id
// (#322, proto.Submit.ReqID): nil for one that named none (nothing is
// said, as before) and for one accepted while the program takes it slowly
// (ErrSubmitPending: the word comes from Submission.Finished, through
// submit_ok once the line was entered; else the error
// naming the request, as AnswerResult names an answer's: not_sent with the
// question's words when the unless-waiting guard held the line back (typed
// nothing, no error), with ErrNotAtPrompt's when it held it back because
// the screen was not the agent's prompt (NotAtPrompt), input_failed when the line was typed and not entered
// (the session's turn is held), too_many_requests, session_ended,
// read_only, bad_frame; moving, or unconfirmed for a chat's message a
// move found already written (Written: the agent may have it, so its
// sender never takes it for a line nothing of was delivered).
func SubmitWord(reqID string, res SubmitResult, err error) []byte {
	if reqID == "" || errors.Is(err, ErrSubmitPending) {
		return nil
	}
	if res.Written && errors.Is(err, ErrMoving) {
		err = ErrUnconfirmed
	}
	if err == nil && !res.Typed && !res.Entered {
		// The guard held it: the session was asking, or the screen was not
		// the agent's prompt (NotAtPrompt).
		err = ErrQuestion
		if res.NotAtPrompt {
			err = ErrNotAtPrompt
		}
	}
	if err == nil {
		if res.TextBefore {
			err = errLineStrandedEdit
		} else if !res.Entered {
			err = ErrLineStranded
		} else {
			return proto.MustControl(proto.SubmitOK{T: proto.CtlSubmitOK, RequestID: reqID})
		}
	}
	return AnswerResult(reqID, err)
}
