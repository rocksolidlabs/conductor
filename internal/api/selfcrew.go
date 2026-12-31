package api

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/rocksolidlabs/conductor/internal/catalog"
	"github.com/rocksolidlabs/conductor/internal/crew"
	"github.com/rocksolidlabs/conductor/internal/dispatch"
	"github.com/rocksolidlabs/conductor/internal/gitcli"
	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/store"
)

// A crew formed from a session (#1333): the agent says what the work is and
// when it is done, and the server makes it a ticket of the folder's project
// with a plan of the ready-made crew (dispatch_start.go), proposed. A person
// approves and starts it as any other. The session is no member of its run;
// it is told when a run of it has started and when one ends (formedCrew).

// selfCrewInput is the body of POST /api/sessions/{id}/crew.
type selfCrewInput struct {
	Title     string   `json:"title"`
	Wanted    string   `json:"wanted"`
	DoneLines []string `json:"doneLines"`
	Builder   string   `json:"builder"`
	Checker   string   `json:"checker"`
}

// oldCrewFields are the fields of the body before #1333: members without
// tasks, the session one of them.
var oldCrewFields = []string{"name", "goal", "members", "self", "isolation", "open"}

// oldCrewWords answer a body in that form.
const oldCrewWords = `a crew is formed from its work now, not from its members: send {"title": "...", "wanted": "what is wanted, in Markdown", "doneLines": ["what a person can try", "..."]}, and "builder" and "checker" (agents' ids) only to choose them. It becomes a ticket with a plan a person approves; you are not a member, and are told how it goes`

// ticket is the ticket the input asks for in the project, or the words that
// refuse it.
func (in selfCrewInput) ticket(project string) (dispatch.NewTicket, *apiError) {
	bad := func(format string, args ...any) (dispatch.NewTicket, *apiError) {
		return dispatch.NewTicket{}, newAPIError(http.StatusBadRequest, "invalid_request", fmt.Sprintf(format, args...))
	}
	tk := dispatch.NewTicket{Project: project, Title: strings.TrimSpace(in.Title), Description: in.Wanted, Status: dispatch.TicketReady}
	if tk.Title == "" {
		return bad("title is empty: say in one line what the work is")
	}
	if n := len(in.DoneLines); n == 0 || n > crew.MaxDoneLines {
		return bad("doneLines is 1 to %d lines, each something a person can try", crew.MaxDoneLines)
	}
	var b strings.Builder
	for i, line := range in.DoneLines {
		line = strings.Join(strings.Fields(line), " ")
		if line == "" {
			return bad("doneLines[%d] is empty", i)
		}
		fmt.Fprintf(&b, "%d. %s\n", i+1, line)
	}
	tk.Acceptance = strings.TrimSuffix(b.String(), "\n")
	// The store's own bounds, held here too: a refusal of its would leave
	// the project made for the ticket.
	switch {
	case utf8.RuneCountInString(tk.Title) > dispatch.MaxTicketTitle:
		return dispatch.NewTicket{}, newAPIError(http.StatusConflict, dispatch.RefusalBound, fmt.Sprintf("title is more than %d characters", dispatch.MaxTicketTitle))
	case len(tk.Description) > dispatch.MaxTicketDescription:
		return dispatch.NewTicket{}, newAPIError(http.StatusConflict, dispatch.RefusalBound, fmt.Sprintf("wanted is more than %d bytes", dispatch.MaxTicketDescription))
	case len(tk.Acceptance) > dispatch.MaxAcceptance:
		return dispatch.NewTicket{}, newAPIError(http.StatusConflict, dispatch.RefusalBound, fmt.Sprintf("doneLines are more than %d bytes", dispatch.MaxAcceptance))
	}
	return tk, nil
}

// handleSelfCrew forms a crew from the calling session: body {title, wanted?,
// doneLines, builder?, checker?}; 201 {ticket, project, plan, builder,
// checker, url}, the ticket's key and the plan's id, nothing started. The
// plan is based on the commit the session's folder is at. 400 old_form, with
// what to send instead, for a crew's members. A session of a comparison's
// run is answered 409 lane, and a chat that takes the operator's own lines
// alone (a Codex chat) 409 chat_no_crew, for it could not be told: whichever
// token asks, before anything is read or made.
func (s *Server) handleSelfCrew(w http.ResponseWriter, r *http.Request) {
	local, ok := s.selfSession(w, r)
	if !ok || brakemanCannot(w, local) {
		return
	}
	info := local.Info()
	if info.Crew != nil && info.Crew.Lane != nil {
		writeLaneClosed(w)
		return
	}
	if local.TakesOperatorOnly() {
		writeError(w, http.StatusConflict, "chat_no_crew", session.ChatNoCrewWords)
		return
	}
	var body json.RawMessage
	if err := decodeJSONLimit(w, r, &body, maxTicketBody); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(body, &fields)
	for _, f := range oldCrewFields {
		if _, old := fields[f]; old {
			writeError(w, http.StatusBadRequest, "old_form", oldCrewWords)
			return
		}
	}
	var in selfCrewInput
	if err := store.DecodeStrict(body, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	tk, aerr := in.ticket("")
	if aerr != nil {
		writeAPIError(w, aerr)
		return
	}
	if info = local.Info(); info.Status.Ended() {
		writeError(w, http.StatusConflict, "session_ended", "the session has ended")
		return
	}
	if _, _, inRun := s.runs.MemberOf(info.ID); inRun {
		writeError(w, http.StatusConflict, "in_a_run", "the session is a member of a run already: it forms no crew of its own")
		return
	}
	cat := s.Catalog()
	var named []crew.Member
	for _, id := range []string{in.Builder, in.Checker} {
		if id == catalog.ShellID {
			writeError(w, http.StatusBadRequest, "invalid_crew", "the shell is no agent: it neither builds nor checks")
			return
		}
		if id != "" {
			named = append(named, crew.Member{Name: id, AgentID: id})
		}
	}
	if err := checkLaunch(named, cat, s.installedFor(r.Context(), cat, named), s.identityFor(r.Context(), cat, named)); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_crew", err.Error())
		return
	}
	ds, ok := s.dispatchWriter(w)
	if !ok {
		return
	}
	ctx, cancel := opContext(r)
	defer cancel()
	if err := crew.CheckRepo(ctx, info.Cwd); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_crew", "this session's folder "+info.Cwd+": "+err.Error())
		return
	}
	base, words, err := planBase(ctx, info.Cwd, "")
	if err != nil {
		_, _ = s.gitFailed(w, "the base", err)
		return
	}
	if words != "" {
		writeError(w, http.StatusBadRequest, "invalid_crew", "this session's folder has no commit for a crew to start from: commit first")
		return
	}
	if !s.selfLimits.take(s.selfLimits.crews, info.ID, selfCrewsPerHour, time.Hour) {
		writeError(w, http.StatusTooManyRequests, "rate_limited", "this session has formed its crews for the hour")
		return
	}
	op := func() dispatch.Op { return dispatch.Op{Actor: agentActor(info.AgentID), ID: rand.Text()} }
	if tk.Project, err = s.folderProject(ctx, ds, op, info.Cwd, ""); err != nil {
		s.formFailed(w, "project", err)
		return
	}
	rc, err := ds.CreateTicket(ctx, op(), tk)
	if err = refusedOp(rc, err); err != nil {
		s.formFailed(w, "ticket", err)
		return
	}
	key, ticketID := rc.Key, rc.ID
	req := dispatch.PlanRequest{Base: base, Ready: &dispatch.PlanReady{Builder: in.Builder, Checker: in.Checker}}
	var builder, checker string
	pb, ok := s.planBody(ctx, w, ds, key, req, &planGuard{ready: func(c *crew.Crew) {
		s.asSession(c, local)
		builder, checker = c.Members[0].AgentID, c.Members[1].AgentID
	}}, false)
	if ok {
		rc, err = ds.ProposePlan(ctx, op(), key, req, pb)
		if err = refusedOp(rc, err); err != nil {
			s.formFailed(w, "plan revision", err)
			ok = false
		}
	}
	if !ok {
		// Answered. A ticket with no plan is not what was asked for.
		if del, err := ds.DeleteTicket(ctx, op(), key); refusedOp(del, err) != nil {
			s.log.Warn("a ticket whose plan was refused could not be deleted", "ticket", key, "err", err, "refusal", del.Error)
		}
		return
	}
	number := key[strings.LastIndexByte(key, '-')+1:]
	url := s.publicBase(r) + "/dispatch/" + tk.Project + "/" + number
	s.log.Info("crew planned from a session", "ticket", key, "plan", rc.ID, "session", info.ID)
	s.follow(ds, &formedCrew{ticket: ticketID, key: key, title: tk.Title, url: url, base: s.publicBase(r), local: local, wake: make(chan struct{}, 1)})
	// The workbench offers the ticket by this entry (web: plannedCrew).
	local.Record(session.ActivityEntry{Type: session.ActivityLink, Message: "planned " + key + " for a crew", URL: url})
	writeJSON(w, http.StatusCreated, map[string]any{"ticket": key, "project": tk.Project, "plan": rc.ID, "builder": builder, "checker": checker, "url": url})
}

// refusedOp is an operation's error, or its refusal as one.
func refusedOp(rc dispatch.Receipt, err error) error {
	if err == nil && rc.Status != dispatch.StatusDone {
		return &formRefused{rc}
	}
	return err
}

type formRefused struct{ rc dispatch.Receipt }

func (e *formRefused) Error() string { return cmp.Or(e.rc.Error, e.rc.Refusal) }

// formFailed answers what refused or failed the making of what.
func (s *Server) formFailed(w http.ResponseWriter, what string, err error) {
	var refused *formRefused
	if errors.As(err, &refused) {
		writeError(w, http.StatusConflict, refused.rc.Refusal, "the "+what+": "+refused.Error())
		return
	}
	s.dispatchError(w, what, err)
}

// asSession holds a ready-made crew to the session's own: its yolo choice,
// never the server's default, and its registered account for a member of its
// adapter, as a clone of the session takes it.
func (s *Server) asSession(c *crew.Crew, local *session.Local) {
	yolo, was := local.Info().Yolo, local.Launched()
	c.Yolo = &yolo
	if was.Account.Source != session.SourceAccount {
		return
	}
	for i := range c.Members {
		if a, ok := s.Catalog().Get(c.Members[i].AgentID); ok && a.Adapter == was.Adapter {
			c.Members[i].Account = was.Account.ID
		}
	}
}

// folderProject is the key of the project the folder cwd is in (projectAt);
// made when there is none, named for the folder, its key letters, or where
// none are given the first of projectKeyOf's that is free.
func (s *Server) folderProject(ctx context.Context, ds *dispatch.Store, op func() dispatch.Op, cwd, letters string) (string, error) {
	s.formed.making.Lock()
	defer s.formed.making.Unlock()
	if key, err := s.projectAt(ctx, ds, cwd); err != nil || key != "" {
		return key, err
	}
	name := folderProjectName(cwd)
	first := cmp.Or(letters, projectKeyOf(name))
	for n := 1; ; n++ {
		key := first
		if n > 1 {
			key += strconv.Itoa(n)
		}
		rc, err := ds.CreateProject(ctx, op(), dispatch.NewProject{Key: key, Name: cmp.Or(name, key), Cwd: cwd})
		if err == nil && rc.Refusal == dispatch.RefusalKeyTaken && letters == "" && n < 999 {
			continue
		}
		return key, refusedOp(rc, err)
	}
}

// projectAt is the key of the project the folder cwd is in: the one whose
// folder is cwd, or the nearest above it in the same repository; "" for
// none. Outside a repository only a project of cwd itself counts.
func (s *Server) projectAt(ctx context.Context, ds *dispatch.Store, cwd string) (string, error) {
	folders, err := ds.ProjectFolders(ctx)
	if err != nil {
		return "", err
	}
	_, repo, err := gitcli.RepoOf(ctx, cwd)
	if err != nil && !errors.Is(err, gitcli.ErrNotRepo) && !errors.Is(err, exec.ErrNotFound) {
		return "", err
	}
	key, nearest := "", ""
	for _, f := range folders {
		dir, err := s.resolveCwd(f.Cwd)
		if err != nil || !folderWithin(cwd, dir) || len(dir) <= len(nearest) {
			continue
		}
		if dir != cwd {
			if repo == "" {
				continue
			}
			if _, common, err := gitcli.RepoOf(ctx, dir); err != nil || common != repo {
				continue
			}
		}
		key, nearest = f.Key, dir
	}
	return key, nil
}

// folderProjectName is the name of a project made for the folder cwd.
func folderProjectName(cwd string) string {
	name := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == utf8.RuneError {
			return -1
		}
		return r
	}, filepath.Base(cwd))
	if r := []rune(name); len(r) > dispatch.MaxProjectName {
		name = string(r[:dispatch.MaxProjectName])
	}
	return name
}

// projectKeyOf is a project's key for a folder's name, at most three
// letters: its words' first, or its one word's; WRK where it has too few.
func projectKeyOf(name string) string {
	words := strings.FieldsFunc(strings.ToUpper(name), func(r rune) bool { return r < 'A' || r > 'Z' })
	key := ""
	if len(words) == 1 {
		key = words[0]
	}
	for _, w := range words {
		if len(words) > 1 {
			key += w[:1]
		}
	}
	if key = key[:min(len(key), 3)]; len(key) < 2 {
		return "WRK"
	}
	return key
}

// formedCrew is a crew formed from a session here, while the session runs:
// what it is told is one short line each time, which asks nothing of it and
// names nothing to read (#1358): each run launched from the ticket once it
// has started, each end of one, and its plan declined (every revision
// withdrawn, the ticket deleted). Nothing is said of an approval: a plan
// approved has started nothing. A server that ends ends its sessions, so
// nothing of this is kept.
type formedCrew struct {
	ticket, key, title, url, base string
	local                         *session.Local
	wake                          chan struct{}
	runs                          []crew.Run      // ended and not yet told, under formedCrews.mu
	shown                         map[string]bool // the ends its activity shows, its goroutine's
}

// formedCrews is the crews formed here, by their tickets' ids. Its zero
// value is ready to use.
type formedCrews struct {
	mu       sync.Mutex
	byTicket map[string]*formedCrew
	// making holds the making of a folder's project to one at a time.
	making sync.Mutex
}

// changed wakes what follows a ticket one of whose plan revisions or
// launches, or which itself, changed (dispatch.Store.OnChange).
func (f *formedCrews) changed(changes []dispatch.Change) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range changes {
		if fc := f.byTicket[c.Ticket]; fc != nil && (c.Entity == dispatch.EntityPlan || c.Entity == dispatch.EntityTicket || c.Entity == dispatch.EntityLaunch) {
			fc.poke()
		}
	}
}

// ended hands a run's end to what follows its ticket (crew.Engine.OnEnd).
func (f *formedCrews) ended(r crew.Run) {
	if r.Ticket == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if fc := f.byTicket[r.Ticket.ID]; fc != nil {
		fc.runs = append(fc.runs, r)
		fc.poke()
	}
}

func (fc *formedCrew) poke() {
	select {
	case fc.wake <- struct{}{}:
	default:
	}
}

// follow tells fc's session how its crew goes until the session ends or the
// server does.
func (s *Server) follow(ds *dispatch.Store, fc *formedCrew) {
	f := &s.formed
	f.mu.Lock()
	if f.byTicket == nil {
		f.byTicket = map[string]*formedCrew{}
	}
	f.byTicket[fc.ticket] = fc
	f.mu.Unlock()
	fc.poke() // what changed before it was followed
	s.track(func() {
		defer func() {
			f.mu.Lock()
			delete(f.byTicket, fc.ticket)
			f.mu.Unlock()
		}()
		plan, ends, started := "", map[string]bool{}, map[string]bool{}
		start := func(run string) {
			if !started[run] {
				started[run] = true
				s.tell(fc, formedLine(fc.key, "started: a builder and a checker are at work"), nil)
			}
		}
		for {
			select {
			case <-s.extCtx.Done():
				return
			case <-fc.local.Ended():
				return
			case <-fc.wake:
			}
			f.mu.Lock()
			runs := fc.runs
			fc.runs = nil
			f.mu.Unlock()
			// Started is said of a run the ledger holds, never of an approval.
			launches, err := ds.Launches(s.extCtx, fc.key, 0)
			if err != nil {
				s.log.Warn("the launches of a crew formed from a session could not be read", "ticket", fc.key, "err", err)
			}
			for _, l := range slices.Backward(launches) {
				if l.State == dispatch.LaunchStarted {
					start(l.RunID)
				}
			}
			now, err := s.formedPlan(s.extCtx, ds, fc)
			if err != nil {
				s.log.Warn("the plan of a crew formed from a session could not be read", "ticket", fc.key, "err", err)
			} else if now != plan {
				if plan = now; plan == "declined" {
					s.tell(fc, formedLine(fc.key, "declined: nothing was started, ask what to change"), nil)
				}
			}
			for _, r := range runs {
				if end := endOf(r); !ends[end] {
					ends[end] = true
					start(r.ID) // a run that ended had started
					s.tell(fc, formedLine(fc.key, "ended: "+endWhat(r)), &r)
				}
			}
		}
	})
}

// endOf names one end of a run: a run reopened ends again.
func endOf(r crew.Run) string {
	if r.FinishedAt != nil {
		return r.ID + r.FinishedAt.String()
	}
	return r.ID
}

// endWhat is a run's end in the few words of a line.
func endWhat(r crew.Run) string { return "run " + cmp.Or(r.Outcome, r.State) }

// showEnds shows in the activity of fc's session, once each, the end of the
// run told of now (nil for none) and of every run that has ended meanwhile:
// the session cannot take their lines yet.
func (s *Server) showEnds(fc *formedCrew, now *crew.Run) {
	s.formed.mu.Lock()
	ends := slices.Clone(fc.runs)
	s.formed.mu.Unlock()
	if now != nil {
		ends = slices.Insert(ends, 0, *now)
	}
	for _, r := range ends {
		if end := endOf(r); !fc.shown[end] {
			if fc.shown == nil {
				fc.shown = map[string]bool{}
			}
			fc.shown[end] = true
			fc.local.RecordServer(session.ActivityEntry{Type: session.ActivityLink, Message: fc.key + " " + endWhat(r), URL: fc.base + "/runs/" + r.ID})
		}
	}
}

// formedPlan is what became of fc's plan, approved or declined; "" while a
// revision waits for a person.
func (s *Server) formedPlan(ctx context.Context, ds *dispatch.Store, fc *formedCrew) (string, error) {
	tk, err := ds.Ticket(ctx, fc.key)
	if err != nil {
		return "", err
	}
	plans, err := ds.Plans(ctx, fc.key)
	if err != nil {
		return "", err
	}
	waits := false
	if tk.DeletedAt.IsZero() {
		for _, p := range plans {
			if p.State == dispatch.PlanApproved {
				return "approved", nil
			}
			waits = waits || p.State == dispatch.PlanProposed
		}
	}
	if waits {
		return "", nil
	}
	// Work a person started was not declined by what became of its plan
	// since: the run's end says how it went.
	if started, err := ds.Launches(ctx, fc.key, 1); err != nil || len(started) > 0 {
		return "", err
	}
	return "declined", nil
}

// formedLine is the line that tells a session what of its crew: with the
// longest key and what, one row of the prompt at 80 columns. It asks for
// nothing and names nothing to read.
func formedLine(key, what string) string {
	return "Conductor: " + key + " " + what
}

// tellLook is how often a line a session could not take yet is tried again.
const tellLook = time.Second

// tell submits the one short line to fc's session,
// entered by its row where the agent's prompt is known (Submission.Row,
// #1302): tried until it is taken, never while the session waits for a
// person's answer, and never typed twice. While the session cannot take it
// (a chat that takes the operator's own lines alone, a move between its
// ways), its activity shows end, the run's end the line tells of (nil for
// another line's), and any that comes meanwhile.
func (s *Server) tell(fc *formedCrew, line string, end *crew.Run) {
	pressed := false
	for {
		row := fc.local.TakesRow()
		res, err := fc.local.Submit(s.extCtx, session.Submission{Text: line, Row: row, Pressed: pressed, ByName: "crew", UnlessWaiting: true})
		// Its Enter written and not yet seen taken: never typed again.
		pressed = pressed || row && res.Unconfirmed
		_, notSent := session.NotSentWords(err)
		switch {
		case res.Entered, errors.Is(err, session.ErrSubmitPending):
			return
		case !res.Typed && (errors.Is(err, session.ErrOperatorOnly) || errors.Is(err, session.ErrMoving)):
		case err == nil && (row || !res.Typed), !res.Typed && (notSent || errors.Is(err, session.ErrBoxHoldsText)), row && errors.Is(err, session.ErrBoxHoldsText):
		default:
			s.log.Warn("a session was not told of its crew", "ticket", fc.key, "session", fc.local.Info().ID, "typed", res.Typed, "err", err)
			s.showEnds(fc, end)
			return
		}
		s.showEnds(fc, end)
		select {
		case <-s.extCtx.Done():
			return
		case <-fc.local.Ended():
			return
		case <-time.After(tellLook):
		}
	}
}
