package crew

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/rocksolidlabs/conductor/internal/session"
)

// What a run gives a member without typing it (#1302). An agent that takes
// its first prompt at launch (PromptTaker) is given one line that names a
// file, never the prompt itself, which would stay in the session's recorded
// command: a legacy member's brief, written here, or an attempt's task file
// (taskLine). A Brakeman turn's own line is one already: it says where to read
// the request. A handoff or a message to an agent whose prompt's row is known
// (session.Local.TakesRow) is one short line that says who wrote and where to
// read it: a file beside the briefs, or a managed member's inbox. Every other
// agent has both typed whole, as before.

// PromptTaker is optional beside Launcher: a Launcher that has it says
// whether an agent takes its first prompt with its launch (LaunchSpec.Prompt).
// The API server answers it from the agent's catalog entry. A Launcher
// without it has every prompt typed.
type PromptTaker interface {
	TakesPrompt(agentID string) bool
}

const (
	// maxRowLine bounds a line entered by its row, in characters: with the
	// prompt's mark, one row at 80 columns with room for the caret.
	maxRowLine = 74
	// rowLook is how often a line that could not be entered is looked at
	// again: a person clearing the member's prompt box tells nobody.
	rowLook = time.Second
)

// shortReminder is a managed attempt's reminder (managedActivity) as a line
// entered by its row.
const shortReminder = "Conductor: a done does not finish a task: submit it with task_result"

// givesPrompt reports whether m, launched to run as way, is given its prompt
// with its launch. Never one that moves to a chat, which its prompt is sent to.
func (e *Engine) givesPrompt(m *member, way string) bool {
	t, ok := e.launcher.(PromptTaker)
	return ok && way == "" && t.TakesPrompt(m.def.AgentID)
}

// brief writes m's prompt, the goal in it, as a file in cwd, the folder it
// starts in, and answers the line its launch gives it; "" when its prompt is
// typed: it has none, its agent takes none so, or the file could not be made,
// which the run's log says. A Brakeman turn's line is given as it is.
func (e *Engine) brief(r *run, m *member, cwd, way string) string {
	text := ExpandPrompt(m.def.Prompt, r.goal)
	if strings.TrimSpace(text) == "" || !e.givesPrompt(m, way) {
		return ""
	}
	if r.class == ClassBrakeman {
		return text
	}
	file, err := writeRunFile(func() (*os.Root, error) { return os.OpenRoot(cwd) }, r.id, "brief-"+m.def.Name+".md", text+"\n")
	if err != nil {
		e.mu.Lock()
		r.note(session.ActivityError, "%s's brief could not be written, so its prompt is typed: %v", m.def.Name, err)
		e.mu.Unlock()
		return ""
	}
	// Whole: a member's worktree lies in the crew's own .conductor, and an
	// agent took the file's short path for one there.
	return fmt.Sprintf("Read %s: it is your brief as %q, a member of this crew. Do what it says.", filepath.Join(cwd, file), m.def.Name)
}

// writeRunFile writes text as the file name of run runID in the folder open
// opens, in place of one there, and answers its path as an agent in it names
// it: .conductor/<the run id's last part>/<name>.
func writeRunFile(open func() (*os.Root, error), runID, name, text string) (string, error) {
	return WriteNote(open, runID[strings.LastIndexByte(runID, '-')+1:], name, text)
}

// WriteNote writes text as .conductor/<of>/<name> in the folder open opens, in
// place of one there, and answers that path: what a short line tells a session
// to read, a run's or a ticket's (of, one name with no separator). Its
// directory keeps itself out of git. It is made through the folder's root, so
// that no link leads the file out of it.
func WriteNote(open func() (*os.Root, error), of, name, text string) (string, error) {
	root, err := open()
	if err != nil {
		return "", err
	}
	defer root.Close()
	dir := path.Join(taskDir, of)
	if err := root.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if err := root.WriteFile(path.Join(dir, ".gitignore"), []byte("*\n"), 0o644); err != nil {
		return "", err
	}
	file := path.Join(dir, name)
	return file, root.WriteFile(file, []byte(text), 0o644)
}

// given is promptWith for a member launched with its prompt: it runs from now
// on. Until its agent reports a turn, a startup question that keeps it from
// its prompt is said in the run's log, and a legacy member whose session ends
// ends with the reason (a managed one's attempt says its own).
func (e *Engine) given(ctx context.Context, r *run, m *member, local *session.Local) {
	name := m.def.Name
	local.Record(session.ActivityEntry{Type: session.ActivityInput, ByName: typedBy, Message: local.GivenPrompt(), Op: session.OpTyped})
	e.mu.Lock()
	m.markPrompted()
	m.state.Status = MemberRunning
	r.note(session.ActivityStatus, "gave %s its prompt at its launch", name)
	e.mu.Unlock()
	m.poke()
	go func() {
		lines := e.heldLines(r, name, local, "its prompt waits")
		if err := e.await(lines.ctx(ctx), local, lines.held); errors.Is(err, session.ErrSessionEnded) && !r.managed {
			e.endedEarly(r, m, local, "before its agent reported a turn")
		}
	}()
}

// rowLine is h as the one short line entered by its row: who wrote and where
// to read it, a managed member's inbox or a file of the run's in l's folder,
// the one the session holds open, whatever its path names by now; "" when that
// file could not be written.
func (e *Engine) rowLine(r *run, l *session.Local, h handoff) string {
	if h.seq > 0 {
		return rowText("Message from ", h.from, fmt.Sprintf(" (#%d): read your inbox (inbox_read)", h.seq))
	}
	e.mu.Lock()
	r.files++
	name := strconv.Itoa(r.files) + ".md"
	e.mu.Unlock()
	folder, err := l.FolderCopy()
	if err != nil {
		return ""
	}
	defer folder.Close()
	file, err := writeRunFile(folder.Root, r.id, name, h.text+"\n")
	if err != nil {
		return ""
	}
	return rowText("Handoff from ", h.from, ": read "+file)
}

// rowText is before, name and after as one line, the name cut where the line
// would pass maxRowLine.
func rowText(before, name, after string) string {
	return before + cutBytes(name, max(1, maxRowLine-len(before)-len(after))) + after
}
