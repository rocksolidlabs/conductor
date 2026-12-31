package api

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"github.com/rocksolidlabs/conductor/internal/dispatch"
)

// Work kept from New work's box (#1465): words and a folder become a
// ticket of the folder's project, which is made where there is none.
// Nothing is started.

const (
	// maxKeepBody bounds a keep's body: the words at a description's bound,
	// each character doubled by escaping, and room for the folder.
	maxKeepBody = 2*dispatch.MaxTicketDescription + 32<<10
	// maxKeepFree bounds the projects with no folder that are offered.
	maxKeepFree = 100
)

// keepProject is a project as the box shows it.
type keepProject struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

// keepAt is where work kept in a folder goes: its project, or where it has
// none the letters a new one gets and the live projects that name no folder.
type keepAt struct {
	Folder  string        `json:"folder"`
	Project *keepProject  `json:"project,omitempty"`
	Letters string        `json:"letters,omitempty"`
	Free    []keepProject `json:"free,omitempty"`
}

// handleDispatchKeepAt answers GET /api/dispatch/keep?folder=, the folder
// judged as a launch judges it, the default one when it is empty.
func (s *Server) handleDispatchKeepAt(w http.ResponseWriter, r *http.Request) {
	ds, ok := s.dispatchStore(w)
	if !ok {
		return
	}
	q, err := readQuery(r, "folder")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	folder, ok := pathQuery(w, url.Values(q), "folder")
	if !ok {
		return
	}
	cwd, err := s.resolveCwd(cmp.Or(folder, s.cfg.DefaultCwd))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_cwd", err.Error())
		return
	}
	at, err := s.keepAt(r.Context(), ds, cwd)
	if err != nil {
		s.dispatchError(w, "project", err)
		return
	}
	writeDispatch(w, http.StatusOK, at)
}

func (s *Server) keepAt(ctx context.Context, ds *dispatch.Store, cwd string) (keepAt, error) {
	at := keepAt{Folder: cwd}
	key, err := s.projectAt(ctx, ds, cwd)
	if err != nil {
		return at, err
	}
	if key != "" {
		pv, err := ds.Project(ctx, key)
		at.Project = &keepProject{key, pv.Project.Name}
		return at, err
	}
	first := projectKeyOf(folderProjectName(cwd))
	for n := 1; at.Letters == "" && n <= 999; n++ {
		key := first
		if n > 1 {
			key += strconv.Itoa(n)
		}
		if _, err := ds.Project(ctx, key); errors.Is(err, dispatch.ErrNotFound) {
			at.Letters = key
		} else if err != nil {
			return at, err
		}
	}
	at.Free, err = freeProjects(ctx, ds)
	return at, err
}

// freeProjects is the live projects that name no folder, by key, at most
// maxKeepFree.
func freeProjects(ctx context.Context, ds *dispatch.Store) ([]keepProject, error) {
	folders, err := ds.ProjectFolders(ctx)
	if err != nil {
		return nil, err
	}
	has := map[string]bool{}
	for _, f := range folders {
		has[f.Key] = true
	}
	var free []keepProject
	for next := ""; ; {
		page, err := ds.Projects(ctx, false, 0, next)
		if err != nil {
			return nil, err
		}
		for _, p := range page.Projects {
			if !has[p.Key] && len(free) < maxKeepFree {
				free = append(free, keepProject{p.Key, p.Name})
			}
		}
		if next = page.Next; next == "" || len(free) == maxKeepFree {
			return free, nil
		}
	}
}

type keepBody struct {
	dispatchOp
	Folder  string `json:"folder"`
	Words   string `json:"words"`
	Letters string `json:"letters,omitempty"`
	Project string `json:"project,omitempty"`
}

// handleDispatchKeep answers POST /api/dispatch/keep: body {opId, byName?,
// folder, words, letters?, project?}, at most maxKeepBody; 201 {ticket:
// {key, title}, project: {key, made}}. The ticket is written under opId and
// what its project takes under ids derived from it, so the same press again
// makes nothing twice. The last launch's record then says keep.
func (s *Server) handleDispatchKeep(w http.ResponseWriter, r *http.Request) {
	ds, ok := s.dispatchWriter(w)
	if !ok {
		return
	}
	var body keepBody
	if !readOp(w, r, &body, &body.dispatchOp, maxKeepBody) {
		return
	}
	title, description := splitWords(body.Words)
	// What the store would refuse the ticket for is refused before its
	// project is made.
	switch {
	case title == "":
		writeError(w, http.StatusBadRequest, "invalid_request", "write what should be done first")
		return
	case len(description) > dispatch.MaxTicketDescription:
		writeError(w, http.StatusRequestEntityTooLarge, "bound", "the words are more than a ticket holds (64 KiB)")
		return
	case body.Letters != "" && !dispatch.ValidKey(body.Letters):
		writeError(w, http.StatusBadRequest, "invalid_request", "a key's letters are 2 to 6 capital letters or digits, a letter first")
		return
	case body.Project != "" && !dispatch.ValidKey(body.Project):
		writeError(w, http.StatusBadRequest, "invalid_request", "project is a project's key")
		return
	}
	cwd, err := s.resolveCwd(cmp.Or(body.Folder, s.cfg.DefaultCwd))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_cwd", err.Error())
		return
	}
	ctx, cancel := opContext(r)
	defer cancel()
	made := 0
	op := func() dispatch.Op {
		made++
		o := body.op(r)
		o.ID, o.ExpectedRev = dispatch.DerivedOpID(body.OpID, "project", strconv.Itoa(made)), 0
		return o
	}
	var key string
	if body.Project != "" {
		key, err = s.takeProject(ctx, ds, op, cwd, body.Project)
		made = 0
	} else {
		key, err = s.folderProject(ctx, ds, op, cwd, body.Letters)
	}
	if err != nil {
		s.formFailed(w, "project", err)
		return
	}
	own := body.op(r)
	own.ExpectedRev = 0
	rc, err := ds.CreateTicket(ctx, own, dispatch.NewTicket{Project: key, Title: title, Description: description})
	if err = refusedOp(rc, err); err != nil {
		s.formFailed(w, "ticket", err)
		return
	}
	s.noteKeep()
	writeDispatch(w, http.StatusCreated, map[string]any{
		"ticket":  map[string]any{"key": rc.Key, "title": title},
		"project": map[string]any{"key": key, "made": made > 0},
	})
}

// takeProject gives the live project key, which names no folder, the folder
// cwd; a project cwd is in already is that one, whatever was named.
func (s *Server) takeProject(ctx context.Context, ds *dispatch.Store, op func() dispatch.Op, cwd, key string) (string, error) {
	s.formed.making.Lock()
	defer s.formed.making.Unlock()
	if at, err := s.projectAt(ctx, ds, cwd); err != nil || at != "" {
		return at, err
	}
	pv, err := ds.Project(ctx, key)
	if err != nil {
		return "", err
	}
	if pv.Project.Cwd != "" {
		return "", &formRefused{dispatch.Receipt{Refusal: dispatch.RefusalInvalid, Error: key + " has a folder of its own already"}}
	}
	o := op()
	o.ExpectedRev = pv.Project.Rev
	rc, err := ds.EditProject(ctx, o, key, dispatch.ProjectEdit{Cwd: &cwd})
	return key, refusedOp(rc, err)
}

// splitWords is a ticket's name and description from the words written: the
// first line, and what follows it. A first line longer than a name may be is
// cut at a word for the name, and the description is all the words.
func splitWords(words string) (title, description string) {
	words = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, strings.ReplaceAll(words, "\r\n", "\n")))
	first, rest, _ := strings.Cut(words, "\n")
	title = strings.TrimSpace(strings.ReplaceAll(first, "\t", " "))
	rs := []rune(title)
	if len(rs) <= dispatch.MaxTicketTitle {
		return title, strings.TrimSpace(rest)
	}
	cut := string(rs[:dispatch.MaxTicketTitle])
	if i := strings.LastIndexByte(cut, ' '); i > 0 && rs[dispatch.MaxTicketTitle] != ' ' {
		cut = cut[:i]
	}
	return strings.TrimSpace(cut), words
}
