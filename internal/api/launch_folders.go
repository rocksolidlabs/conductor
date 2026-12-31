package api

import (
	"net/http"
	"path/filepath"
	"strings"

	"github.com/rocksolidlabs/conductor/internal/journal"
	"github.com/rocksolidlabs/conductor/internal/session"
)

// maxLaunchFolders is how many folders GET /api/launch/folders answers.
const maxLaunchFolders = 5

// launchFolder is a folder a person started work in: where it is now, its
// last name, and the branch checked out there.
type launchFolder struct {
	Path   string `json:"path"`
	Name   string `json:"name"`
	Branch string `json:"branch,omitempty"`
}

// launchFolders is the folders a person last started a session of this
// server in, the last first, by the sessions' records. A crew member's
// folder, a Brakeman turn's and a run's worktree are no choice of theirs; one
// that is gone, that agents may not use now, or whose record is cut is not
// offered.
func (s *Server) launchFolders() ([]launchFolder, error) {
	folders := []launchFolder{}
	if s.sessionRecords == nil {
		return folders, nil
	}
	roots, seen := s.roots.list(), map[string]bool{}
	for after := ""; ; {
		page, err := s.sessionRecords.List(after, journal.MaxPage)
		if err != nil {
			return nil, err
		}
		for _, r := range page.Records {
			if r.Kind != string(session.KindServer) || r.Crew != nil || seen[r.Cwd] || inRunWorktree(r.Cwd) || journal.CwdMayBeCut(r.Cwd) {
				continue
			}
			seen[r.Cwd] = true
			real, err := resolveCwdIn(r.Cwd, roots)
			if err != nil || real != r.Cwd && seen[real] || inRunWorktree(real) {
				continue
			}
			seen[real] = true
			folders = append(folders, launchFolder{Path: real, Name: filepath.Base(real), Branch: session.GitBranch(real)})
			if len(folders) == maxLaunchFolders {
				return folders, nil
			}
		}
		if after = page.Next; after == "" {
			return folders, nil
		}
	}
}

// inRunWorktree reports whether dir is in a run's worktree, as the page's
// inRunWorktree (web/app/utils/clone.ts) tells it.
func inRunWorktree(dir string) bool {
	return strings.Contains(filepath.ToSlash(dir)+"/", "/.conductor/worktrees/")
}

// handleLaunchFolders answers GET /api/launch/folders.
func (s *Server) handleLaunchFolders(w http.ResponseWriter, _ *http.Request) {
	folders, err := s.launchFolders()
	if err != nil {
		s.log.Warn("the sessions' records could not be read for the folders used last", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "the folders used last could not be read")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"folders": folders})
}
