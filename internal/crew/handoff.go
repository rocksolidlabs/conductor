package crew

import (
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/rocksolidlabs/conductor/internal/session"
)

// A handoff a member of a run reports (a session.ActivityHandoff entry) is
// typed into the member of the run it names, as one line, once that member
// runs and does not wait for input. One goroutine per member types the
// handoffs waiting for it (deliver). It looks again when the member's session
// records an entry (OnActivity), changes (OnChange: a prompt cleared records
// no entry) or the member starts running, and, for a short line entered by its
// row (rowLine), every rowLook as well.

// maxHandoffs bounds the handoffs waiting for a member: another drops the
// oldest.
const maxHandoffs = 10

// handoff is a handoff waiting to be typed into a member: from names the
// member that reported it, text is the line typed, less its carriage return,
// and line the short one typed in its place where the member's agent takes
// one (rowLine), once it is made: every look for it is for that line. typed is
// set once its text was written, and pressed once its Enter was: it is never typed
// again from then on. queued is set once the run log says it waits.
type handoff struct {
	from, text, line       string
	typed, pressed, queued bool
	// seq is the message the handoff carries in a managed run (messages.go),
	// 0 for a legacy handoff: entered, the message is recorded delivered;
	// dropped, it waits for the recipient's next session.
	seq int64
	// job is the job whose end the line tells (job.go), nil for another line.
	job *job
}

// oneLine makes one line of what the engine types, a handoff's message or a
// role prompt: the session keeps line breaks and tabs in a message, a crew
// keeps them in a prompt as written, and a line break or a carriage return
// typed would end the line early. Each becomes one space, so the line is as
// long as the text.
var oneLine = strings.NewReplacer("\r", " ", "\n", " ", "\t", " ")

// handoffText is the line a handoff types, less its carriage return. The
// message is at most session.MaxAttentionMessage bytes, as the session that
// recorded it cleaned it, so the line fits what a session takes at once.
func handoffText(from, message string) string {
	return strings.TrimSpace("Handoff from " + from + ": " + oneLine.Replace(message))
}

// OnChange takes the changes of every server session, as the server's change
// hook hands them. The change of a member's session wakes the handoffs
// waiting for that member: a prompt cleared, by the agent or an admin,
// records no entry, only a change. A session outside the runs costs nothing.
// It also keeps the agent session the change carries on the member.
func (e *Engine) OnChange(info session.Info) {
	if info.Crew == nil {
		return
	}
	v, ok := e.bySession.Load(info.ID)
	if !ok {
		return
	}
	sm := v.(sessionMember)
	if info.AgentSession != nil {
		// Kept on the member, for a resume once the session has left the
		// server.
		e.mu.Lock()
		if sm.m.state.SessionID == info.ID {
			as := *info.AgentSession
			was := sm.m.state.AgentSession
			sm.m.state.AgentSession = &as
			if was == nil || *was != as {
				// A change of the run: its record follows the conversation
				// a resume from it would continue (the journal).
				sm.r.touch()
			}
		}
		e.mu.Unlock()
	}
	// A line typed after text that stood in the member's box: its reason
	// goes once the session no longer holds its turn for it (a person's
	// Enter in its terminal, its end).
	e.mu.Lock()
	textBefore := sm.m.state.TextBefore && sm.m.state.SessionID == info.ID
	e.mu.Unlock()
	if textBefore {
		if l, ok := e.lookup(info.ID); !ok || !l.EditHeld() {
			e.mu.Lock()
			sm.m.state.TextBefore = false
			e.mu.Unlock()
		}
	}
	if sm.a != nil && info.Attention.State == session.AttentionNone && info.Attention.Source == session.SourceInput {
		// An Enter took its done away, and only an agent that never says it
		// works is at work again by that alone. The session is asked again
		// under e.mu: told late, the turn the Enter began may have ended too.
		e.mu.Lock()
		if l, ok := e.lookup(info.ID); ok && !sm.a.saysWork && l.Info().Attention.State == session.AttentionNone {
			sm.r.wake(sm.a)
		}
		e.mu.Unlock()
	}
	sm.m.poke()
	// The last member's session ending finishes the run, whose record then
	// says what is not counted yet.
	if info.Status.Ended() {
		e.countTokens(sm.r, info)
		e.noteEnd(sm.r.id)
	}
}

// poke wakes the goroutine typing m's handoffs, if one runs. It takes no lock.
func (m *member) poke() {
	if !m.delivering.Load() {
		return
	}
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// handoff takes a handoff that from, a member of r, reports in entry: it
// waits for the member entry.To names and is typed into it (deliver). At most
// maxHandoffs wait for a member: another drops the oldest. A handoff to a name
// no member of r has, to from itself, or to a member with no session or whose
// session has ended, is only noted. A stopping run takes none. The caller
// holds e.mu; it reads the target's session, which never calls into the engine
// while it holds its lock.
func (e *Engine) handoff(r *run, from *member, entry session.ActivityEntry) {
	if r.stopping {
		return
	}
	to := r.member(entry.To)
	switch {
	case to == nil:
		r.note(session.ActivityError, "handoff to unknown member %s from %s", quote(entry.To), from.def.Name)
		return
	case to == from:
		r.note(session.ActivityError, "handoff to itself from %s", from.def.Name)
		return
	}
	var local *session.Local
	if to.state.SessionID != "" && to.state.Status != MemberEnded {
		if l, ok := e.lookup(to.state.SessionID); ok && !l.Info().Status.Ended() {
			local = l
		}
	}
	if local == nil {
		r.note(session.ActivityError, "handoff to a member that is not running, from %s to %s", from.def.Name, to.def.Name)
		return
	}
	if len(to.handoffs) >= maxHandoffs {
		r.dropOldest(to)
	}
	e.hand(r, to, local, handoff{from: from.def.Name, text: handoffText(from.def.Name, entry.Message)})
}

// hand queues h for the member to, whose session is l, and has it typed. The
// caller holds e.mu.
func (e *Engine) hand(r *run, to *member, l *session.Local, h handoff) {
	to.handoffs = append(to.handoffs, h)
	e.startDelivery(r, to, l)
}

// startDelivery has what waits for the member to typed into l, its session. The
// caller holds e.mu.
func (e *Engine) startDelivery(r *run, to *member, l *session.Local) {
	if to.delivering.Load() {
		to.poke()
		return
	}
	to.delivering.Store(true)
	r.deliveries.Add(1)
	go e.deliver(r, to, l)
}

// dropOldest drops the oldest handoff waiting for m, to make room. The caller
// holds e.mu.
func (r *run) dropOldest(m *member) {
	r.note(session.ActivityError, "handoff dropped from %s to %s: %d already waiting", m.handoffs[0].from, m.def.Name, maxHandoffs)
	m.handoffs = slices.Delete(m.handoffs, 0, 1)
}

// noteQueued notes, once each, the handoffs waiting for m that the log has
// not said wait, with why they wait. The caller holds e.mu.
func (r *run) noteQueued(m *member, why string) {
	for i := range m.handoffs {
		if h := &m.handoffs[i]; !h.queued {
			h.queued = true
			r.note(session.ActivityStatus, "handoff queued from %s to %s: %s %s", h.from, m.def.Name, m.def.Name, why)
		}
	}
}

// deliver submits the handoffs waiting for m into l, its session, in order,
// once m runs, one at a time with session.Local.Submit (UnlessWaiting: a
// paste, then Enter): a handoff l takes while it waits for input
// goes back to the head of the queue, and every handoff waiting is noted as
// queued. Otherwise it waits to be woken (poke). It ends once none waits;
// when the run stops, or l or m ends, the handoffs left are dropped, each
// noted. It never holds e.mu while it types.
func (e *Engine) deliver(r *run, m *member, l *session.Local) {
	defer r.deliveries.Done()
	for {
		e.mu.Lock()
		if len(m.handoffs) == 0 && len(m.answers) == 0 {
			m.stopDelivering()
			e.mu.Unlock()
			// Messages past the queue's room, if any, are queued now
			// (deliverMessages starts a delivery of its own for them).
			e.deliverMessages(r, m)
			return
		}
		why := ""
		switch {
		case r.ctx.Err() != nil:
			why = "the run is stopped"
		case m.state.Status == MemberEnded || isClosed(l.Ended()):
			why = m.def.Name + " is not running"
		}
		if why != "" {
			for _, h := range m.handoffs {
				if h.seq > 0 {
					// A message waits for the recipient's next session.
					r.unqueued(h.seq)
					continue
				}
				r.note(session.ActivityError, "handoff dropped from %s to %s: %s", h.from, m.def.Name, why)
			}
			for _, al := range m.answers {
				r.note(session.ActivityError, "decision %s's answer was not typed into %s: %s", al.d.id(), m.def.Name, why)
				if !al.notice {
					go e.lineEnded(r, al.d, ledgerUntyped, why)
				}
			}
			m.handoffs, m.answers = nil, nil
			m.stopDelivering()
			e.mu.Unlock()
			return
		}
		if m.state.Status != MemberRunning || (r.managed && !r.prompted(m)) {
			r.noteQueued(m, "has not had its prompt yet")
			e.mu.Unlock()
			waitWake(r, m, l, nil)
			continue
		}
		if len(m.answers) > 0 {
			// A decision's answer goes ahead of every handoff: the one whose
			// mirror is the question shown first, then the others in their
			// order, each typed past another decision's mirror
			// (decisions.go: nextAnswer, typeAnswer).
			e.mu.Unlock()
			if e.beforeAnswer != nil {
				e.beforeAnswer(m.def.Name)
			}
			if al, mirror := e.nextAnswer(r, m, l); al != nil {
				if e.afterLook != nil {
					e.afterLook(m.def.Name, mirror)
				}
				if e.typeAnswer(r, m, l, al, mirror) {
					waitWake(r, m, l, nil)
				}
			}
			continue
		}
		h := m.handoffs[0]
		m.handoffs = slices.Delete(m.handoffs, 0, 1)
		e.mu.Unlock()
		if h.seq > 0 && !e.typing(r, h.seq) {
			continue // not recorded: the message waits for the next delivery
		}

		row := l.TakesRow()
		if row && h.line == "" {
			h.line = e.rowLine(r, l, h)
			row = h.line != ""
		}
		text := h.text
		if row {
			text = h.line
		}
		typed := h // what the callback reads, while h goes on changing here
		res, err := l.Submit(r.ctx, session.Submission{Text: text, Row: row, Pressed: h.pressed, ByName: typedBy, UnlessWaiting: true, RunDelivered: r.delivers(), Hold: h.unlessMoot(), Finished: func(res session.SubmitResult, err error) {
			// A handoff accepted while the program took it slowly
			// (session.ErrSubmitPending) is told here how it ended, as
			// one that ends at once is below.
			e.mu.Lock()
			defer e.mu.Unlock()
			r.noteHandoffEnd(typed, m.def.Name, res, err)
			switch {
			case typed.seq > 0 && res.Entered:
				go e.delivered(r, typed.seq)
			case typed.seq > 0 && !res.Typed && !res.Unconfirmed:
				go e.untyped(r, typed.seq, gone(r, l, err))
			}
		}})
		if e.tried != nil {
			e.tried(m.def.Name, res.Typed)
		}
		// A short line not entered yet, typed or not, is looked at again.
		again := row && !res.Entered && (err == nil || errors.Is(err, session.ErrBoxHoldsText))
		h.typed, h.pressed = h.typed || res.Typed, h.pressed || row && res.Unconfirmed
		e.mu.Lock()
		switch {
		case errors.Is(err, session.ErrSubmitPending) && inChat(l):
			r.note(session.ActivityStatus, "handoff from %s to %s sent to %s's chat: it is delivered once its agent takes it", h.from, m.def.Name, m.def.Name)
		case errors.Is(err, session.ErrSubmitPending):
			r.note(session.ActivityStatus, "handoff from %s to %s waits for %s to take its input: it is entered once it has", h.from, m.def.Name, m.def.Name)
		case h.moot():
			// Its agent read meanwhile what it says (job.go).
			e.mu.Unlock()
			continue
		case err != nil && !res.Typed && !again:
			r.note(session.ActivityError, "handoff dropped from %s to %s: %v", h.from, m.def.Name, err)
			if h.seq > 0 {
				go e.untyped(r, h.seq, gone(r, l, err))
			}
		case err != nil && !again:
			r.note(session.ActivityError, "handoff from %s to %s typed without its Enter: %v", h.from, m.def.Name, err)
		case res.Entered:
			r.noteHandoff(h.from, m.def.Name)
			if h.seq > 0 {
				go e.delivered(r, h.seq)
			}
		case res.Typed && !again:
			// A question came up during the pause: the text waits in the
			// agent's input, and is never typed again.
			r.note(session.ActivityError, "handoff from %s to %s typed without its Enter: %s waits on a question; answer it, then press Enter in its terminal", h.from, m.def.Name, m.def.Name)
		default:
			// Waiting for input, or held back at a screen that is not its
			// agent's prompt: back to the head, the oldest again, typed at
			// the member's next activity.
			m.handoffs = slices.Insert(m.handoffs, 0, h)
			if len(m.handoffs) > maxHandoffs {
				r.dropOldest(m)
			}
			if err != nil {
				r.noteQueued(m, "has text in its prompt box")
			} else if res.Typed || h.pressed {
				r.noteQueued(m, "has not taken it yet")
			} else if res.NotAtPrompt {
				r.noteQueued(m, "shows a screen that is not its prompt")
			} else if inChat(l) {
				r.noteQueued(m, chatBusyWords)
			} else {
				r.noteQueued(m, "is waiting for input")
			}
		}
		e.mu.Unlock()
		if again {
			waitWake(r, m, l, time.After(rowLook))
		} else if err == nil && !res.Typed && !res.Entered {
			waitWake(r, m, l, nil)
		}
	}
}

// gone says the session l a line was not typed into is no longer one to
// type into: it ended, the submission said so, or the run is stopping. A
// message dropped so waits for the recipient's next session; one a live
// session refused is dropped as a handoff is, and noted.
func gone(r *run, l *session.Local, err error) bool {
	return isClosed(l.Ended()) || errors.Is(err, session.ErrSessionEnded) || r.ctx.Err() != nil
}

// noteHandoffEnd notes how the handoff h to the member named to ended once
// its submission, accepted while the program took it slowly, has finished:
// delivered with its Enter, typed without it, or not typed. The caller
// holds e.mu.
func (r *run) noteHandoffEnd(h handoff, to string, res session.SubmitResult, err error) {
	switch {
	case res.Entered:
		r.noteHandoff(h.from, to)
	case res.Unconfirmed:
		// Sent into a chat, its agent not saying it took it: never sent
		// again, its message left as it stands (neither delivered nor
		// untyped, so that nothing queues it again).
		r.note(session.ActivityError, "handoff from %s to %s sent, and its agent did not confirm taking it: it is never sent again", h.from, to)
	case !res.Typed:
		r.note(session.ActivityError, "handoff dropped from %s to %s: %v", h.from, to, err)
	case err != nil:
		r.note(session.ActivityError, "handoff from %s to %s typed without its Enter: %v", h.from, to, err)
	default:
		r.note(session.ActivityError, "handoff from %s to %s typed without its Enter: %s waits on a question; answer it, then press Enter in its terminal", h.from, to, to)
	}
}

// stopDelivering marks that no goroutine types m's handoffs any more, and
// forgets a wake meant for it. The caller holds e.mu.
func (m *member) stopDelivering() {
	m.delivering.Store(false)
	select {
	case <-m.wake:
	default:
	}
}

// waitWake waits until m's handoffs may go: a wake, the run stopping, l
// ending, or look, when it is not nil.
func waitWake(r *run, m *member, l *session.Local, look <-chan time.Time) {
	select {
	case <-r.ctx.Done():
	case <-l.Ended():
	case <-m.wake:
	case <-look:
	}
}

// isClosed reports whether c is closed, without waiting.
func isClosed(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}
