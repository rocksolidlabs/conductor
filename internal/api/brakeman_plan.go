package api

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/rocksolidlabs/conductor/internal/agents"
	"github.com/rocksolidlabs/conductor/internal/brakeman"
	"github.com/rocksolidlabs/conductor/internal/capacity"
	"github.com/rocksolidlabs/conductor/internal/crew"
	"github.com/rocksolidlabs/conductor/internal/dispatch"
)

// A plan request (#1333): Start on a ticket with no approved plan has one
// drafted from the project's code. Its turn is a Brakeman turn with a
// configuration of its own, made here from the one saved: it runs in the
// project's folder, in its agent's read-only mode as every turn does, sees
// that project's tickets and nothing else of Conductor's records, and may
// submit its draft and nothing more. Where Brakeman is off, or may not see
// or draft for the ticket, the builder's agent stands in for it, or another
// where that one cannot write a plan (the request's Planner), under the same
// configuration.

// planReadWait bounds the reads of a plan request's project.
const planReadWait = 10 * time.Second

// errNoPlanFolder is a plan request whose ticket's project or folder cannot
// be read.
var errNoPlanFolder = errors.New("the ticket's project folder could not be read")

// configFor is the configuration req's turn runs and reads under: the one
// saved, or for a plan request the plan's own made of it.
func (d *brakemanDesk) configFor(req brakeman.Request) (brakeman.Config, error) {
	cfg, err := d.st.Config()
	if err != nil || req.Kind != brakeman.KindPlan {
		return cfg, err
	}
	project, cwd, err := d.planFolder(req)
	if err != nil {
		return brakeman.Config{}, err
	}
	return d.planConfig(cfg, req.Planner, project, cwd), nil
}

// planFolder is the project of the ticket a plan request is about, and the
// folder its plan is read from: the one a run of its plan works in
// (planCwd), resolved as a session's is.
func (d *brakemanDesk) planFolder(req brakeman.Request) (project, cwd string, err error) {
	if len(req.Subjects) != 1 || d.s.dispatch == nil {
		return "", "", errNoPlanFolder
	}
	project, _, ok := dispatch.ParseKey(req.Subjects[0].Ticket)
	if !ok {
		return "", "", errNoPlanFolder
	}
	ctx, cancel := context.WithTimeout(context.Background(), planReadWait)
	defer cancel()
	if _, err := d.s.dispatch.Ticket(ctx, req.Subjects[0].Ticket); err != nil {
		return "", "", errors.Join(errNoPlanFolder, err)
	}
	pv, err := d.s.dispatch.Project(ctx, project)
	if err != nil {
		return "", "", errors.Join(errNoPlanFolder, err)
	}
	if cwd, err = d.s.resolveCwd(d.s.planCwd(pv, crew.Crew{})); err != nil {
		return "", "", errors.Join(errNoPlanFolder, err)
	}
	return project, cwd, nil
}

// plansFor reports whether Brakeman itself, under the saved configuration
// cfg, may draft the plan of a ticket of project, whose folder is cwd.
func plansFor(cfg brakeman.Config, project, cwd string) bool {
	return cfg.Enabled && cfg.Visibility.Dispatch && cfg.Permissions.Draft &&
		cfg.Scope.Admits(brakeman.ScopeItem{Kind: brakeman.ItemTicket, Project: project}) &&
		(len(cfg.Scope.Repos) == 0 || slices.ContainsFunc(cfg.Scope.Repos, func(r string) bool { return folderWithin(cwd, r) }))
}

// planConfig is the configuration of a plan's turn: cfg's budget and
// revision, the project and its folder alone, the tickets seen and a draft
// submitted, no proposal and no act. planner, when set, is the agent that
// stands in, on its own login and its own model; else the turn is
// Brakeman's, and sees and drafts nothing once cfg no longer lets it.
func (d *brakemanDesk) planConfig(cfg brakeman.Config, planner, project, cwd string) brakeman.Config {
	may := planner != "" || plansFor(cfg, project, cwd)
	out := cfg
	out.Cwd = cwd
	out.Scope = brakeman.Scope{Projects: []string{project}, Repos: []string{cwd}}
	out.Visibility = brakeman.Visibility{Dispatch: may}
	out.Permissions = brakeman.Permissions{Observe: true, Draft: may}
	if planner == "" {
		return out
	}
	out.Enabled, out.AgentID, out.Account, out.Model, out.AllowConductorTools = true, planner, "", "", false
	if a, ok := d.s.Catalog().Get(planner); ok {
		if ad, ok := agents.Get(a.Adapter); ok {
			out.AllowConductorTools = ad.AllowTools != nil
		}
	}
	return out
}

// planAsk settles who drafts the plan the request in asks for, under the
// saved configuration cfg: Brakeman where it may (no planner), else the
// agent in names. It answers the request as kept and its configuration, or
// the refusal; the caller holds admit.
func (d *brakemanDesk) planAsk(in brakeman.Request, cfg brakeman.Config) (brakeman.Request, brakeman.Config, *askAnswer) {
	project, cwd, err := d.planFolder(in)
	switch {
	case errors.Is(err, dispatch.ErrNotFound):
		return in, cfg, &askAnswer{status: http.StatusNotFound, code: "not_found", words: "no such ticket"}
	case err != nil:
		return in, cfg, &askAnswer{status: http.StatusConflict, code: "no_folder", words: "the project's folder could not be read: set the project's folder"}
	}
	if plansFor(cfg, project, cwd) {
		in.Planner = ""
	} else if in.Planner == "" {
		return in, cfg, &askAnswer{status: http.StatusConflict, code: "no_planner", words: "no agent that can write a plan is installed and signed in to its own login here"}
	}
	cfg = d.planConfig(cfg, in.Planner, project, cwd)
	if err := brakeman.Validate(cfg, brakemanFacts{s: d.s}); err != nil {
		words := err.Error()
		var inv *brakeman.Invalid
		if errors.As(err, &inv) {
			words = inv.Why
		}
		// planner looked for another agent before it named one that cannot.
		if _, known := d.s.Catalog().Get(in.Planner); known && inv != nil && inv.Field == "agentId" {
			words = "no agent that is installed and signed in here can write a plan: " + words
		}
		return in, cfg, &askAnswer{status: http.StatusConflict, code: "no_planner", words: words}
	}
	return in, cfg, nil
}

// planner is the agent that would stand in for Brakeman on the ticket key:
// the one asked for, else the ready-made crew's builder (startAgents). Not
// every agent that builds can write a plan (brakeman.RefusedAgent), and a plan's
// turn is on its agent's own login (planConfig): where that one cannot, the
// crew's checker does, else the first that can. When none can it is the one
// asked for, which says why, but "" where that one only is not installed or is
// signed out, or none can be told. It is read before admission, never under its
// lock.
func (s *Server) planner(ctx context.Context, asked, checker, key string) string {
	if asked == "" && s.dispatch != nil {
		project, _, _ := dispatch.ParseKey(key)
		if pv, err := s.dispatch.Project(ctx, project); err == nil {
			asked = s.startAgents(ctx, pv, "").Builder
		}
	}
	a, known := s.Catalog().Get(asked)
	if !known {
		return asked
	}
	var able []string
	for _, a := range s.startable(ctx, capacity.DefaultID) {
		if brakeman.RefusedAgent(a.ID, brakemanFacts{s: s}) == "" {
			able = append(able, a.ID)
		}
	}
	for _, id := range append([]string{asked, checker}, able...) {
		if slices.Contains(able, id) {
			return id
		}
	}
	here, told := s.installedFor(ctx, s.Catalog(), []crew.Member{{AgentID: asked}})(a.Command[0])
	if brakeman.RefusedAgent(asked, brakemanFacts{s: s}) == "" && (told && !here || s.signedOut(ctx, a, capacity.DefaultID)) {
		return ""
	}
	return asked
}

// turnName is the name a turn's session and run go by: Brakeman's, or, for
// one whose agent stands in for it, the plan it drafts.
func turnName(req brakeman.Request) string {
	if req.Planner != "" && len(req.Subjects) == 1 {
		return cmp.Or(req.Subjects[0].Ticket, "ticket") + " plan"
	}
	return "Brakeman"
}

// standsIn reports whether the request id is one a stand-in's turn answers,
// which runs whatever Brakeman's switch says.
func (d *brakemanDesk) standsIn(id string) bool {
	r, err := d.st.Get(id)
	return err == nil && r.Planner != ""
}
