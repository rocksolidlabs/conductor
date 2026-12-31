package session

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/rocksolidlabs/conductor/internal/proto"
)

// Who answers a chat's permission request (docs/plans/chat-or-terminal.md,
// design 7, "Who may answer"): the operator alone, through
// permission_answer on the session's socket. Every other answer path
// refuses a permission request's question (ErrPermissionCard: Submit, an
// answer's keys or line, AnswerAs), and this one refuses every connection
// but the operator's own (ErrNotAnswerer).

// The words of a permission answer's refusals (the plan's, design 13).
const (
	NotAnswererWords  = "Only the person who runs this server can answer."
	StaleRequestWords = "This request changed or was answered."
	// OperatorDeniedWords are what the agent is told with the operator's
	// deny when the operator wrote no message of their own.
	OperatorDeniedWords = "The operator denied this call."
	// DeniedSayingWords is Claude Code's own sentence before what a person
	// said as they denied a call: the words of a deny alone it gives the
	// model as the call's result, and the model may take them for no more
	// than that (#1427). A line break and the words follow it.
	DeniedSayingWords = "The user doesn't want to proceed with this tool use. The tool use was rejected (eg. if it was a file edit, the new_string was NOT written to the file). To tell you how to proceed, the user said:"
)

var (
	// ErrNotAnswerer refuses a permission answer from anyone but the
	// operator: nothing is answered.
	ErrNotAnswerer error = &wayWords{NotAnswererWords}
	// ErrStaleRequest refuses a permission answer whose call, digest or
	// claim no longer matches the open request, or whose call has a
	// result: the request stays open.
	ErrStaleRequest error = &wayWords{StaleRequestWords}
)

// operatorAnswers says by is the operator's own connection: the
// workbench's, or an identity provider's principal holding admin
// (AttachOptions.Owner, with no link), as a controller. A link's viewer of
// any role, a decision link's, a relayed one, Brakeman and the agent have
// none.
func operatorAnswers(by *Subscription) bool {
	return by != nil && by.owner && by.LinkID == "" && by.Role == RoleControl
}

// operatorChatLocked says by is the operator's own chat connection
// (docs/plans/chat-or-terminal.md, I19): the operator's own connection
// (operatorAnswers), attached by the server's own viewer socket
// (AttachOptions.ViewerSocket), not quiet, on a session that is no crew
// member's. Only such a connection's typed line goes without the
// as-written mark, and only it is told so (Welcome.Expands, Way.Expands).
// A peer over the host link or a switchyard, a link of any role, a run's
// chat and Conductor itself never pass it. The caller holds s.mu.
func (s *Local) operatorChatLocked(by *Subscription) bool {
	return operatorAnswers(by) && by.viewerSocket && !by.quiet && s.info.Crew == nil
}

// AnswerPermission is the operator's answer to an open permission request
// (permission_answer): by must be the operator's own connection (the
// workbench's, or an identity provider's principal holding admin), every
// other answerer refused ErrNotAnswerer. It claims the request; then, at
// the hand-over, under the session's lock, checks that it is still open,
// that this claim holds it, that the call and digest are the request's, that
// a grant names the request's card digest (a deny or a question's answer
// may name none, or names it) and that the call has no result
// (ErrStaleRequest otherwise, the
// request left open); records who answered (the question's kept result, the entry's
// byName, an activity entry) before it hands the verdict over; and
// returns nil once the verdict was delivered (the POST's reply written, or
// the driver's Reply returned), the entry then allowed or denied. A
// verdict that could not be delivered is recorded withdrawn and answered
// ErrQuestionAnswered; so is a request answered, withdrawn or denied. A
// question that stands (standing.go) has no verdict: its answer is taken once
// it is queued as the next message (answerCardLocked).
func (s *Local) AnswerPermission(ctx context.Context, by *Subscription, a proto.PermissionAnswer) error {
	if s.Moving() {
		return ErrMoving
	}
	p := s.way.Load()
	if p == nil {
		return ErrNotProtocol
	}
	if !operatorAnswers(by) {
		return ErrNotAnswerer
	}
	if !a.Valid() {
		return ErrBadAnswer
	}
	// Each choice and the verdict it hands, written out whole: allow once
	// hands Allow; allow for the session hands Allow with ForSession, and
	// only to a request that offers it; deny hands a refusal that is the
	// person's (ByPerson) with their message, what they wrote a plan should do
	// differently, or OperatorDeniedWords. Every
	// close the session makes itself hands a refusal that is no person's. An
	// answer to a question hands Allow with the input that carries it.
	allowSession := a.Choice == proto.PermissionAllowSession
	allow := a.Choice == proto.PermissionAllowOnce || allowSession || a.Choice == proto.PermissionAnswerQuestion
	name := by.answerer()

	s.mu.Lock()
	r, err := s.matchLocked(p, a)
	if err != nil {
		out := s.closeNotAsShownLocked(p, r, err)
		s.mu.Unlock()
		s.sendApplied(out)
		return err
	}
	if r.standing {
		// Answered by the next message, not by a verdict (standing.go).
		var out applied
		out.event = "question_answered"
		err := s.answerCardLocked(p, r, by, a, &out)
		s.mu.Unlock()
		s.sendApplied(out)
		return err
	}
	updated, ok := r.answerTo(a)
	if !ok {
		// Not a choice it offers: nothing claimed, the request left open.
		s.mu.Unlock()
		return ErrBadAnswer
	}
	if r.claim != 0 {
		s.mu.Unlock()
		return ErrQuestionAnswered
	}
	s.claimSeq++
	token := s.claimSeq
	r.claim = token
	s.mu.Unlock()
	if seam := s.permissionClaimed.Load(); seam != nil {
		(*seam)()
	}

	// The hand-over: the same checks, at the moment the verdict is handed.
	var out applied
	out.event = "permission_answered"
	s.mu.Lock()
	if err := func() error {
		if !s.listedLocked(p, r) || r.claim != token || p.stopping {
			// A stop under way answers every open request itself.
			return ErrQuestionAnswered
		}
		if _, err := s.matchLocked(p, a); err != nil {
			r.claim = 0
			return err
		}
		if allowSession && !r.offersSession {
			r.claim = 0
			return ErrBadAnswer
		}
		return nil
	}(); err != nil {
		closed := s.closeNotAsShownLocked(p, r, err)
		s.mu.Unlock()
		s.sendApplied(closed)
		return err
	}
	// Who answered, recorded first.
	s.keepResultLocked(r.question, &Answer{By: by.ID, ByName: name, At: time.Now().UTC(), Message: permissionWords(r.plain), ReqID: a.ReqID})
	s.reviseLocked(r.seq, func(e *TranscriptEntry) { e.ByName = oneLine(name, maxPromptName) }, &out)
	// No longer open: no end, bound or timer reaches it from here.
	s.removePermissionLocked(p, r, &out)
	r.handed = true
	if words := typedWords(r, a, allow); words != "" && r.call != "" {
		p.typed[r.call] = typedCall{digest: r.stepDigest, words: words}
	}
	d := p.driver
	s.mu.Unlock()
	s.sendApplied(out)
	// A call's answer is recorded as it is handed, as before; a server's
	// request's and an answer for the session only once it was written
	// (deliveredWords): nothing says what was not delivered.
	later := r.kind == PermissionServer || allowSession
	if !later {
		how := "Denied: " + permissionWords(r.plain)
		switch {
		case r.ask != nil && allow:
			how = answeredQuestionWords
		case r.ask != nil:
			how = "Denied the agent's question."
		case r.plain == plainPlan && allow:
			how = "Approved the agent's plan."
		case r.plain == plainPlan:
			how = "Sent the agent's plan back."
		case allow:
			how = "Allowed once: " + permissionWords(r.plain)
		}
		s.RecordServer(ActivityEntry{Type: ActivityInput, By: by.ID, ByName: name, Message: how})
	}

	v := Verdict{Allow: allow, ForSession: allowSession, UpdatedInput: updated}
	if !allow {
		v.ByPerson = true
		v.Message = CleanMessage(a.Message)
		v.OwnWords = v.Message != "" && r.plain != plainPlan
		if a.Revise != "" {
			// What a plan should do differently, word for word.
			v.Message = a.Revise
		}
		if v.Message == "" {
			v.Message = OperatorDeniedWords
		}
	}
	if r.held != nil {
		r.held.verdict <- heldVerdict{v: v, operator: true, picked: a.Pick}
		select {
		case <-r.held.done:
		case <-ctx.Done():
			return ctx.Err()
		}
		s.mu.Lock()
		delivered := r.held.delivered
		s.mu.Unlock()
		if !delivered {
			return ErrQuestionAnswered
		}
		return nil
	}
	rctx, cancel := context.WithTimeout(ctx, s.opts.StopGrace+5*time.Second)
	err = d.Reply(rctx, r.ref, v)
	cancel()
	out = applied{event: "permission_delivered"}
	s.mu.Lock()
	state := PermissionDenied
	switch {
	case allowSession:
		state = PermissionAllowedSession
	case allow:
		state = PermissionAllowed
	}
	why := ""
	if err != nil {
		state = PermissionWithdrawn
		why = undeliveredWords(err)
		// Sent whichever way the session runs by now: an end of the chat
		// that cut the answer short may have moved it to its terminal.
		out.anyWay = true
	}
	s.reviseLocked(r.seq, func(e *TranscriptEntry) {
		e.State = state
		if err != nil {
			e.Why = why
		}
	}, &out)
	s.unpinLocked(r)
	s.mu.Unlock()
	s.sendApplied(out)
	if err != nil {
		s.RecordServer(ActivityEntry{Type: ActivityStatus, Message: NotDeliveredWords})
		return ErrQuestionAnswered
	}
	if later {
		s.RecordServer(ActivityEntry{Type: ActivityInput, By: by.ID, ByName: name, Message: deliveredWords(r, allow, allowSession)})
	}
	return nil
}

// undeliveredWords is what the card of an answer its driver did not write
// says: the driver's own sentence when the chat ended instead (an error
// that sends the session back to its terminal), else RequestLostWords.
func undeliveredWords(err error) string {
	var back backToTerminal
	if errors.As(err, &back) && back.BackToTerminal() {
		if w := cutAt(CleanMessage(err.Error()), MaxNoticeWords); w != "" {
			return w
		}
	}
	return RequestLostWords
}

// deliveredWords is the activity line of an answer written to a server's
// request or for the session: what was chosen, recorded once written.
func deliveredWords(r *openPermission, allow, allowSession bool) string {
	switch {
	case r.kind == PermissionServer && allow:
		return "Allowed a request from tool server " + r.server + "."
	case r.kind == PermissionServer:
		return "Denied a request from tool server " + r.server + "."
	case allowSession:
		return "Allowed for this chat: " + permissionWords(r.plain)
	}
	return "Denied: " + permissionWords(r.plain)
}

// errNotAsShown is ErrStaleRequest for a request whose call the session no
// longer holds as it was shown.
var errNotAsShown = fmt.Errorf("%w", ErrStaleRequest)

// closeNotAsShownLocked closes the open request r when err says its call
// is no longer held as it was shown: its card closes, the agent told no.
// The caller holds s.mu.
func (s *Local) closeNotAsShownLocked(p *protocolWay, r *openPermission, err error) applied {
	var out applied
	if r != nil && err == errNotAsShown && s.listedLocked(p, r) {
		out.event = "permission_withdrawn"
		s.closePermissionLocked(p, r, PermissionWithdrawn, StaleRequestWords, nil, &out)
	}
	return out
}

// matchLocked is the open request a answers, checked as the hand-over
// checks it: ErrQuestionAnswered when none is open by its question,
// ErrStaleRequest when its call or digest (the input shown's) differ, when
// it names a card digest that is not the request's card's, when it grants
// and names no card digest, or its call has a result; errNotAsShown when the session no longer holds the
// call announced as it was bound (its step's digest). The caller holds
// s.mu.
func (s *Local) matchLocked(p *protocolWay, a proto.PermissionAnswer) (*openPermission, error) {
	for _, r := range p.perms {
		if r.question != a.Question {
			continue
		}
		if a.Call != r.call || a.Sha256 != r.digest {
			return nil, ErrStaleRequest
		}
		// The card the page drew: the one the session made for this
		// request. An allow names it; a deny may name none, and so may the
		// answer to a question, whose page draws the entry's own words.
		if a.CardSha256 == "" && a.Choice != proto.PermissionDeny && a.Choice != proto.PermissionAnswerQuestion || a.CardSha256 != "" && a.CardSha256 != r.cardDigest {
			return nil, ErrStaleRequest
		}
		if r.call != "" && p.resulted[r.call] {
			return nil, ErrStaleRequest
		}
		// The call as it was shown: a call the session no longer holds, or
		// holds announced again with another input, is not the one asked
		// about.
		if t := p.tools[r.call]; r.call != "" && (t == nil || t.digest != r.stepDigest) {
			return r, errNotAsShown
		}
		return r, nil
	}
	return nil, ErrQuestionAnswered
}

// PermissionAnswerWord is the owner's word on the permission_answer reqID
// answered err: answer_ok when the verdict was delivered, else the error
// naming it (not_answerer, stale_request, question_answered, moving,
// not_protocol, bad_frame).
func PermissionAnswerWord(reqID string, err error) []byte {
	if err == nil {
		if !proto.ValidAnswerReqID(reqID) {
			reqID = ""
		}
		return proto.MustControl(proto.AnswerOK{T: proto.CtlAnswerOK, RequestID: reqID})
	}
	return chatWord(reqID, err)
}
