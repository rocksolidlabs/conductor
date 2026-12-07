package session

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/catalog"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// The observation of a startup question's form (observeForm): a person's
// key written to a session that opens in Chat while Claude Code's question
// about a folder's tool servers is drawn is judged by it alone. It holds
// while that question is asked and unanswered, alone on a screen that is
// uncut and not the agent's prompt, in exactly one of its forms (its foot
// line below its heading), and still at the write's commit.

// toolsFormsQuestion is the built-in catalog's question about a folder's
// tool servers, its forms with it, as a session is started with it.
func toolsFormsQuestion(t *testing.T) StartupQuestion {
	t.Helper()
	claude, _ := catalog.Default().Get("claude")
	for _, q := range claude.Questions {
		if !q.InTerminal {
			continue
		}
		re, err := catalog.CompilePattern(q.Prompt)
		if err != nil {
			t.Fatal(err)
		}
		sq := StartupQuestion{Pattern: re, InTerminal: true}
		for _, f := range q.ActiveForms {
			foot, err := catalog.CompilePattern(f.Foot)
			if err != nil {
				t.Fatal(err)
			}
			form := ActiveForm{Foot: foot, Space: slices.Contains(f.Keys, catalog.KeySpace), Escape: slices.Contains(f.Keys, catalog.KeyEscape)}
			if f.Confirm != "" {
				if form.Confirm, err = catalog.CompilePattern(f.Confirm); err != nil {
					t.Fatal(err)
				}
			}
			sq.ActiveForms = append(sq.ActiveForms, form)
		}
		if len(sq.ActiveForms) != 2 {
			t.Fatalf("the question's forms: %+v", q.ActiveForms)
		}
		return sq
	}
	t.Fatal("no question about a folder's tool servers")
	return StartupQuestion{}
}

// formsAsked is a session of the question with its forms, opens saying it
// opens in Chat, a controller attached, the form screen drawn and asked.
func formsAsked(t *testing.T, opens bool, screen string) (*Local, *fakeProc, *Subscription) {
	t.Helper()
	s, p := toolsSession(t, opens, toolsFormsQuestion(t))
	sub, _ := openController(t, s)
	draw(t, s, p, screen)
	askedWith(t, s, map[string]string{toolsOneFrame: "New MCP", toolsSeveralFrame: "2 new MCP"}[screen])
	return s, p, sub
}

// writeKeys writes each of keys as a write of its own, each taken before
// the next.
func writeKeys(t *testing.T, s *Local, sub *Subscription, keys ...string) {
	t.Helper()
	for _, k := range keys {
		if err := s.Input(sub, []byte(k)); err != nil {
			t.Fatalf("%q: %v", k, err)
		}
		untilIdle(t, s)
	}
}

// keyName names keys in a test's name.
func keyName(keys string) string {
	return strings.NewReplacer("\x1b[A", "Up", "\x1b[B", "Down", "\r", "Enter", " ", "Space").Replace(keys)
}

// footRedrawn is output that draws the foot line of screen (its last row)
// again in place n times: as much as a form's redraws push its heading out
// of the output's tail.
func footRedrawn(screen string, n int) string {
	rows := strings.Split(screen, "\r\n")
	row := strconv.Itoa(len(rows))
	return strings.Repeat("\x1b["+row+";1H\x1b[2K"+rows[len(rows)-1], n)
}

// Each form answered with its keys, one a write: none is a write. The form
// for several takes Space, Down, Space, Down and Enter on "Enable selected";
// the form for one server Up and Enter.
func TestEachFormAnsweredWithItsKeysIsNoWrite(t *testing.T) {
	for screen, keys := range map[string][]string{
		toolsSeveralFrame: {" ", "\x1b[B", " ", "\x1b[B", "\r"},
		toolsOneFrame:     {"\x1b[A", "\r"},
	} {
		t.Run(keyName(strings.Join(keys, ",")), func(t *testing.T) {
			s, _, sub := formsAsked(t, true, screen)
			writeKeys(t, s, sub, keys...)
			if s.Written() || s.Exempted() != uint64(len(keys)) {
				t.Fatalf("written %v, exempted %d of %d", s.Written(), s.Exempted(), len(keys))
			}
		})
	}
}

// Space is a key of the form for several alone: on the form for one server
// it is a write.
func TestSpaceOnTheFormForOneServerIsAWrite(t *testing.T) {
	s, _, sub := formsAsked(t, true, toolsOneFrame)
	writeKeys(t, s, sub, " ")
	if !s.Written() {
		t.Fatal("Space on the form for one server was taken as an answer")
	}
}

// An Enter on "Enable selected" of the form for several answers the
// question (it consumes it): the key after it, the form drawn again and not
// asked anew, is a write.
func TestAKeyAfterAnEnterOnTheFormIsAWrite(t *testing.T) {
	s, p, sub := formsAsked(t, true, toolsSeveralFrame)
	draw(t, s, p, toolsSeveralConfirm)
	writeKeys(t, s, sub, "\r")
	if s.Written() {
		t.Fatal("the Enter was a write")
	}
	draw(t, s, p, toolsSeveralFrame)
	writeKeys(t, s, sub, "\x1b[B")
	if !s.Written() {
		t.Fatal("Down after the Enter was taken as an answer")
	}
}

// The form's redraws in place push its heading out of the output's tail;
// it is still on the screen, and its keys are still answers.
func TestTheFormOutlivesItsHeadingInTheTail(t *testing.T) {
	for _, keys := range [][]string{{" "}, {"\x1b[B"}, {" ", "\x1b[B", " ", "\x1b[B", "\r"}} {
		t.Run(keyName(strings.Join(keys, ",")), func(t *testing.T) {
			s, p, sub := formsAsked(t, true, toolsSeveralFrame)
			p.outW.Write([]byte(footRedrawn(toolsSeveralFrame, 30)))
			quietWatchers(t, s)
			if q, _, _ := s.startupShownOn(s.trust.Text()); q != nil {
				t.Fatal("the heading is still in the output's tail")
			}
			writeKeys(t, s, sub, keys...)
			if s.Written() {
				t.Fatal("a key on the form was a write")
			}
		})
	}
}

// What is no form: the heading with no foot line under it, the heading and
// its foot above the agent's prompt, the trust question's heading on the
// same screen in either order. Space, a digit and Down are writes there.
func TestWhatIsNoForm(t *testing.T) {
	heading := strings.SplitN(toolsSeveralFrame, "\r\n", 3)
	head := heading[0] + "\r\n" + heading[1]
	prompt := rule80 + "\r\n❯ \r\n" + rule80 + "\r\n  ? for shortcuts"
	for name, screen := range map[string]string{
		"the heading and a loading line":    head + "\r\n\r\n  Loading…",
		"above the agent's prompt":          head + "\r\n Space to select · Esc to reject all\r\n" + prompt,
		"the trust question above the form": " Is this a project you created or one you trust?\r\n" + toolsSeveralFrame,
		"the trust question under the form": toolsSeveralFrame + "\r\n Is this a project you created or one you trust?\r\n\r\n ❯ 1. No, exit",
	} {
		for _, key := range []string{" ", "1", "\x1b[B"} {
			t.Run(name+", "+keyName(key), func(t *testing.T) {
				s, p, sub := formsAsked(t, true, toolsSeveralFrame)
				draw(t, s, p, screen)
				quietWatchers(t, s)
				writeKeys(t, s, sub, key)
				if !s.Written() {
					t.Fatalf("%q was taken as an answer", key)
				}
			})
		}
	}
}

// The form drawn and not yet asked: every key is a write, Enter too.
func TestAKeyBeforeTheFormIsAskedIsAWrite(t *testing.T) {
	for _, key := range []string{" ", "\x1b[B", "\r"} {
		t.Run(keyName(key), func(t *testing.T) {
			s, p := toolsSession(t, true, toolsFormsQuestion(t))
			holdTrustLooks(t, s)
			sub, _ := openController(t, s)
			draw(t, s, p, toolsSeveralFrame)
			writeKeys(t, s, sub, key)
			if !s.Written() {
				t.Fatalf("%q before the ask was taken as an answer", key)
			}
		})
	}
}

// atCommit runs do once, on the writer's goroutine, as the next write is
// about to be accounted (beforeAccount): after the observation was made.
func atCommit(s *Local, do func()) {
	var once sync.Once
	hook := func() { once.Do(do) }
	s.beforeAccount.Store(&hook)
}

// Between the observation and the write's commit: output whose write to
// the screen has begun and whose feed has not finished, a resize, the
// question asked anew with another id. Each makes Space a write.
func TestAChangeBeforeTheCommitMakesTheKeyAWrite(t *testing.T) {
	t.Run("a feed held inside its write to the screen", func(t *testing.T) {
		s, p, sub := formsAsked(t, true, toolsSeveralFrame)
		reached, gate := make(chan struct{}), make(chan struct{})
		var once sync.Once
		s.asked.mu.Lock()
		s.asked.afterWrite = func() { once.Do(func() { close(reached); <-gate }) }
		s.asked.mu.Unlock()
		var release sync.Once
		t.Cleanup(func() { release.Do(func() { close(gate) }) })
		atCommit(s, func() {
			go p.outW.Write([]byte("\x1b[24;1H "))
			<-reached
		})
		writeKeys(t, s, sub, " ")
		written := s.Written()
		release.Do(func() { close(gate) })
		if !written {
			t.Fatal("Space was taken as an answer over a screen being changed")
		}
	})
	t.Run("a resize", func(t *testing.T) {
		s, _, sub := formsAsked(t, true, toolsSeveralFrame)
		atCommit(s, func() {
			if err := s.ResizeWith(sub, 100, 30, true); err != nil {
				t.Error(err)
			}
		})
		writeKeys(t, s, sub, " ")
		if !s.Written() {
			t.Fatal("Space was taken as an answer over a resize")
		}
	})
	t.Run("the question asked anew", func(t *testing.T) {
		s, _, sub := formsAsked(t, true, toolsSeveralFrame)
		atCommit(s, func() {
			s.mu.Lock()
			s.info.Attention.ID = NewID()
			s.mu.Unlock()
		})
		writeKeys(t, s, sub, " ")
		if !s.Written() {
			t.Fatal("Space was taken as an answer to an instance no longer shown")
		}
	})
}

// A window grown since the form was drawn shows it all (uncut), a row of
// it drawn again: Space is still an answer. Made narrower than its rule
// above the heading, cut though its heading and foot still read whole:
// Space is a write.
func TestAResizedForm(t *testing.T) {
	t.Run("grown, a row drawn again", func(t *testing.T) {
		s, p, sub := formsAsked(t, true, toolsSeveralFrame)
		if err := s.ResizeWith(sub, 100, 30, true); err != nil {
			t.Fatal(err)
		}
		p.outW.Write([]byte("\x1b[7;1H\x1b[2K  ❯ [ ] tools"))
		quietWatchers(t, s)
		writeKeys(t, s, sub, " ")
		if s.Written() {
			t.Fatal("Space on a grown window was a write")
		}
	})
	t.Run("shrunk so that its rule is cut", func(t *testing.T) {
		s, _, sub := formsAsked(t, true, toolsSeveralFrame)
		if err := s.ResizeWith(sub, 60, 24, true); err != nil {
			t.Fatal(err)
		}
		quietWatchers(t, s)
		if v := s.asked.Seen(); v.Uncut || !strings.Contains(v.Text, "2 new MCP servers found in this project") || !strings.Contains(v.Text, "Esc to reject all") {
			t.Fatalf("the screen shrunk: uncut %v, %q", v.Uncut, v.Text)
		}
		writeKeys(t, s, sub, " ")
		if !s.Written() {
			t.Fatal("Space on a cut screen was taken as an answer")
		}
	})
}

// A session that does not open in Chat makes no observation: Space on the
// form is a write, and a digit or Down is judged as before (exempt while
// the question is drawn).
func TestASessionNotOpeningInChatKeepsTheRuleItHad(t *testing.T) {
	s, _, sub := formsAsked(t, false, toolsSeveralFrame)
	writeKeys(t, s, sub, "\x1b[B")
	if s.Written() {
		t.Fatal("Down was a write")
	}
	writeKeys(t, s, sub, " ")
	if !s.Written() {
		t.Fatal("Space was taken as an answer")
	}
}

// A key judged by the observation of a form takes no more holds of the
// session's lock and no more readings of its screens than the same key
// took on the code before the observation (counted there with these same
// counters: the session's lock, s.mu, and the four screen watchers'
// readings), with the form's heading in the output's tail and pushed out of
// it, on a session that opens in Chat: the observation is made from the
// readings the write's path took already. An Enter's holds are not counted
// here: they vary from run to run, before and after alike, with what the
// watchers look at as the Enter lands.
func TestTheFormsKeysAddNoLockOrScreenRead(t *testing.T) {
	for _, c := range []struct {
		name         string
		keys         string
		evicted      bool
		locks, reads uint64
	}{
		{"Space", " ", false, 11, 8},
		{"Down", "\x1b[B", false, 11, 7},
		{"a byte Escape", "\x1b", false, 9, 8},
		{"Space, the heading out of the tail", " ", true, 11, 5},
		{"Down, the heading out of the tail", "\x1b[B", true, 11, 4},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, p, sub := formsAsked(t, true, toolsSeveralFrame)
			if c.evicted {
				p.outW.Write([]byte(footRedrawn(toolsSeveralFrame, 30)))
			}
			locks, reads := writeCost(t, s, sub, c.keys)
			if locks != c.locks || reads != c.reads {
				t.Fatalf("%d holds of the lock and %d readings, want %d and %d", locks, reads, c.locks, c.reads)
			}
		})
	}
}

// An Enter on a server's row of the form for several acts within the form
// and answers nothing, in every session: exempt where it opens in Chat,
// nothing consumed, the question still shown; the keys after it are judged
// as before. Down to "Enable selected" and Enter there answers it.
func TestAnEnterOnAServersRowAnswersNothing(t *testing.T) {
	for _, opens := range []bool{true, false} {
		t.Run(map[bool]string{true: "a session that opens in Chat", false: "a session in its terminal"}[opens], func(t *testing.T) {
			s, p, sub := formsAsked(t, opens, toolsSeveralFrame)
			att := s.Info().Attention
			writeKeys(t, s, sub, "\r")
			draw(t, s, p, toolsSeveralFrame)
			quietWatchers(t, s)
			s.mu.Lock()
			consumed, barrier := s.consumed == att.ID, s.startupKeyAnswered
			s.mu.Unlock()
			if consumed || barrier || s.Info().Attention.ID != att.ID || !startupAsked(s) {
				t.Fatalf("after Enter on a server's row: consumed %v, barrier %v, attention %+v", consumed, barrier, s.Info().Attention)
			}
			if opens && s.Written() {
				t.Fatal("the Enter on a server's row was a write")
			}
			writeKeys(t, s, sub, "\x1b[B", "\x1b[B")
			draw(t, s, p, toolsSeveralConfirm)
			writeKeys(t, s, sub, "\r")
			s.mu.Lock()
			consumed = s.consumed == att.ID
			s.mu.Unlock()
			if !consumed || opens && s.Written() {
				t.Fatalf("the confirming Enter: consumed %v, written %v", consumed, s.Written())
			}
		})
	}
}

// An Enter judged on a frame that does not yet show what the keys before
// it did is taken as an Enter that answers: the form may have moved to its
// confirming row meanwhile. With the program's output held (nothing drawn
// after the keys), Down, Down, Enter, Up: the Enter is exempt and consumes
// the question, the Up after it is a write, and no fresh move is admitted
// over it. With the output flowing (each key's frame drawn before the next
// key), an Enter on the confirming row answers, and one on a server's row
// answers nothing.
func TestAnEnterOnAFrameNotYetRedrawnAnswers(t *testing.T) {
	t.Run("the output held", func(t *testing.T) {
		s, p, sub := formsAsked(t, true, toolsSeveralFrame)
		att := s.Info().Attention
		writeKeys(t, s, sub, "\x1b[B", "\x1b[B", "\r")
		s.mu.Lock()
		consumed, barrier := s.consumed == att.ID, s.startupKeyAnswered
		s.mu.Unlock()
		if !consumed || !barrier || s.Written() {
			t.Fatalf("the Enter: consumed %v, barrier %v, written %v", consumed, barrier, s.Written())
		}
		writeKeys(t, s, sub, "\x1b[A")
		if !s.Written() {
			t.Fatal("the Up after the Enter was taken as an answer")
		}
		draw(t, s, p, claudePromptRow(""))
		f, ts := sessiontest.NewFakeProtocol(), &terminals{}
		ts.cleanup(t)
		if err := s.OpenFresh(s.ReadPrompt(), freshStarts(f, ts, nil)); !errors.Is(err, ErrNotAdmitted) || len(f.Calls()) != 0 {
			t.Fatalf("a fresh move over the Up: %v", err)
		}
	})
	t.Run("the output flowing, Enter on the confirming row", func(t *testing.T) {
		s, p, sub := formsAsked(t, true, toolsSeveralFrame)
		att := s.Info().Attention
		writeKeys(t, s, sub, "\x1b[B")
		draw(t, s, p, toolsSeveralFrame)
		writeKeys(t, s, sub, "\x1b[B")
		draw(t, s, p, toolsSeveralConfirm)
		writeKeys(t, s, sub, "\r")
		s.mu.Lock()
		consumed := s.consumed == att.ID
		s.mu.Unlock()
		if !consumed || s.Written() {
			t.Fatalf("consumed %v, written %v", consumed, s.Written())
		}
	})
	t.Run("the output flowing, Enter on a server's row", func(t *testing.T) {
		s, p, sub := formsAsked(t, true, toolsSeveralFrame)
		att := s.Info().Attention
		writeKeys(t, s, sub, "\x1b[B")
		draw(t, s, p, toolsSeveralFrame)
		writeKeys(t, s, sub, "\r")
		s.mu.Lock()
		consumed, barrier := s.consumed == att.ID, s.startupKeyAnswered
		s.mu.Unlock()
		if consumed || barrier || s.Written() {
			t.Fatalf("consumed %v, barrier %v, written %v", consumed, barrier, s.Written())
		}
	})
}
