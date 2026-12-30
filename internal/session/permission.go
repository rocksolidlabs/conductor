package session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rocksolidlabs/conductor/internal/proto"
)

// A chat's permission request (docs/plans/chat-or-terminal.md, design 7,
// the boundary): a call the agent puts to Conductor's prompt tool
// (RequestPermission, held open by its POST) or hands over in its stream
// (ProtocolEvents.Permission) is a permission entry and the session's
// question, answered by the operator alone (AnswerPermission), bound to
// the request by its call and its input's digest. Nothing but that answer,
// delivered, allows: every end, bound, timer and withdrawal answers deny or
// withdraws, and answers the held request at once.

// The permission request's bounds and waits.
const (
	// AnnounceWait is how long a request whose call the stream has not yet
	// announced waits for it (Options.AnnounceWait): then it is denied.
	AnnounceWait = 10 * time.Second
	// PermissionWait is how long a request waits for the operator before
	// Conductor denies it (Options.PermissionWait): the bound in effect for
	// the agent less one minute, Claude Code's being the 8 hours Conductor
	// gives its MCP server (claude-protocol-mcp.json).
	PermissionWait = 8*time.Hour - time.Minute
	// maxAside bounds the attention changes kept aside while a request
	// shows: past it the oldest that is no question goes.
	maxAside = 16
	// permissionToolName is Conductor's own prompt tool, as the agent's
	// stream names its calls: a request about a call of it is none.
	permissionToolName = "mcp__conductor__permission"
)

// The words of the permission request (the plan's, design 13).
const (
	FloorWords = "Conductor keeps agents out of its own files."
	// SkillOwnLineWords is the refusal of a skill call in a turn that is
	// not the operator's own.
	SkillOwnLineWords       = "Folder commands and skills run only from the operator's own line."
	NobodyAnsweredWords     = "Nobody answered in time."
	NotACallWords           = "Not a call this session is making."
	AlreadyAskedWords       = "Already asked."
	NotExactWords           = "Conductor cannot show this call exactly."
	WithdrawnElsewhereWords = "Withdrawn: answered elsewhere."
	TooLargeWords           = "This call's input is too large for Conductor to show it whole."
	// ShownFullWords are a request's refusal where the chat's budget of
	// what its cards keep has no room for its texts (MaxShownKept):
	// the agent is told them, and a notice of them stands in the request's
	// place, nothing of it kept.
	ShownFullWords = "This chat holds too many large requests to show another; Conductor declined it."
	// TooMuchToCheckWords is the refusal of a call past the bounds of the
	// floor's walk of its strings.
	TooMuchToCheckWords = "This call holds too much for Conductor to check; ask the agent for smaller steps."
	// NotDeliveredWords is the activity line of an operator's answer
	// recorded and then not delivered: its request had gone.
	NotDeliveredWords = "The answer was not delivered: the request was lost."
	RequestLostWords  = "The request was lost."
)

// PermissionAsk is a request a chat's agent put to Conductor's prompt tool
// (POST /api/sessions/{id}/permission): the agent's id of the call ("" when
// its request names none), the tool's name and the call's whole input, the
// bytes as the agent sent them.
type PermissionAsk struct {
	Call  string
	Tool  string
	Input []byte
}

// heldRequest is a request held open by its POST: the session hands it its
// verdict, and it tells the session whether the verdict was delivered.
type heldRequest struct {
	verdict chan heldVerdict
	// done is closed as the request has returned; delivered, read once
	// done is closed, says its reply was written.
	done      chan struct{}
	delivered bool
}

// heldVerdict is a verdict handed to a held request: operator says it is
// the operator's answer, whose entry is recorded allowed or denied only
// once it is delivered, and picked the place of the choice a question was
// answered with (0 for the person's own words).
type heldVerdict struct {
	v        Verdict
	operator bool
	picked   int
}

// asideChange is an attention change made while a permission request
// shows (I18): kept, in order, and applied once no request is open.
type asideChange struct {
	state   AttentionState
	message string
	source  string
	kind    string
	options []Option
	rules   attentionRules
	turn    uint64
	plan    string
	opt     attentionOpt
	// hasOpt says the change was made with an attentionOpt: one made
	// without is replayed without, as setAttentionLooked tells the two
	// apart (a change for one question has one).
	hasOpt bool
}

func (s *Local) announceWait() time.Duration {
	if s.opts.AnnounceWait > 0 {
		return s.opts.AnnounceWait
	}
	return AnnounceWait
}

func (s *Local) permissionWait() time.Duration {
	if s.opts.PermissionWait > 0 {
		return s.opts.PermissionWait
	}
	return PermissionWait
}

// afterFunc runs f once d has passed (Options.AfterFunc), answering the
// timer's stop.
func (s *Local) afterFunc(d time.Duration, f func()) func() bool {
	if s.opts.AfterFunc != nil {
		return s.opts.AfterFunc(d, f)
	}
	return time.AfterFunc(d, f).Stop
}

// OpenPermissions is the number of a chat's permission requests open (asked
// and not yet answered, withdrawn or denied) and waiting for their call's
// announcement; 0 for a session in its terminal.
func (s *Local) OpenPermissions() (open, waiting int) {
	p := s.way.Load()
	if p == nil {
		return 0, 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(p.perms), p.waiting
}

// announceLocked wakes the requests that wait for their call's
// announcement: a call announced or resulted, a turn's end, the session's
// end. The caller holds s.mu.
func (p *protocolWay) announceLocked() {
	if p.announced != nil {
		close(p.announced)
	}
	p.announced = make(chan struct{})
}

// inStreamLocked counts the open requests the stream handed over (no POST
// holds them); a question that stands is none. The caller holds s.mu.
func (p *protocolWay) inStreamLocked() int {
	n := 0
	for _, r := range p.perms {
		if r.held == nil && !r.standing {
			n++
		}
	}
	return n
}

// RequestPermission is a request a chat's agent put to Conductor's prompt
// tool, held open by its caller until it is answered. It names a call of
// the current turn the stream announced, before it or within AnnounceWait
// (I8), with the same name and digest and no result yet, one request per
// call; Conductor's floor denies a call into its own files before any
// question; at most MaxPendingPermissions are open or waiting. A request
// taken is the session's question until the operator answers it
// (AnswerPermission), the stream shows its call's result, the turn ends,
// PermissionWait passes, the session ends, or ctx ends (its POST gone:
// withdrawn "The request was lost.", or "The turn was stopped." after a
// Stop, recorded before any later answer can be applied). reply is called once with the verdict (never after ctx
// has ended), and the operator's is recorded allowed or denied only once
// reply returned nil. A verdict with Cancel is a withdrawal. Nothing but
// the operator's answer allows. Neither the input nor anything of it is
// logged.
func (s *Local) RequestPermission(ctx context.Context, a PermissionAsk, reply func(Verdict) error) {
	deny := func(words string) { _ = reply(Verdict{Message: words}) }
	p := s.way.Load()
	if p == nil {
		deny(NotACallWords)
		return
	}
	canon, ok := strictCanonical(a.Input)
	if !ok {
		deny(NotExactWords)
		return
	}
	if a.Tool == permissionToolName || len(a.Call) > MaxEntryRef || len(a.Tool) > MaxEventTool {
		deny(NotACallWords)
		return
	}
	digest := digestOf(a.Tool, canon)

	s.mu.Lock()
	if s.info.Status.Ended() || p.stopping || s.way.Load() != p {
		s.mu.Unlock()
		deny(EndedBeforeAnswerWords)
		return
	}
	if s.moveDone != nil || !p.isReady || p.restarting {
		s.mu.Unlock()
		deny(NotACallWords)
		return
	}
	if p.requests+p.inStreamLocked() >= MaxPendingPermissions {
		s.mu.Unlock()
		deny(TooManyRequestsWords)
		return
	}
	p.requests++
	p.waiting++
	defer func() {
		s.mu.Lock()
		p.requests--
		s.mu.Unlock()
		s.tryNoted()
	}()

	// The announcement wait: until the stream shows the call, the turn
	// ends, the session ends, AnnounceWait passes, or the POST goes.
	timeout := make(chan struct{})
	stopTimer := s.afterFunc(s.announceWait(), func() { close(timeout) })
	turnEnds := p.turnEnds
	var ref string
	for {
		if s.info.Status.Ended() || p.stopping {
			p.waiting--
			s.mu.Unlock()
			stopTimer()
			deny(EndedBeforeAnswerWords)
			return
		}
		if p.turnEnds != turnEnds {
			p.waiting--
			s.mu.Unlock()
			stopTimer()
			deny(NotACallWords)
			return
		}
		var words string
		ref, words = s.bindLocked(p, a.Call, a.Tool, digest)
		if words != "" {
			p.waiting--
			s.mu.Unlock()
			stopTimer()
			deny(words)
			return
		}
		if ref != "" {
			break
		}
		woken := p.announced
		s.mu.Unlock()
		if seam := s.permissionWaits.Load(); seam != nil {
			(*seam)()
		}
		select {
		case <-woken:
		case <-timeout:
			s.mu.Lock()
			p.waiting--
			s.mu.Unlock()
			deny(NotACallWords)
			return
		case <-ctx.Done():
			s.mu.Lock()
			p.waiting--
			s.mu.Unlock()
			stopTimer()
			return
		}
		s.mu.Lock()
	}
	stopTimer()
	p.waiting--
	p.asked[ref] = true

	var out applied
	out.event = "permission"
	if s.skillRefusedLocked(p, a.Tool) {
		// A skill in a turn not all the operator's or the run's: refused,
		// nothing put to anyone and no entry, the agent told why.
		s.mu.Unlock()
		deny(SkillOwnLineWords)
		return
	}
	entry := s.permissionEntryLocked(p, ref, a.Tool, a.Input, digest, "")
	var question *askedQuestion
	if a.Tool == QuestionTool {
		if question = askedOf(a.Input); question != nil {
			entry.Ask = question.text
			entry.Choices = []string{proto.PermissionAnswerQuestion, proto.PermissionDeny}
		}
	}
	plan := ""
	if a.Tool == PlanTool {
		if plan = planOf(a.Input); plan != "" {
			entry.Plan = entryPlan(plan, buildsUnasked(p.driver))
		}
	}
	why := ""
	if s.flooredLocked(a.Tool, a.Input) {
		// Conductor's own files: denied before any question.
		why = FloorWords
	}
	// Its head, then, for a request to be taken, its card: a request whose
	// head is not made is refused with fixed words alone, one whose card is
	// not made with its head.
	req := cardRequest{tool: a.Tool, input: a.Input}
	head, in, err := headSafely(req, entry, s.cardMaker.Load())
	if err != nil {
		why = headRefusal(why, false)
		s.addEntryLocked(unshownEntry(entry, why), &out)
		s.mu.Unlock()
		s.sendApplied(out)
		deny(why)
		return
	}
	entry.Head = head
	texts := cardTexts{head: head, ask: entry.Ask, plan: plan}
	if why == "" {
		if texts.card, err = cardSafely(req, entry, head, in, s.cardMaker.Load()); err != nil {
			why = cardRefusal(err, false)
		}
	}
	if why != "" {
		entry.State, entry.Why, entry.Plan, texts.plan = PermissionDenied, why, nil, ""
	}
	// The budget's door, before anything of it is kept, taken or refused.
	if !s.shownFitsLocked(texts) {
		s.notShownLocked(p, &out)
		s.mu.Unlock()
		s.sendApplied(out)
		deny(ShownFullWords)
		return
	}
	if why != "" {
		seq := s.addEntryLocked(entry, &out)
		s.keepRequestLocked(seq, entry, a.Input, false, texts, &out)
		s.mu.Unlock()
		s.sendApplied(out)
		deny(why)
		return
	}
	held := &heldRequest{verdict: make(chan heldVerdict, 1), done: make(chan struct{})}
	r := s.takeLocked(p, entry, ref, "", a.Input, texts, held, &out)
	if question != nil {
		r.ask, r.input = question, a.Input
	}
	if plan != "" {
		s.transcript.putPart(r.seq, PartPlan, []byte(plan), false, true)
	}
	s.mu.Unlock()
	s.sendApplied(out)

	select {
	case hv := <-held.verdict:
		err := reply(hv.v)
		out = applied{event: "permission_delivered"}
		s.mu.Lock()
		if hv.operator {
			state := PermissionDenied
			if hv.v.Allow {
				state = PermissionAllowed
			}
			if err != nil {
				state = PermissionWithdrawn
			}
			s.reviseLocked(r.seq, func(e *TranscriptEntry) {
				e.State = state
				if err != nil {
					e.Why = RequestLostWords
				} else {
					e.Picked = hv.picked
				}
			}, &out)
			s.unpinLocked(r)
		}
		held.delivered = err == nil
		close(held.done)
		s.mu.Unlock()
		s.sendApplied(out)
		if hv.operator && err != nil {
			s.RecordServer(ActivityEntry{Type: ActivityStatus, Message: NotDeliveredWords})
		}
	case <-ctx.Done():
		// The POST went before a verdict reached it: withdrawn, recorded
		// before any later answer can be applied.
		out = applied{event: "permission_lost"}
		s.mu.Lock()
		if s.listedLocked(p, r) {
			s.closePermissionLocked(p, r, PermissionWithdrawn, r.endWords(p, RequestLostWords), nil, &out)
		} else if r.handed {
			// The operator's verdict on its way to it, never delivered.
			s.reviseLocked(r.seq, func(e *TranscriptEntry) { e.State, e.Why = PermissionWithdrawn, RequestLostWords }, &out)
			s.unpinLocked(r)
		}
		lost := r.handed
		close(held.done)
		s.mu.Unlock()
		s.sendApplied(out)
		if lost {
			s.RecordServer(ActivityEntry{Type: ActivityStatus, Message: NotDeliveredWords})
		}
	}
}

// bindLocked is the call a request names, as the stream announced it
// (I8): its ref once the stream showed it, in the current turn, with the
// same name and digest and no result; "" and no words while it may yet be
// announced; else the words it is denied with. A request that names no
// call takes the one call of the turn that matches, and is denied when
// more than one does. The caller holds s.mu.
func (s *Local) bindLocked(p *protocolWay, call, tool, digest string) (ref, words string) {
	if call != "" {
		if p.resulted[call] {
			return "", NotACallWords
		}
		t := p.tools[call]
		if t == nil {
			return "", ""
		}
		if !p.inTurn || t.turn != p.turns || t.rawName != tool || t.rawName == permissionToolName {
			return "", NotACallWords
		}
		if t.digest != digest {
			if tool == PlanTool {
				// Claude Code asks with the plan's file as it is now, the call
				// announced as it was: changed between the two.
				return "", PlanChangedWords
			}
			return "", NotACallWords
		}
		if p.asked[call] {
			return "", AlreadyAskedWords
		}
		return call, ""
	}
	if !p.inTurn {
		return "", ""
	}
	var found []string
	asked := false
	for _, r := range p.toolOrder {
		t := p.tools[r]
		if t == nil || t.turn != p.turns || t.rawName != tool || t.digest != digest || t.rawName == permissionToolName {
			continue
		}
		if p.asked[r] {
			asked = true
			continue
		}
		found = append(found, r)
	}
	switch {
	case len(found) == 1:
		return found[0], ""
	case len(found) > 1:
		return "", NotACallWords
	case asked:
		return "", AlreadyAskedWords
	}
	return "", ""
}

// permissionEntryLocked is a request's entry, open, as the transcript
// keeps it. The caller holds s.mu.
func (s *Local) permissionEntryLocked(p *protocolWay, call, tool string, input []byte, digest, cwd string) TranscriptEntry {
	e := requestEntry(call, tool, input, digest, cwd)
	e.Turn = p.turns
	return e
}

// requestEntry is a request's entry, open, as the transcript keeps it, but
// its turn.
func requestEntry(call, tool string, input []byte, digest, cwd string) TranscriptEntry {
	return TranscriptEntry{
		Kind: EntryPermission, Call: cutAt(call, MaxEntryRef),
		Tool: cutAt(CleanMessage(tool), MaxEventTool), Plain: plainOf(tool),
		Summary:    requestSummary(input),
		Cwd:        cutAt(strings.Map(dropControl, cwd), MaxEventPath),
		InputBytes: len(input), InputSha256: digest,
		Choices: []string{proto.PermissionAllowOnce, proto.PermissionDeny}, State: PermissionOpen,
	}
}

// takeLocked takes a request (openLocked), shows it, and arms
// PermissionWait. The caller holds s.mu.
func (s *Local) takeLocked(p *protocolWay, entry TranscriptEntry, call, ref string, input []byte, texts cardTexts, held *heldRequest, out *applied) *openPermission {
	r := s.openLocked(p, entry, ref, input, texts, held, out)
	gen := p.gen
	r.stop = s.afterFunc(s.permissionWait(), func() { s.permissionTimedOut(p, gen, r) })
	s.showPermissionsLocked(p, out)
	return r
}

// openLocked opens a request: its entry open with its question's id and
// its card's digest, its card installed before the entry is published,
// held with its input and its texts (its head, its card and its strings)
// while open, and put in the list (the oldest is shown as the session's
// question). ref is an in-stream request's own id ("" for a
// held one), held a held request's. The caller holds s.mu.
func (s *Local) openLocked(p *protocolWay, entry TranscriptEntry, ref string, input []byte, texts cardTexts, held *heldRequest, out *applied) *openPermission {
	entry.Question = NewID()
	entry.Ref = cutAt(ref, MaxEntryRef)
	entry.CardSha256 = texts.digest()
	seq := s.addEntryLocked(entry, out)
	if texts.card != nil {
		// The ring holds the entry just added: the card is its first.
		_ = s.transcript.installCard(seq, texts.card.part)
	}
	s.transcript.putPart(seq, PartInput, input, false, true)
	s.transcript.pin(seq, true)
	// Its input, its summary, its head's and card's texts and its strings.
	s.keepRequestLocked(seq, entry, input, true, texts, out)
	r := &openPermission{seq: seq, ref: ref, call: entry.Call, question: entry.Question, digest: entry.InputSha256, stepDigest: entry.InputSha256,
		cardDigest: entry.CardSha256, plain: entry.Plain, held: held}
	if entry.Ask != nil {
		r.plain = plainQuestion
	}
	if entry.Plan != nil {
		r.plain = plainPlan
	}
	p.perms = append(p.perms, r)
	// The reference is this call's from here (protocolWay.typed).
	delete(p.typed, r.call)
	return r
}

// keepRequestLocked keeps for the copied-output check what the entry at
// seq of a permission request keeps (requestKept): handed on with out, its
// texts counted toward the session's budget (keepShownLocked: its card
// part, its head's text, its strings). Every path calls it only for a request whose text the
// door let in (shownFitsLocked), in the same hold of s.mu: the check and
// the charge are one step. The caller holds s.mu.
func (s *Local) keepRequestLocked(seq uint64, e TranscriptEntry, input []byte, taken bool, texts cardTexts, out *applied) {
	out.captured = append(out.captured, requestKept(seq, e, input, taken, texts)...)
	s.keepShownLocked(seq, texts.size())
}

// keepShownLocked counts n bytes the entry seq keeps as drawn toward what
// the session keeps so; the count goes with the entry, and nothing is
// dropped for it. The caller holds s.mu.
func (s *Local) keepShownLocked(seq uint64, n int) {
	s.transcript.keepShown(seq, n)
}

// shownFitsLocked is the budget's door (Options.MaxShownKept, else
// MaxShownKept), asked before every path that keeps a request's text, its
// refusals among them: whether its texts (texts.size: its card part, its
// head's text, its strings) have room. Where
// they have none, nothing of the request is kept or drawn, and its notice
// stands in its place (notShownLocked). The caller holds s.mu, and keeps
// it until the request's text is kept.
func (s *Local) shownFitsLocked(texts cardTexts) bool {
	budget := s.opts.MaxShownKept
	if budget <= 0 {
		budget = MaxShownKept
	}
	return s.transcript.shownRoom(texts.size(), budget)
}

// notShownLocked is the notice that stands in the place of a request the
// budget had no room for: fixed words, nothing of the request in it, and
// nothing kept as drawn. It moves the transcript's own bounds on, so that
// room comes back as old entries leave. The caller holds s.mu.
func (s *Local) notShownLocked(p *protocolWay, out *applied) {
	s.noticeLocked(p, noticeNotShown, ShownFullWords, out)
}

// permissionTimedOut is PermissionWait passed with r unanswered: denied.
func (s *Local) permissionTimedOut(p *protocolWay, gen uint64, r *openPermission) {
	var out applied
	out.event = "permission_timeout"
	s.mu.Lock()
	if p.gen != gen || !s.listedLocked(p, r) || r.claim != 0 {
		s.mu.Unlock()
		return
	}
	s.closePermissionLocked(p, r, PermissionDenied, NobodyAnsweredWords, nil, &out)
	s.mu.Unlock()
	s.sendApplied(out)
}

// listedLocked says r is still in the list of open requests. The caller
// holds s.mu.
func (s *Local) listedLocked(p *protocolWay, r *openPermission) bool {
	for _, o := range p.perms {
		if o == r {
			return true
		}
	}
	return false
}

// SkillTools are the agents' own tools by which the model runs a folder's
// command or a skill, as the agent names them (Claude Code's Skill). Codex
// and the Agent Client Protocol have none: their skills are files the
// agent reads, its reads and commands asked as any other. A chat's floor
// asks for each (agents.WriteProtocolFloor), so that every call of one
// reaches the session's own check.
var SkillTools = []string{"Skill"}

// skillTool says tool is one of SkillTools, in any case.
func skillTool(tool string) bool {
	return slices.ContainsFunc(SkillTools, func(t string) bool { return strings.EqualFold(t, tool) })
}

// operatorLine says a line was the operator's own: sent on the operator's
// own connection (operatorAnswers: the one that answers the chat's
// questions), relaying nobody. A line Conductor wrote itself (a first
// message, a crew's, Brakeman's, a run's), a link's, and one relayed are
// not; nor is one whose sender is not known.
func operatorLine(sub Submission) bool {
	return sub.From == nil && sub.By != nil && operatorAnswers(sub.By)
}

// runLine says a line not the operator's own is the run's: one the run
// engine delivers to its member (Submission.RunDelivered), with no sender
// and relaying nobody, written to a session that is a member of a run not
// of Brakeman's class (member, runMemberLocked as the line is written). Any
// other line not the operator's own is foreign.
func runLine(sub Submission, member bool) bool {
	return member && sub.RunDelivered && sub.By == nil && sub.From == nil
}

// runMemberLocked says the session is a member of a crew's run that is not
// a Brakeman turn's: the one kind of session a line counts on as the run's
// (runLine). The caller holds s.mu.
func (s *Local) runMemberLocked() bool {
	return s.info.Crew != nil && s.info.Crew.Brakeman == nil
}

// skillRefusedLocked says a call of tool is refused without a question: a
// skill tool's, in a turn with no line written since the last turn ended,
// or with at least one that is neither the operator's own (operatorLine)
// nor the run's (runLine). In a turn of lines all the operator's own or the
// run's, the call is put to the operator as any other call is; it runs only
// on their Allow once. The caller holds s.mu.
func (s *Local) skillRefusedLocked(p *protocolWay, tool string) bool {
	return skillTool(tool) && (p.turnLines == 0 || p.turnForeign > 0)
}

// maxOthersOnTheirWay bounds the lines not the operator's own that a way
// keeps; past it, the next turn's end counts one more, as foreign
// (othersLost).
const maxOthersOnTheirWay = 256

// keptLine is a line not the operator's own kept on its way: how it counts
// at a turn's end (state), and its class, kept with it through every change
// of its state: foreign, or the run's (runLine).
type keptLine struct {
	state   otherLine
	foreign bool
}

// otherLine is how a line not the operator's own counts at a turn's end:
// on its way (written, its taking not yet said by the agent: carried into
// the next turn's count, however long ago it was written), carried once
// more and then let go (said taken while a turn ran, or by no name, or one
// that can no longer be said taken), or let go (said taken while no turn
// ran: the turn it opens counts it).
type otherLine uint8

const (
	otherOnItsWay otherLine = iota
	otherOnceMore
	otherTaken
)

// lineNote is what noteWrittenLocked counted for a line: the turn's lines
// raised, its others too for a line not the operator's own, its foreign
// too for one of those not the run's (or past the bound), and either the
// entry kept on its way (by ref) or othersLost raised for it; turnEnds as
// it was counted. A line that is then never written takes back exactly
// that (unnoteLocked).
type lineNote struct {
	counted  bool
	other    bool
	foreign  bool
	kept     string
	lost     bool
	turnEnds uint64
}

// noteWrittenLocked counts a line written for the turn it is written
// into: one not the operator's own is kept on its way with its class, the
// run's when it is a run's line written to a run's member (runLine, member
// as runMemberLocked says), else foreign. One past the bound of kept lines
// has no class kept, and counts as foreign. It returns what it counted. The
// caller holds s.mu.
func (p *protocolWay) noteWrittenLocked(q *queuedMessage, member bool) lineNote {
	n := lineNote{counted: true, turnEnds: p.turnEnds}
	p.turnLines++
	if operatorLine(q.sub) {
		return n
	}
	n.other = true
	p.turnOthers++
	n.foreign = !runLine(q.sub, member)
	if len(p.othersOnTheirWay) >= maxOthersOnTheirWay {
		p.othersLost++
		n.lost, n.foreign = true, true
		p.turnForeign++
		return n
	}
	if n.foreign {
		p.turnForeign++
	}
	if k, ok := p.othersOnTheirWay[q.msg.Ref]; ok {
		// Kept already: nothing of it is this line's to take back; a
		// foreign line under its ref leaves it foreign.
		if n.foreign && !k.foreign {
			k.foreign = true
			p.othersOnTheirWay[q.msg.Ref] = k
		}
		return n
	}
	p.othersOnTheirWay[q.msg.Ref] = keptLine{state: otherOnItsWay, foreign: n.foreign}
	n.kept = q.msg.Ref
	return n
}

// unnoteLocked takes back what noteWrittenLocked counted (n) for a line
// that was never written: it counts for nothing. Its entry is let go and
// othersLost lowered where they still hold it; the turn's counts are
// lowered where the turn now counting is sure to hold it (the one it was
// counted in, or one a turn's end carried it into); where that cannot be
// told, it stays counted until the next turn's end. The caller holds s.mu.
func (p *protocolWay) unnoteLocked(n lineNote) {
	if !n.counted {
		return
	}
	ends := p.turnEnds - n.turnEnds
	held := ends == 0
	if n.kept != "" {
		if _, ok := p.othersOnTheirWay[n.kept]; ok {
			// Still kept: every turn's end since carried it on.
			delete(p.othersOnTheirWay, n.kept)
			held = true
		}
	}
	if n.lost {
		switch ends {
		case 0:
			if p.othersLost > 0 {
				p.othersLost--
			}
		case 1:
			// The one turn's end since counted it into this turn.
			held = true
		}
	}
	if !held {
		return
	}
	if p.turnLines > 0 {
		p.turnLines--
	}
	if n.other && p.turnOthers > 0 {
		p.turnOthers--
	}
	if n.foreign && p.turnForeign > 0 {
		p.turnForeign--
	}
}

// othersTakenLocked is the agent's word that it took the message ref, by
// its name or (named false) as the oldest written: one said taken while a
// turn runs may be kept for the next turn, and one taken by no name may be
// another, so either is carried once more; one said taken while no turn
// runs opens the turn that counts it. The caller holds s.mu.
func (p *protocolWay) othersTakenLocked(ref string, named bool) {
	k, ok := p.othersOnTheirWay[ref]
	if !ok {
		return
	}
	k.state = otherTaken
	if p.inTurn || !named {
		k.state = otherOnceMore
	}
	p.othersOnTheirWay[ref] = k
}

// othersOnceMoreLocked marks the line ref, whose taking can no longer be
// said (its write failed, or the session no longer follows it), to be
// carried once more and then let go. The caller holds s.mu.
func (p *protocolWay) othersOnceMoreLocked(ref string) {
	if k, ok := p.othersOnTheirWay[ref]; ok && k.state == otherOnItsWay {
		k.state = otherOnceMore
		p.othersOnTheirWay[ref] = k
	}
}

// othersToNewChildLocked is a restart's: the lines written to the child
// that ended can be said taken no more; each, carried into the new child's
// first turn (the conversation it resumes may hold it), is let go at that
// turn's end. The caller holds s.mu.
func (p *protocolWay) othersToNewChildLocked() {
	for ref, k := range p.othersOnTheirWay {
		k.state = otherTaken
		p.othersOnTheirWay[ref] = k
	}
}

// turnCountsLocked begins a turn's count at a turn's end: every line not
// the operator's own on its way, or to be carried once more, is carried
// into it under its class, and each past the bound (othersLost) as
// foreign; one carried once more and one said taken are let go. The caller
// holds s.mu.
func (p *protocolWay) turnCountsLocked() {
	n, foreign := p.othersLost, p.othersLost
	p.othersLost = 0
	for ref, k := range p.othersOnTheirWay {
		switch k.state {
		case otherOnItsWay:
		case otherOnceMore:
			delete(p.othersOnTheirWay, ref)
		default:
			delete(p.othersOnTheirWay, ref)
			continue
		}
		n++
		if k.foreign {
			foreign++
		}
	}
	p.turnLines, p.turnOthers, p.turnForeign = n, n, foreign
}

// permissionQuestions are a permission question's plain words, by its
// tool's kind ("" for any other tool's): what the attention says while it
// shows (permissionWords).
var permissionQuestions = map[string]string{
	"skill":   "Run a skill?",
	"command": "Run a command?",
	"file":    "Change a file?",
	"read":    "Read a file?",
	"":        "Use a tool?",
	// A question of the agent's own (openPermission.ask).
	plainQuestion: AsksWords,
	// A plan the agent asks approval for (TranscriptEntry.Plan).
	plainPlan: PlanWords,
	// A request a tool server passes on: never words read off the tool
	// it claims.
	plainServer: ServerAsksWords,
}

// permissionWords is the question's plain words, by its tool's.
func permissionWords(plain string) string {
	if w, ok := permissionQuestions[plain]; ok {
		return w
	}
	return permissionQuestions[""]
}

// PermissionQuestions are every plain words a chat's permission question
// can be shown with (its attention's message, permissionWords), sorted: for
// a reader that says each in words of its own (the run's log).
func PermissionQuestions() []string {
	return slices.Sorted(maps.Values(permissionQuestions))
}

// showPermissionsLocked has the attention show the oldest open request
// (I18), one the agent waits for before a question that stands, which waits
// for nobody (standing.go) and which is shown again after it as it was, its
// own time with it: the return is told to nobody a second time. The attention as it was is kept aside as the first one shows, and
// shown again, with the changes made meanwhile applied after it, once the
// list is empty. The caller holds s.mu.
func (s *Local) showPermissionsLocked(p *protocolWay, out *applied) {
	want := ""
	oldest := p.standingLocked()
	if i := slices.IndexFunc(p.perms, func(r *openPermission) bool { return !r.standing }); i >= 0 {
		oldest = p.perms[i]
	}
	if oldest != nil {
		want = oldest.question
	}
	if want == p.showing {
		return
	}
	if p.showing == "" {
		p.under = s.info.Attention
	}
	if oldest != nil {
		again := oldest.shownAt != nil
		if !again {
			now := s.activity.Stamp(1)
			oldest.shownAt = &now
		}
		att := Attention{State: AttentionNeedsInput, Message: permissionWords(oldest.plain), Source: SourceProtocol, Kind: KindPermission, ID: oldest.question, Since: oldest.shownAt}
		s.info.Attention = att
		if !again {
			out.own = append(out.own, ActivityEntry{At: *att.Since, Type: ActivityAttention, Message: att.Message})
		}
	} else {
		s.info.Attention = p.under
		p.under = Attention{}
		out.replay = append(out.replay, p.aside...)
		p.aside = nil
	}
	p.showing = want
	s.noteResumedLocked(s.info.Attention)
	s.noteGoneLocked()
	s.signalAttention()
	s.hub.Broadcast(proto.MustControl(attentionMessage(s.attentionLocked())))
	out.changed = true
}

// asideLocked keeps an attention change made while a request shows (I18):
// no other setter replaces or withdraws it. A question asked meanwhile is
// shown once the list is empty, its id the one the ask is told now; a
// withdrawal of one asked meanwhile, or of the question the request took
// the place of, takes it away at once. The caller holds s.mu.
func (s *Local) asideLocked(p *protocolWay, c asideChange) {
	if only := c.opt.only; only != "" && c.opt.asked == nil {
		kept := p.aside[:0]
		for _, a := range p.aside {
			if a.opt.id != only {
				kept = append(kept, a)
			}
		}
		p.aside = kept
		if p.under.ID == only {
			p.under = Attention{}
			s.forgetLocked(only)
		}
		if s.own.ID == only {
			s.dropOwnLocked(ChatLeftAgent)
		}
		return
	}
	if c.state == AttentionNeedsInput {
		c.opt.id = NewID()
		c.hasOpt = true
		if c.opt.asked != nil {
			*c.opt.asked = c.opt.id
			c.opt.asked = nil
		}
	}
	c.rules &^= spendToken
	p.aside = append(p.aside, c)
	if len(p.aside) > maxAside {
		// Past the bound the oldest change that is no question goes: a
		// question's id is its asker's already. Only questions kept: the
		// oldest of them.
		drop := 0
		for i, a := range p.aside {
			if a.state != AttentionNeedsInput {
				drop = i
				break
			}
		}
		p.aside = append(p.aside[:drop], p.aside[drop+1:]...)
	}
}

// removePermissionLocked takes r out of the list, its timer stopped, the
// next oldest shown. Its entry and input stay held (pinned) until the
// caller has written how it ended (unpinLocked): the ring never drops a
// request's entry before its end is in it. The caller holds s.mu.
func (s *Local) removePermissionLocked(p *protocolWay, r *openPermission, out *applied) {
	for i, o := range p.perms {
		if o == r {
			p.perms = append(p.perms[:i], p.perms[i+1:]...)
			break
		}
	}
	if r.stop != nil {
		r.stop()
	}
	s.showPermissionsLocked(p, out)
}

// unpinLocked makes r's entry and input droppable, its end written. The
// caller holds s.mu.
func (s *Local) unpinLocked(r *openPermission) { s.transcript.pin(r.seq, false) }

// strictCanonical is input's canonical JSON (numbers as written, objects'
// keys sorted, no insignificant space, no HTML escaping), false when input
// does not decode cleanly: not UTF-8, a lone surrogate escape, a key twice,
// not one JSON value. So a digest is only ever of one form.
func strictCanonical(input []byte) ([]byte, bool) {
	if !utf8.Valid(input) || loneSurrogate(input) {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(input))
	dec.UseNumber()
	v, err := strictValue(dec, 0)
	if err != nil {
		return nil, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, false
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if enc.Encode(v) != nil {
		return nil, false
	}
	return bytes.TrimSuffix(b.Bytes(), []byte{'\n'}), true
}

// StrictCanonical is strictCanonical, for a driver that judges a line or a
// value as the session does: false for what does not decode cleanly.
func StrictCanonical(input []byte) ([]byte, bool) { return strictCanonical(input) }

// holdsMembers says the canonical object whole holds every member of the
// canonical object part, each with the same value: a step input held in
// the input shown. False where either is no object.
func holdsMembers(whole, part []byte) bool {
	var w, p map[string]json.RawMessage
	if json.Unmarshal(whole, &w) != nil || json.Unmarshal(part, &p) != nil || w == nil || p == nil {
		return false
	}
	for k, v := range p {
		if got, ok := w[k]; !ok || !bytes.Equal(got, v) {
			return false
		}
	}
	return true
}

// KeysOnce says input, one JSON value, gives no object a key twice, its
// nesting within maxInputDepth.
func KeysOnce(input []byte) bool {
	dec := json.NewDecoder(bytes.NewReader(input))
	dec.UseNumber()
	_, err := strictValue(dec, 0)
	return err == nil
}

// maxInputDepth bounds the nesting of a request's input.
const maxInputDepth = 256

var errNotClean = errors.New("session: the input does not decode cleanly")

// strictValue reads one JSON value, refusing a key twice in an object.
func strictValue(dec *json.Decoder, depth int) (any, error) {
	if depth > maxInputDepth {
		return nil, errNotClean
	}
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			m := map[string]any{}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				k, ok := kt.(string)
				if !ok {
					return nil, errNotClean
				}
				if _, twice := m[k]; twice {
					return nil, errNotClean
				}
				v, err := strictValue(dec, depth+1)
				if err != nil {
					return nil, err
				}
				m[k] = v
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return m, nil
		case '[':
			l := []any{}
			for dec.More() {
				v, err := strictValue(dec, depth+1)
				if err != nil {
					return nil, err
				}
				l = append(l, v)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return l, nil
		}
		return nil, errNotClean
	}
	return tok, nil
}

// loneSurrogate reports whether input holds a \u escape of a surrogate
// that is not one half of a pair: a decoder would take it for U+FFFD.
func loneSurrogate(input []byte) bool {
	hexAt := func(i int) (rune, bool) {
		if i+6 > len(input) || input[i] != '\\' || input[i+1] != 'u' {
			return 0, false
		}
		var r rune
		for _, c := range input[i+2 : i+6] {
			switch {
			case c >= '0' && c <= '9':
				r = r<<4 | rune(c-'0')
			case c >= 'a' && c <= 'f':
				r = r<<4 | rune(c-'a'+10)
			case c >= 'A' && c <= 'F':
				r = r<<4 | rune(c-'A'+10)
			default:
				return 0, false
			}
		}
		return r, true
	}
	for i := 0; i < len(input); i++ {
		if input[i] != '\\' {
			continue
		}
		if i+1 < len(input) && input[i+1] != 'u' {
			i++
			continue
		}
		r, ok := hexAt(i)
		if !ok {
			continue
		}
		switch {
		case r >= 0xD800 && r <= 0xDBFF:
			lo, ok := hexAt(i + 6)
			if !ok || lo < 0xDC00 || lo > 0xDFFF {
				return true
			}
			i += 11
		case r >= 0xDC00 && r <= 0xDFFF:
			return true
		default:
			i += 5
		}
	}
	return false
}

// digestOf is SHA-256 over the tool's name, a newline and the canonical
// input, lowercase hex (inputDigest's, of an input already canonical).
func digestOf(tool string, canon []byte) string { return inputDigest(tool, canon) }

// flooredLocked is Conductor's floor (design 7): a file tool's path under
// the server's deny list, or a shell command whose text names a path of
// it as commandNamesDenied says. A command that computes a path (a
// variable, a cd, a script, a glob) is not caught: the floor does not
// promise it. The caller holds s.mu.
func (s *Local) flooredLocked(tool string, input []byte) bool {
	deny := s.fileDeny()
	if len(deny) == 0 {
		return false
	}
	var fields map[string]any
	if json.Unmarshal(input, &fields) != nil {
		return false
	}
	switch plainOf(tool) {
	case "command":
		// A command that names its own folder (Codex's) is run there: a
		// folder under the list is the list's.
		// Its line's relative words are judged from that folder too (made
		// absolute against the session's when it is relative).
		text := commandText(fields)
		if cwd, ok := fields["cwd"].(string); ok && cwd != "" && s.runsInDenied(text, cwd, deny) {
			return true
		}
		return commandNamesDenied(text, deny, s.info.Cwd)
	case "file", "read":
		// A change of several files (Codex's file change: its changes'
		// paths, and the root it asks to write under) is the list's when
		// any of them is.
		if changesDenied(fields, func(p string) bool { return s.pathDenied(p, deny) }) {
			return true
		}
		for _, k := range []string{"file_path", "notebook_path", "path", "pattern"} {
			v, ok := fields[k].(string)
			if !ok || v == "" {
				continue
			}
			if k == "pattern" {
				// A pattern is a path only for the tool whose pattern is
				// one (Glob): Grep's is a regular expression.
				if !strings.EqualFold(tool, "glob") {
					continue
				}
				// Up to its first wildcard, relative to the session's
				// folder when it is not absolute (pathDenied).
				v = literalPrefix(v)
				if v == "" {
					continue
				}
			}
			if s.pathDenied(v, deny) {
				return true
			}
		}
	}
	return false
}

// runsInDenied says a command run in the folder cwd reaches the deny list:
// the folder is under it, or the command line's relative words name a place
// of it from that folder (made absolute against the session's when it is
// relative), as the folder is spelled and as its links lead. One judgement
// for every driver whose call names the folder it runs in. The caller holds
// s.mu.
func (s *Local) runsInDenied(text, cwd string, deny []string) bool {
	if s.pathDenied(cwd, deny) {
		return true
	}
	from := filepath.Clean(cwd)
	if !filepath.IsAbs(from) {
		if s.info.Cwd == "" {
			return false
		}
		from = filepath.Join(s.info.Cwd, from)
	}
	if commandNamesDenied(text, deny, from) {
		return true
	}
	linked, ok := linksFirst(from)
	if !ok {
		return true
	}
	if real, err := evalExisting(linked); err == nil && real != from && commandNamesDenied(text, deny, real) {
		return true
	}
	return false
}

// callFolderKeys are the names under which an agent's call names the folder
// it runs in.
var callFolderKeys = []string{"cwd", "workdir", "directory", "dir", "working_directory", "workingDirectory", "working_dir"}

// Bounds of the walk of an in-stream call's strings (streamFloored): a call
// past one is refused (TooMuchToCheckWords).
const (
	// maxWalkStrings is the most strings a call's walk judges.
	maxWalkStrings = 4096
	// maxWalkPath is the longest string judged as a path as written (the
	// system opens no longer one, PATH_MAX): a longer one is judged by its
	// cleaned letters when they are within it, else as words alone.
	maxWalkPath = 4096
	// maxLinkSteps is the most parts linksFirst walks, its links' own parts
	// counted.
	maxLinkSteps = 8192
)

// streamFloored is the floor's walk of a call that came in an agent's
// stream: a call whose input holds its raw input, its locations, its
// content or its title (an ACP agent's tool call: rawInput, locations,
// content's diffs, title) names a place of the deny list anywhere in them,
// whatever the call's kind. Every string they hold but the text a file is
// to hold (writtenText) is judged as a command line's words, from the session's folder and from each folder the raw input says
// the call runs in (each folder judged once, before the walk: under the
// list, as it is spelled, and as its links lead), and, where it looks like a
// path, as a path; a file URI as its path. Past a bound (maxWalkStrings, a
// path's maxLinkSteps) the call is refused with TooMuchToCheckWords. The
// answer is the refusal's words, "" for none. It reads the session's
// folder, which does not change, and the deny list, computed at each call
// (it only grows), so the caller holds no lock: the walk is the driver's,
// before the session's lock is taken.
func (s *Local) streamFloored(input []byte) string {
	deny := s.fileDeny()
	if len(deny) == 0 {
		return ""
	}
	var fields map[string]any
	if json.Unmarshal(input, &fields) != nil {
		return ""
	}
	_, hasRaw := fields["rawInput"]
	_, hasLoc := fields["locations"]
	_, hasContent := fields["content"]
	_, hasTitle := fields["title"]
	if !hasRaw && !hasLoc && !hasContent && !hasTitle {
		return ""
	}
	// The folders the words are read from: the session's, and each the raw
	// input names, as spelled and as its links lead.
	bases := []string{s.info.Cwd}
	if raw, ok := fields["rawInput"].(map[string]any); ok {
		for _, k := range callFolderKeys {
			f, ok := raw[k].(string)
			if !ok || f == "" {
				continue
			}
			if denied, bounded := s.pathJudged(f, deny); bounded {
				return TooMuchToCheckWords
			} else if denied {
				return FloorWords
			}
			from := filepath.Clean(f)
			if !filepath.IsAbs(from) {
				if s.info.Cwd == "" {
					continue
				}
				from = filepath.Join(s.info.Cwd, from)
			}
			bases = append(bases, from)
			linked, ok := linksFirst(from)
			if !ok {
				return TooMuchToCheckWords
			}
			if real, err := evalExisting(linked); err == nil && real != from {
				bases = append(bases, real)
			}
		}
	}
	strs := 0
	why := ""
	var walk func(v any)
	walk = func(v any) {
		if why != "" {
			return
		}
		switch t := v.(type) {
		case string:
			if t == "" {
				return
			}
			if strs++; strs > maxWalkStrings {
				why = TooMuchToCheckWords
				return
			}
			for _, b := range bases {
				if commandNamesDenied(t, deny, b) {
					why = FloorWords
					return
				}
			}
			if p, ok := strings.CutPrefix(t, "file://"); ok {
				t = p
			}
			if looksLikePath(t) && len(t) > maxWalkPath {
				// Longer than the system opens as written: judged where a
				// writer that cleans it first opens it.
				t = filepath.Clean(t)
			}
			if len(t) <= maxWalkPath && looksLikePath(t) {
				if denied, bounded := s.pathJudged(t, deny); bounded {
					why = TooMuchToCheckWords
				} else if denied {
					why = FloorWords
				}
			}
		case []any:
			for _, x := range t {
				walk(x)
			}
		case map[string]any:
			for k, x := range t {
				if writtenText(k, x, t) {
					continue
				}
				walk(x)
			}
		}
	}
	for _, k := range []string{"rawInput", "locations", "content", "title"} {
		walk(fields[k])
	}
	return why
}

// writtenTextKeys name the text a call is to write (a diff's old and new
// text, an edit's strings, a file's text), never judged as words.
var writtenTextKeys = []string{"oldText", "newText", "old_string", "new_string", "old_str", "new_str", "file_text"}

// writtenText says the value v under the key k of the object m is text a
// file is to hold, or bytes, which the walk does not judge: a diff's
// oldText and newText and an edit's old and new strings, a write's content
// when it is a string, an embedded resource's text (an object with a uri),
// and a blob or data. What can name a place or a command is judged: a title,
// a location's path, a diff's path, a uri, a text block's text, the other
// values of the raw input.
func writtenText(k string, v any, m map[string]any) bool {
	if slices.Contains(writtenTextKeys, k) || k == "blob" || k == "data" {
		return true
	}
	if _, ok := v.(string); ok && k == "content" {
		return true
	}
	_, hasURI := m["uri"]
	return k == "text" && hasURI
}

// looksLikePath says a string may name a place: one line, with a slash, or
// starting with ~.
func looksLikePath(v string) bool {
	return !strings.ContainsAny(v, "\n\x00") && (strings.Contains(v, "/") || strings.HasPrefix(v, "~"))
}

// linksFirst is an absolute path with its links followed one part at a time
// before any ".." after them is applied, so that "link/../x" is the place
// the link's ".." reaches; parts that do not exist are kept as written. At
// most 40 links are followed; false past maxLinkSteps parts, its links'
// own counted (the caller floors the path).
func linksFirst(p string) (string, bool) {
	if !filepath.IsAbs(p) {
		return p, true
	}
	parts := strings.Split(p, string(filepath.Separator))
	cur := string(filepath.Separator)
	hops, steps := 0, 0
	for i := 0; i < len(parts); i++ {
		if steps++; steps > maxLinkSteps {
			return "", false
		}
		part := parts[i]
		switch part {
		case "", ".":
			continue
		case "..":
			cur = filepath.Dir(cur)
			continue
		}
		// cur is clean and part a plain name: joined without a Clean.
		next := cur + string(filepath.Separator) + part
		if cur == string(filepath.Separator) {
			next = cur + part
		}
		fi, err := os.Lstat(next)
		if err != nil || fi.Mode()&os.ModeSymlink == 0 || hops >= 40 {
			cur = next
			continue
		}
		target, err := os.Readlink(next)
		if err != nil {
			cur = next
			continue
		}
		hops++
		if !filepath.IsAbs(target) {
			// Joined as the system joins it, not cleaned by its letters: a
			// link inside the target is followed before the ".." after it.
			target = cur + string(filepath.Separator) + target
		}
		// The link's target, its own parts walked the same way, then the
		// rest.
		rest := append(strings.Split(target, string(filepath.Separator)), parts[i+1:]...)
		parts, i, cur = rest, -1, string(filepath.Separator)
	}
	return cur, true
}

// changesDenied says a file change's input names a path denied says is
// under the deny list: one of its changes' paths or the place it moves the
// file to, or the root it asks to write under.
func changesDenied(fields map[string]any, denied func(string) bool) bool {
	if root, ok := fields["grantRoot"].(string); ok && root != "" && denied(root) {
		return true
	}
	changes, _ := fields["changes"].([]any)
	for _, c := range changes {
		m, _ := c.(map[string]any)
		if p, ok := m["path"].(string); ok && p != "" && denied(p) {
			return true
		}
		kind, _ := m["kind"].(map[string]any)
		if p, ok := kind["move_path"].(string); ok && p != "" && denied(p) {
			return true
		}
	}
	return false
}

// commandText is a shell call's command line: Claude Code's "command",
// or an argv joined.
func commandText(fields map[string]any) string {
	for _, k := range []string{"command", "cmd"} {
		switch v := fields[k].(type) {
		case string:
			return v
		case []any:
			var parts []string
			for _, a := range v {
				if s, ok := a.(string); ok {
					parts = append(parts, s)
				}
			}
			return strings.Join(parts, " ")
		}
	}
	return ""
}

// literalPrefix is a glob pattern up to its first wildcard.
func literalPrefix(pattern string) string {
	if i := strings.IndexAny(pattern, "*?[{"); i >= 0 {
		pattern = pattern[:i]
	}
	return pattern
}

// pathDenied reports whether path, relative to the session's folder when it
// is not absolute, is under the deny list, its links followed; a path past
// the bound of its walk is denied too.
func (s *Local) pathDenied(path string, deny []string) bool {
	denied, bounded := s.pathJudged(path, deny)
	return denied || bounded
}

// pathJudged is pathDenied's judgement, bounded saying the path's walk went
// past maxLinkSteps (the path is not judged).
func (s *Local) pathJudged(path string, deny []string) (denied, bounded bool) {
	if strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(home, path[2:])
		}
	}
	if !filepath.IsAbs(path) {
		if s.info.Cwd == "" {
			return false, false
		}
		path = filepath.Join(s.info.Cwd, path)
	}
	// Its links followed before its "..", as the system follows them, and
	// as its letters read.
	linked, ok := linksFirst(path)
	if !ok {
		return false, true
	}
	if linked != filepath.Clean(path) {
		if insideAny(linked, deny) {
			return true, false
		}
		if real, err := evalExisting(linked); err == nil && insideAny(real, deny) {
			return true, false
		}
	}
	path = filepath.Clean(path)
	if real, err := evalExisting(path); err == nil && insideAny(real, deny) {
		return true, false
	}
	return insideAny(path, deny), false
}

// CommandNamesDenied reports whether a command's text names a path of the
// deny list, for conductor notify --protocol-floor, which knows no folder:
// commandNamesDenied with none.
func CommandNamesDenied(cmd string, deny []string) bool { return commandNamesDenied(cmd, deny, "") }

// commandNamesDenied is the floor's judgement of a shell command's text,
// and exactly this. The text is lowercased, a backslash before a newline
// taken out with the newline, then its quotes (' and ") and backslashes,
// and every "//" and "/./" made one "/". Then it names a path of the deny
// list when it holds the path as the list spells it, or with ~, $HOME or
// ${HOME} for the home folder before the rest, or, with cwd (the session's
// folder), the path relative to cwd where the path is inside it, as a word
// of its own: after the text's start, a space, a tab, a newline or one of
// =:(<>|;& (a leading ./ allowed), and before the text's end, a "/" or one
// of those. A name entry (dir/*name*) is named by a word holding name in a
// file name whose folder is dir: the word's part before that name spelt as
// dir is above, or, when dir is cwd, a word with no folder at all (a word
// that is only a search pattern for that name is taken for the file).
// Nothing else is judged a path: a variable other than HOME, a glob, a cd,
// a script, a path computed any other way, a path relative to another
// folder; such a call is asked like any other, or runs unasked in a yolo
// session.
func commandNamesDenied(cmd string, deny []string, cwd string) bool {
	if cmd == "" {
		return false
	}
	text := strings.ToLower(strings.NewReplacer("\\\n", "", `"`, "", "'", "", `\`, "").Replace(cmd))
	for {
		next := strings.ReplaceAll(strings.ReplaceAll(text, "/./", "/"), "//", "/")
		if next == text {
			break
		}
		text = next
	}
	const bounds = " \t\n=:(<>|;&"
	boundary := func(b byte) bool { return strings.IndexByte(bounds, b) >= 0 }
	home, _ := os.UserHomeDir()
	forms := func(p string) []string {
		out := []string{strings.ToLower(p)}
		if home != "" && home != "/" && (p == home || strings.HasPrefix(p, home+string(filepath.Separator))) {
			rest := strings.ToLower(strings.TrimPrefix(p, home))
			out = append(out, "~"+rest, "$home"+rest, "${home}"+rest)
		}
		return out
	}
	// relative is p relative to cwd, "" when p is cwd itself, and false
	// when there is no cwd or p is not inside it.
	relative := func(p string) (string, bool) {
		if cwd == "" {
			return "", false
		}
		r, err := filepath.Rel(cwd, p)
		if err != nil {
			return "", false
		}
		if r == "." {
			return "", true
		}
		if !filepath.IsLocal(r) {
			return "", false
		}
		return strings.ToLower(filepath.ToSlash(r)), true
	}
	// asWord says the text holds f as a word of its own (a leading ./
	// allowed).
	asWord := func(f string) bool {
		for i := 0; i < len(text); {
			j := strings.Index(text[i:], f)
			if j < 0 {
				return false
			}
			at, end := i+j, i+j+len(f)
			starts := at == 0 || boundary(text[at-1]) || strings.HasSuffix(text[:at], "./") && (at == 2 || boundary(text[at-3]))
			ends := end == len(text) || text[end] == '/' || boundary(text[end])
			if starts && ends {
				return true
			}
			i = at + 1
		}
		return false
	}
	names := func(p string) bool {
		for _, f := range forms(p) {
			if strings.Contains(text, f) {
				return true
			}
		}
		if r, ok := relative(p); ok && r != "" && asWord(r) {
			return true
		}
		return false
	}
	// words are the text's words, split at the boundaries.
	words := strings.FieldsFunc(text, func(r rune) bool { return r < 0x80 && boundary(byte(r)) })
	// namesEntry says a word names a file whose name holds core in dir.
	namesEntry := func(dir, core string) bool {
		dirs := forms(dir)
		rel, inside := relative(dir)
		for _, w := range words {
			start := 0
			for _, seg := range strings.SplitAfter(w, "/") {
				name := strings.TrimSuffix(seg, "/")
				if !strings.Contains(name, core) {
					start += len(seg)
					continue
				}
				folder := ""
				if start > 0 {
					folder = strings.TrimSuffix(w[:start], "/")
					if folder == "" {
						folder = "/"
					}
				}
				for strings.HasPrefix(folder, "./") {
					folder = folder[2:]
				}
				if folder == "." {
					folder = ""
				}
				if folder != "" && slices.Contains(dirs, folder) || inside && folder == rel {
					return true
				}
				break
			}
		}
		return false
	}
	for _, e := range deny {
		if e == "" {
			continue
		}
		base := filepath.Base(e)
		if len(base) > 2 && strings.HasPrefix(base, "*") && strings.HasSuffix(base, "*") {
			if core := strings.ToLower(strings.Trim(base, "*")); core != "" && namesEntry(filepath.Dir(e), core) {
				return true
			}
			continue
		}
		if names(e) {
			return true
		}
	}
	return false
}

// SummaryCutMark ends a request's summary that was cut: the mark a
// question's words cut to fit end with (shownWords).
const SummaryCutMark = "…"

// requestSummary is a request's summary: its input as compact JSON, its
// control characters dropped and every run of white space one space, then
// cut to MaxEntrySummary with SummaryCutMark at its end when cut, so a
// command padded with spaces never reads as all there is. The whole input
// is the request's part.
func requestSummary(input []byte) string {
	words := strings.Join(strings.Fields(strings.Map(dropControl, compactJSON(input))), " ")
	if len(words) <= MaxEntrySummary {
		return words
	}
	return cutAt(words, MaxEntrySummary-len(SummaryCutMark)) + SummaryCutMark
}
