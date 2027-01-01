package crew

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/rocksolidlabs/conductor/internal/catalog"
	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// A crew of Claude Code, Codex and Antigravity whose members start, and are
// told things later, with no key of a person's (#1302). The agents are played
// as they drew themselves in a terminal of 80 by 24 on 2026-12-22 (Claude Code
// 2.1.355, Codex 0.179.0, Antigravity 1.6.2).

// TakesPrompt answers a built launcher's agents by their recipes (PromptTaker).
func (f *fakeLauncher) TakesPrompt(agentID string) bool {
	a, _ := catalog.Default().Get(agentID)
	return f.built && len(a.Prompt.AtLaunch("")) > 0
}

// builtInOptions makes opts those of a session of spec's built-in agent.
func builtInOptions(t *testing.T, spec LaunchSpec, opts *session.Options) {
	a, ok := catalog.Default().Get(spec.AgentID)
	if !ok {
		t.Fatalf("no built-in %s", spec.AgentID)
	}
	if a.PromptShape != "" {
		opts.PromptShape = regexp.MustCompile(a.PromptShape)
	}
	if a.TrustPrompt != "" {
		opts.TrustPattern = regexp.MustCompile(a.TrustPrompt)
	}
	for _, q := range a.Questions {
		if q.Anytime && q.AnswersFromScreen && len(q.Answers) == 0 {
			opts.Questions = append(opts.Questions, session.StartupQuestion{Pattern: regexp.MustCompile(q.Prompt), Anytime: true, FromScreen: true})
		}
	}
	if a.Prompt != nil {
		opts.PromptMark, opts.PromptEmpty, opts.GivenPrompt = a.Prompt.Mark, a.Prompt.Empty, spec.Prompt
	}
}

// player plays an agent behind a member's session. It draws what is typed in
// its prompt's box, takes a box that holds something at an Enter, reports each
// turn as its hooks do, begins one by itself on a prompt given with its start,
// and while it asks a question takes every key as the question's.
type player struct {
	agent string
	l     *session.Local
	p     *sessiontest.FakeProc

	mu       sync.Mutex
	box      string
	asks     bool
	late     bool     // takes an Enter and shows nothing of it, until draw
	took     []string // the prompts it began a turn on
	answered string   // the keys its question took
}

// players makes fl's sessions the built-in agents', each played, by member;
// those named are late from their start.
func players(fl *fakeLauncher, late ...string) func(member string) *player {
	var mu sync.Mutex
	all := map[string]*player{}
	fl.built = true
	fl.onLaunch = func(member string, p *sessiontest.FakeProc, l *session.Local) {
		a := &player{agent: l.Info().AgentID, l: l, p: p, late: slices.Contains(late, member)}
		mu.Lock()
		all[member] = a
		mu.Unlock()
		a.draw()
		if given := l.GivenPrompt(); given != "" {
			// A turn takes an agent seconds: its end comes once the engine
			// has the session.
			boxUntil(10*time.Second, func() bool { _, _, ok := fl.engine.MemberOf(l.Info().ID); return ok })
			a.turn(given)
		}
		for {
			select {
			case b := <-p.Input:
				a.key(string(b))
			case <-p.Done():
				return
			}
		}
	}
	return func(member string) *player {
		mu.Lock()
		defer mu.Unlock()
		return all[member]
	}
}

func (a *player) turn(prompt string) {
	a.mu.Lock()
	a.took = append(a.took, prompt)
	a.mu.Unlock()
	if a.agent != "agy" {
		a.l.SetAttention(session.AttentionWorking, "", session.SourceAPI)
		a.l.SetAttention(session.AttentionDone, "READY", session.SourceAPI)
	}
}

func (a *player) key(k string) {
	a.mu.Lock()
	sent := ""
	switch {
	case a.asks:
		a.answered += k
	case k == "\r":
		sent, a.box = a.box, ""
	default:
		a.box += k
	}
	late := a.late && sent != ""
	a.mu.Unlock()
	if late {
		a.mu.Lock()
		a.took = append(a.took, sent)
		a.mu.Unlock()
		return
	}
	a.draw()
	if sent != "" {
		a.turn(sent)
	}
}

// draw draws the agent as one frame: Claude Code shows seven rows of a longer
// box and scrolls its mark away; Codex's footer names a key only while its box
// is empty. It ends once the session shows the frame, as a turn of seconds
// does: a done that is there before its screen has its reminder held back.
func (a *player) draw() {
	a.mu.Lock()
	rule, above, box, asks := claudeRule, claudeRule, a.box, a.asks
	a.mu.Unlock()
	mark, footer := "❯", "  ⏵⏵ bypass permissions on (shift+tab to cycle)"
	switch a.agent {
	case "codex":
		mark, footer = "›", "  GPT-6.3-Astra low · /tmp/c2 · master · No changes"
		if box == "" {
			box, footer = "Ask Codex to do anything", footer+"\r\n  ← for agents · ? for shortcuts"
		}
	case "agy":
		mark, footer = ">", "? for shortcuts                                      auto · Gemini Carbon · high"
	}
	var rows []string
	for r := []rune(mark + " " + box); len(r) > 0; r = r[min(len(r), 78):] {
		rows = append(rows, string(r[:min(len(r), 78)]))
	}
	if a.agent == "claude" && len(rows) > 7 {
		rows, above = rows[len(rows)-7:], "─── ↑ 2 more "+strings.Repeat("─", 67)
	}
	screen := []string{"• READY", "", above, strings.Join(rows, "\r\n"), rule, footer}
	if asks {
		screen = []string{rule, " Bash command", "", "   ls", "", " Do you want to proceed?", " " + mark + " 1. Yes", "   2. No", "", " Esc to cancel"}
	}
	frame := strings.Join(screen, "\r\n")
	_ = a.p.Print("\x1b[?2026h\x1b[2J\x1b[H" + frame + "\x1b[?2026l")
	boxUntil(10*time.Second, func() bool {
		select {
		case <-a.p.Done():
			return true
		default:
			return strings.Contains(trimmed(a.l.ScreenLines(24)), trimmed(strings.Split(frame, "\r\n")))
		}
	})
}

// trimmed is the rows as one text, each without the blanks at its end.
func trimmed(rows []string) string {
	var b strings.Builder
	for _, r := range rows {
		b.WriteString(strings.TrimRight(r, " ") + "\n")
	}
	return b.String()
}

// ask shows the agent's permission question, an Enter its Yes, or takes it away.
func (a *player) ask(on bool) {
	a.mu.Lock()
	a.asks = on
	a.mu.Unlock()
	a.draw()
}

// said is what the agent began its turns on, and what its question was
// answered with.
func (a *player) said() (took []string, answered string) {
	if a == nil {
		return nil, ""
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.took), a.answered
}

// told waits until the member's agent has begun its n-th turn, and answers
// what it began it on.
func told(t *testing.T, e *Engine, runID string, of func(string) *player, member string, n int) string {
	t.Helper()
	boxUntil(30*time.Second, func() bool { took, _ := of(member).said(); return len(took) >= n })
	took, answered := of(member).said()
	if len(took) != n || answered != "" {
		r, _ := e.Get(runID)
		t.Fatalf("%s began its turns on %q and its question was answered %q, want %d turns: %+v", member, took, answered, n, r.Log)
	}
	return took[n-1]
}

// named reads the file a line names, as an agent in the folder dir finds it.
func named(t *testing.T, dir, line string) (file, text string) {
	t.Helper()
	file = regexp.MustCompile(`\S*\.conductor/[^\s:]+`).FindString(line)
	if !filepath.IsAbs(file) {
		file = filepath.Join(dir, file)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("the file %q names: %v", line, err)
	}
	return file, string(b)
}

// longBrief is a brief of the length the issue's crew had, on two rows.
var longBrief = "Build the part of $GOAL that is yours.\nIts plan is in /home/ann/plans/a-folder-of-some-length/the-plan-of-this-crew/plan.md; " +
	strings.Repeat("read it whole before you write anything, and ", 11) + "say when you are done."

// threeAgents is a member of each agent that takes its prompt at launch.
func threeAgents(prompt string) []Member {
	var out []Member
	for _, agent := range []string{"claude", "codex", "agy"} {
		m := immediate("my-"+agent, prompt)
		m.AgentID = agent
		out = append(out, m)
	}
	return out
}

// TestEveryMemberStartsOnItsBrief: a crew of the three agents, each member with
// a long brief, its members in one folder or each in a worktree: every agent
// begins its turn with nothing typed, on one line that names its own brief,
// whose file holds the brief as the crew has it with the goal in it. Neither
// the session's launch nor git's status shows the brief.
func TestEveryMemberStartsOnItsBrief(t *testing.T) {
	for _, isolation := range []string{IsolationNone, IsolationWorktree} {
		t.Run(isolation, func(t *testing.T) {
			dir := newRepo(t)
			e, fl := newEngine(t)
			of := players(fl)
			c := testCrew(threeAgents(longBrief)...)
			c.Cwd, c.Isolation = dir, isolation
			run, err := e.Launch(t.Context(), c)
			if err != nil {
				t.Fatal(err)
			}
			files := map[string]bool{}
			for _, m := range c.Members {
				line := told(t, e, run.ID, of, m.Name, 1)
				l, _ := fl.member(m.Name)
				file, text := named(t, l.Info().Cwd, line)
				if want := strings.Replace(longBrief, "$GOAL", c.Goal, 1) + "\n"; text != want || files[file] || !strings.HasPrefix(line, "Read "+l.Info().Cwd+"/.conductor/") {
					t.Errorf("%s was told %q, whose file holds %q", m.Name, line, text)
				}
				files[file] = true
				if st := waitStatus(t, e, run.ID, m.Name, MemberRunning, 5*time.Second); st.Err != "" {
					t.Errorf("%+v", st)
				}
				if got := runGit(t, l.Info().Cwd, "status", "--porcelain"); got != "" {
					t.Errorf("%s's folder: %q", m.Name, got)
				}
				if entries := crewEntries(l); len(entries) != 1 || entries[0].Message != line {
					t.Errorf("%s records %+v", m.Name, entries)
				}
				waitLogged(t, e, run.ID, "gave "+m.Name+" its prompt at its launch", 1, 5*time.Second)
			}
		})
	}
}

// TestABrakemanTurnStartsOnItsLine: a planner's or Brakeman's agent begins on
// its one line, which says where to read the request, with nothing typed and no
// file made in the folder it works in.
func TestABrakemanTurnStartsOnItsLine(t *testing.T) {
	for _, agent := range []string{"claude", "codex", "agy"} {
		t.Run(agent, func(t *testing.T) {
			e, fl := newEngine(t)
			of := players(fl)
			c := brakemanCrew()
			c.Cwd = t.TempDir()
			c.Members[0].AgentID, c.Members[0].Prompt = agent, `Brakeman request br-1 (plan): read it with the brakeman_request tool or "conductor brakeman request", and submit one brief.`
			run, release, err := e.LaunchNamedWith(t.Context(), c, "", LaunchOpts{Class: ClassBrakeman, Request: "br-1"})
			release()
			if err != nil {
				t.Fatal(err)
			}
			if line := told(t, e, run.ID, of, c.Members[0].Name, 1); line != c.Members[0].Prompt {
				t.Errorf("told %q", line)
			}
			waitLogged(t, e, run.ID, "gave brakeman its prompt at its launch", 1, 5*time.Second)
			if left, err := os.ReadDir(c.Cwd); err != nil || len(left) > 0 {
				t.Errorf("its folder holds %v, %v", left, err)
			}
		})
	}
}

// TestAHandoffReachesAMemberWhoseTurnIsOver: it is told one short line that
// says who wrote and names a file that holds the message, never the message,
// and takes it up with no key of a person's, each handoff once and in order.
func TestAHandoffReachesAMemberWhoseTurnIsOver(t *testing.T) {
	e, fl := newEngine(t)
	of := players(fl)
	c := testCrew(threeAgents("Plan it.")...)
	c.Cwd = t.TempDir()
	run, err := e.Launch(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	from, to := "my-agy", []string{"my-claude", "my-codex"}
	for _, m := range c.Members {
		told(t, e, run.ID, of, m.Name, 1)
	}
	lead, _ := fl.member(from)
	for i, message := range []string{strings.Repeat("the handlers are in ", 20) + "now", "and the docs"} {
		for _, name := range to {
			lead.Record(handoffEntry(name, message))
		}
		for _, name := range to {
			line := told(t, e, run.ID, of, name, i+2)
			if _, text := named(t, c.Cwd, line); text != "Handoff from my-agy: "+message+"\n" || !strings.HasPrefix(line, "Handoff from my-agy: read ") || utf8.RuneCountInString(line) > maxRowLine {
				t.Errorf("%s was told %q, whose file holds %q", name, line, text)
			}
			waitLogged(t, e, run.ID, "handoff delivered from my-agy to "+name, i+1, 5*time.Second)
		}
	}
}

// TestAHandoffWaitsForAQuestionAndForAPersonsWords: to a member that shows a
// question, or in whose box a person is typing, nothing is sent and nothing
// answered; it arrives once the question is gone, or the person has sent what
// they typed, with no change the session tells of.
func TestAHandoffWaitsForAQuestionAndForAPersonsWords(t *testing.T) {
	for _, agent := range []string{"claude", "codex", "agy"} {
		t.Run(agent, func(t *testing.T) {
			e, fl := newEngine(t)
			tries := make(chan struct{}, 1000)
			e.tried = func(string, bool) { tries <- struct{}{} }
			of := players(fl)
			c := testCrew(threeAgents("Plan it.")...)
			c.Cwd = t.TempDir()
			run, err := e.Launch(t.Context(), c)
			if err != nil {
				t.Fatal(err)
			}
			from, to := "my-claude", "my-"+agent
			if agent == "claude" {
				from = "my-codex"
			}
			for _, m := range c.Members {
				told(t, e, run.ID, of, m.Name, 1)
			}
			lead, _ := fl.member(from)
			l, _ := fl.member(to)
			screen := func(want string) {
				t.Helper()
				waitTrue(t, "the screen "+want, func() bool { return strings.Contains(strings.Join(l.ScreenLines(24), "\n"), want) })
			}
			// looked waits until the waiting handoff has been looked at twice.
			looked := func() {
				t.Helper()
				for range 2 {
					select {
					case <-tries:
					case <-time.After(30 * time.Second):
						t.Fatal("the waiting handoff is not looked at again")
					}
				}
			}

			of(to).ask(true)
			screen("Do you want to proceed?")
			lead.Record(handoffEntry(to, "first"))
			looked()
			told(t, e, run.ID, of, to, 1)
			of(to).ask(false)
			if _, text := named(t, c.Cwd, told(t, e, run.ID, of, to, 2)); text != "Handoff from "+from+": first\n" {
				t.Fatalf("after the question: %q", text)
			}
			waitLogged(t, e, run.ID, "handoff delivered from "+from+" to "+to, 1, 5*time.Second)

			sub, err := l.Attach("", session.RoleControl, "", 80, 24, nopSink{})
			if err != nil {
				t.Fatal(err)
			}
			if err := l.Input(sub, []byte("fix the bug")); err != nil {
				t.Fatal(err)
			}
			screen("fix the bug")
			for len(tries) > 0 {
				<-tries
			}
			lead.Record(handoffEntry(to, "second"))
			looked()
			told(t, e, run.ID, of, to, 2)
			if err := l.Input(sub, []byte("\r")); err != nil {
				t.Fatal(err)
			}
			waitTrue(t, "the handoff after the person's words", func() bool { took, _ := of(to).said(); return len(took) == 4 })
			took, _ := of(to).said()
			if _, text := named(t, c.Cwd, took[3]); took[2] != "fix the bug" || text != "Handoff from "+from+": second\n" {
				t.Fatalf("the member's turns: %q", took)
			}
		})
	}
}

// TestALineTakenLateIsNotTypedAgain: an agent that takes the line's Enter and
// draws nothing of it, nor says so, past the wait for it has the line once: it
// is delivered when its prompt shows without it, and the handoff waiting behind
// it comes then, with nothing else happening in the session.
func TestALineTakenLateIsNotTypedAgain(t *testing.T) {
	e, fl := newEngine(t)
	fl.confirmWait = 50 * time.Millisecond
	tries := make(chan struct{}, 1000)
	e.tried = func(string, bool) { tries <- struct{}{} }
	of := players(fl)
	c := testCrew(threeAgents("Plan it.")...)
	c.Cwd = t.TempDir()
	run, err := e.Launch(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range c.Members {
		told(t, e, run.ID, of, m.Name, 1)
	}
	lead, _ := fl.member("my-agy")
	for _, name := range []string{"my-claude", "my-codex"} {
		a := of(name)
		a.mu.Lock()
		a.late = true
		a.mu.Unlock()
		lead.Record(handoffEntry(name, "the handlers are in"))
		first := told(t, e, run.ID, of, name, 2)
		// Its Enter is written and its try over: not taken, for all it shows.
		<-tries
		lead.Record(handoffEntry(name, "and the docs"))
		if n := logCount(t, e, run.ID, "handoff delivered from my-agy to "+name); n != 0 {
			t.Fatalf("delivered %d times with nothing drawn", n)
		}
		a.mu.Lock()
		a.late = false
		a.mu.Unlock()
		a.draw()
		second := told(t, e, run.ID, of, name, 3)
		if _, text := named(t, c.Cwd, second); second == first || text != "Handoff from my-agy: and the docs\n" {
			t.Fatalf("%s was told %q, then %q, whose file holds %q", name, first, second, text)
		}
		waitLogged(t, e, run.ID, "handoff delivered from my-agy to "+name, 2, 10*time.Second)
	}
}

// TestAHandoffFollowsItsMembersFolder: a member whose folder was moved away,
// another put at its path, has its handoff's file in the folder its agent runs
// in, and nothing is written into the other.
func TestAHandoffFollowsItsMembersFolder(t *testing.T) {
	e, fl := newEngine(t)
	of := players(fl)
	c := testCrew(threeAgents("Plan it.")...)
	c.Cwd = filepath.Join(t.TempDir(), "work")
	if err := os.Mkdir(c.Cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	run, err := e.Launch(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range c.Members {
		told(t, e, run.ID, of, m.Name, 1)
	}
	moved := c.Cwd + "-moved"
	if err := errors.Join(os.Rename(c.Cwd, moved), os.Mkdir(c.Cwd, 0o755)); err != nil {
		t.Fatal(err)
	}
	lead, _ := fl.member("my-agy")
	lead.Record(handoffEntry("my-codex", "the handlers are in"))
	if _, text := named(t, moved, told(t, e, run.ID, of, "my-codex", 2)); text != "Handoff from my-agy: the handlers are in\n" {
		t.Errorf("the file holds %q", text)
	}
	if left, err := os.ReadDir(c.Cwd); err != nil || len(left) != 0 {
		t.Errorf("the folder put in its place holds %v (%v)", left, err)
	}
}

// TestAPromptIsGivenAtAStartAlone: a member whose conversation is resumed is
// not given its prompt again, one started anew is; and one whose brief cannot
// be written has it typed, as an agent with no recipe does.
func TestAPromptIsGivenAtAStartAlone(t *testing.T) {
	e, fl := newEngine(t)
	of := players(fl)
	c := testCrew(immediate("lead", "Plan it."))
	c.Cwd = t.TempDir()
	run, err := e.Launch(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	first := told(t, e, run.ID, of, "lead", 1)
	last := func() launchCall {
		fl.mu.Lock()
		defer fl.mu.Unlock()
		return fl.calls[len(fl.calls)-1]
	}
	for _, conversation := range []string{"conv-1", ""} {
		_, p := fl.member("lead")
		p.End(0)
		waitStatus(t, e, run.ID, "lead", MemberEnded, 5*time.Second)
		if _, err := e.ResumeMember(t.Context(), run.ID, "lead", conversation); err != nil {
			t.Fatal(err)
		}
		if call := last(); call.resume != conversation || (call.prompt == "") != (conversation != "") || conversation == "" && call.prompt != first {
			t.Fatalf("launched with %+v, the first time with %q", call, first)
		}
		waitStatus(t, e, run.ID, "lead", MemberRunning, 10*time.Second)
	}

	blocked := testCrew(immediate("lead", "Plan it."))
	blocked.Cwd = t.TempDir()
	writeFile(t, filepath.Join(blocked.Cwd, ".conductor"), "a file")
	of = players(fl)
	run, err = e.Launch(t.Context(), blocked)
	if err != nil {
		t.Fatal(err)
	}
	if call := last(); call.prompt != "" || logCount(t, e, run.ID, "lead's brief could not be written") != 1 {
		t.Fatalf("launched with %+v", call)
	}
	if got := told(t, e, run.ID, of, "lead", 1); got != "Plan it." {
		t.Fatalf("typed %q", got)
	}
}

// TestAGivenPromptsTurnStartsTheMembersAfterIt, and a member whose session
// ends before its agent reports a turn ends with the reason.
func TestAGivenPromptsTurnStartsTheMembersAfterIt(t *testing.T) {
	e, fl := newEngine(t)
	of := players(fl)
	next := after("tests", "Test it.", "lead")
	next.AgentID = "codex"
	c := testCrew(immediate("lead", "Plan it."), next)
	c.Cwd = t.TempDir()
	run, err := e.Launch(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	told(t, e, run.ID, of, "tests", 1)
	if n := logCount(t, e, run.ID, "lead is done: starting tests"); n != 1 {
		t.Fatalf("lead's turn started tests %d times", n)
	}

	fl.onLaunch = func(_ string, p *sessiontest.FakeProc, _ *session.Local) { p.End(1) }
	run, err = e.Launch(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	if st := waitMember(t, e, run.ID, "lead", func(m MemberState) bool { return m.Err != "" }); st.Status != MemberEnded || st.Err != "exited (exit 1) before its agent reported a turn" {
		t.Fatalf("%+v", st)
	}
}

// TestAnAttemptIsGivenItsTaskAndToldOfItsInbox: a managed run's attempt starts
// on its task's line, a message to it is one short line that names its inbox,
// and so is the reminder of a done with no result.
func TestAnAttemptIsGivenItsTaskAndToldOfItsInbox(t *testing.T) {
	dir := newRepo(t)
	e, fl, _ := managedEngine(t)
	of := players(fl)
	c := repoCrew(dir, work("build", "lead"), work("docs", "writer"))
	for i := range c.Members {
		c.Members[i].AgentID = "codex"
	}
	run := launchManaged(t, e, c)
	build := waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
	waitAttempt(t, e, run.ID, "docs", ledger.AttemptRunning)
	if _, err := e.SendMessage(context.Background(), build.Attempt.SessionID, "writer", strings.Repeat("the API is final ", 30)); err != nil {
		t.Fatal(err)
	}
	// Its first turn ended with no result: reminded of it, and told of the
	// message, in the order they came.
	waitTrue(t, "the reminder and the message", func() bool { took, _ := of("writer · docs #1").said(); return len(took) >= 3 })
	took, _ := of("writer · docs #1").said()
	slices.Sort(took[1:])
	if want := []string{taskLine(c.Tasks[1], 1), shortReminder, "Message from lead (#1): read your inbox (inbox_read)"}; !slices.Equal(took, want) {
		t.Fatalf("told %q, want %q", took, want)
	}
	waitMessages(t, e, run.ID, "delivered", func(ms []Message) bool { return len(ms) == 1 && ms[0].DeliveredAt != nil })
	stopRun(t, e, run.ID)
}

// TestAReminderTakenLateIsGivenOnce: an attempt whose agent takes the reminder
// of a done with no result and shows nothing of it in time is reminded, and
// the done of the reminder's own turn brings no other.
func TestAReminderTakenLateIsGivenOnce(t *testing.T) {
	dir := newRepo(t)
	e, fl, _ := managedEngine(t)
	fl.confirmWait = 50 * time.Millisecond
	const late = "writer · docs #1"
	of := players(fl, late)
	c := repoCrew(dir, work("build", "lead"), work("docs", "writer"))
	for i := range c.Members {
		c.Members[i].AgentID = "codex"
	}
	run := launchManaged(t, e, c)
	build := waitAttempt(t, e, run.ID, "build", ledger.AttemptRunning)
	waitAttempt(t, e, run.ID, "docs", ledger.AttemptRunning)
	told(t, e, run.ID, of, late, 2)
	waitLogged(t, e, run.ID, "task docs: writer reports done without a result; reminded once", 1, 10*time.Second)
	a := of(late)
	a.mu.Lock()
	a.late = false
	a.mu.Unlock()
	a.draw()
	a.l.SetAttention(session.AttentionWorking, "", session.SourceAPI)
	a.l.SetAttention(session.AttentionDone, "READY", session.SourceAPI)
	if _, err := e.SendMessage(context.Background(), build.Attempt.SessionID, "writer", "the API is final"); err != nil {
		t.Fatal(err)
	}
	if got := told(t, e, run.ID, of, late, 3); got != "Message from lead (#1): read your inbox (inbox_read)" {
		t.Fatalf("after its reminder it was told %q", got)
	}
	stopRun(t, e, run.ID)
}

// TestALineForARowFitsOne: with the longest name a member can have.
func TestALineForARowFitsOne(t *testing.T) {
	long := strings.Repeat("n", maxMemberName)
	for _, line := range []string{
		rowText("Handoff from ", long, ": read "+taskDir+"/2fc67656/9999.md"),
		rowText("Message from ", long, " (#9999): read your inbox (inbox_read)"),
		shortReminder,
	} {
		if n := utf8.RuneCountInString(line); n > maxRowLine || strings.Contains(line, "from :") {
			t.Errorf("%d characters: %q", n, line)
		}
	}
	if got := rowText("Handoff from ", "lead", ": read x"); got != "Handoff from lead: read x" {
		t.Errorf("%q", got)
	}
}
