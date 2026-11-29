package api

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/catalog"
	"github.com/rocksolidlabs/conductor/internal/proto"
)

// shellAgentEnv is a server whose catalog's Shell agent (a person's own
// entry, its command theirs) is an interactive bash that reads no file of
// the person's and writes no history, and whose agent "signals" is a
// program that notes the signals it is sent (signalRecorder). It returns
// the server and the recorder's notes.
func shellAgentEnv(t *testing.T) (*testEnv, string) {
	t.Helper()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not here")
	}
	dir := t.TempDir()
	shell := filepath.Join(dir, "shell-agent-stub")
	if err := os.WriteFile(shell, []byte("#!/bin/sh\nexec "+bash+" --norc --noprofile +o history -i\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	rec, notes := signalRecorder(t)
	e := newTestEnvAgents(t, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), []catalog.Agent{
		{ID: catalog.ShellID, Name: "Shell", Command: []string{shell}},
		{ID: "signals", Name: "signals", Command: []string{rec}},
	})
	return e, notes
}

// signalRecorder writes a program that notes in its notes file "ready"
// once it listens, then "HUP" for each hang-up it is sent, which it lets
// pass, and "TERM" for the SIGTERM, at which it ends. It returns the
// program and the notes file.
func signalRecorder(t *testing.T) (prog, notes string) {
	t.Helper()
	dir := t.TempDir()
	prog, notes = filepath.Join(dir, "signal-recorder"), filepath.Join(dir, "signals.txt")
	script := "#!/bin/sh\n" +
		"trap 'echo HUP >> " + notes + "' HUP\n" +
		"trap 'echo TERM >> " + notes + "; exit 0' TERM\n" +
		"echo ready >> " + notes + "\n" +
		"while :; do sleep 1; done\n"
	if err := os.WriteFile(prog, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return prog, notes
}

// signalsNoted is what the recorder has noted, one word a line.
func signalsNoted(notes string) []string {
	b, _ := os.ReadFile(notes)
	return strings.Fields(string(b))
}

// pidFrom reads the pid a job wrote to path, 0 while there is none.
func pidFrom(path string) int {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return pid
}

// endPidAtCleanup ends, when the test is over, the job whose pid is
// written to path, unless it has gone: registered before the job starts,
// so that nothing that fails after its start leaves it running.
func endPidAtCleanup(t *testing.T, path string) {
	t.Helper()
	t.Cleanup(func() {
		if pid := pidFrom(path); pid > 0 && !gone(pid) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
}

// shellJobs starts, in the shell of the session id, an ordinary background
// job and one under nohup, and returns their pids. Each job writes its own
// pid to a file once it runs (the nohup one once nohup has set the
// hang-up aside), and is ended by that pid when the test is over.
func shellJobs(t *testing.T, e *testEnv, id string) (job, kept int) {
	t.Helper()
	dir := t.TempDir()
	jobFile, keptFile := filepath.Join(dir, "job.pid"), filepath.Join(dir, "kept.pid")
	endPidAtCleanup(t, jobFile)
	endPidAtCleanup(t, keptFile)
	w := dialViewer(t, e, id, adminToken)
	w.hello(80, 24)
	writes := func(f string) string {
		return "'echo $$ > " + f + ".new && mv " + f + ".new " + f + " && exec sleep 1000'"
	}
	w.send(proto.Encode(proto.TypeInput, []byte("/bin/sh -c "+writes(jobFile)+" >/dev/null 2>&1 &\n")))
	w.send(proto.Encode(proto.TypeInput, []byte("nohup /bin/sh -c "+writes(keptFile)+" >/dev/null 2>&1 &\n")))
	until(t, "the jobs said their pids", func() bool { return pidFrom(jobFile) > 0 && pidFrom(keptFile) > 0 })
	return pidFrom(jobFile), pidFrom(keptFile)
}

// stopWay is one of the ways a server session is stopped: launch starts a
// session of the agent and returns its id with the stop to make.
type stopWay struct {
	name   string
	launch func(t *testing.T, e *testEnv, agent string) (id string, stop func())
}

// stopWays are the ways a session is stopped: a person's Stop (the one
// stop a running session's removal makes), the server's own stop, and a
// run's stop of its member.
var stopWays = []stopWay{
	{"a person's stop", func(t *testing.T, e *testEnv, agent string) (string, func()) {
		id := e.createSession(agent)
		return id, func() {
			if resp, out := e.do("DELETE", "/api/sessions/"+id, adminToken, nil); resp.StatusCode != http.StatusOK {
				t.Fatalf("stop: %d %v", resp.StatusCode, out)
			}
		}
	}},
	{"the server's stop", func(t *testing.T, e *testEnv, agent string) (string, func()) {
		id := e.createSession(agent)
		return id, func() {
			ctx, cancel := context.WithTimeout(context.Background(), testWait)
			defer cancel()
			e.srv.Shutdown(ctx)
		}
	}},
	{"a run's stop", func(t *testing.T, e *testEnv, agent string) (string, func()) {
		run := e.launchCrew(t, "Shells", map[string]any{"name": "member", "agentId": agent, "prompt": "", "start": map[string]any{"when": "immediately"}})
		t.Cleanup(func() { e.do("POST", "/api/runs/"+run+"/stop", adminToken, nil) })
		id := e.waitRunning(t, run, "member")
		return id, func() {
			if resp, out := e.do("POST", "/api/runs/"+run+"/stop", adminToken, nil); resp.StatusCode != http.StatusOK {
				t.Fatalf("stop the run: %d %v", resp.StatusCode, out)
			}
		}
	}},
}

// The Shell agent's session ends as a closed terminal ends, whichever way
// it is stopped: its shell is hung up and passes the hang-up to its jobs,
// so an ordinary background job has ended once the session has stopped,
// and one started under nohup goes on (the test then ends it by its pid).
func TestAShellAgentsStopEndsItsShellsJobs(t *testing.T) {
	for _, way := range stopWays {
		t.Run(way.name, func(t *testing.T) {
			e, _ := shellAgentEnv(t)
			id, stop := way.launch(t, e, catalog.ShellID)
			job, kept := shellJobs(t, e, id)
			stop()
			until(t, "the session stopped", func() bool { return e.local(id).Info().Status.Ended() })
			until(t, "the shell's ordinary job ended", func() bool { return gone(job) })
			if gone(kept) {
				t.Fatal("the job started under nohup ended with the shell")
			}
		})
	}
}

// Every other agent's session is stopped as it always was, whichever way:
// SIGTERM to its program, with no hang-up before it. The program notes
// every signal it is sent.
func TestAnotherAgentsStopSendsNoHangup(t *testing.T) {
	for _, way := range stopWays {
		t.Run(way.name, func(t *testing.T) {
			e, notes := shellAgentEnv(t)
			id, stop := way.launch(t, e, "signals")
			until(t, "the program listens", func() bool { return len(signalsNoted(notes)) > 0 })
			stop()
			until(t, "the session stopped", func() bool { return e.local(id).Info().Status.Ended() })
			until(t, "the program noted its SIGTERM", func() bool { return strings.Contains(strings.Join(signalsNoted(notes), " "), "TERM") })
			if got := strings.Join(signalsNoted(notes), " "); got != "ready TERM" {
				t.Fatalf("the signals the program was sent: %q, want its SIGTERM alone", got)
			}
		})
	}
}

// Which sessions are hung up is decided by the catalog entry a session is
// launched from, never by the program: the same program as the Shell
// agent's command is sent the hang-up first, and, as it lets the hang-up
// pass, its SIGTERM once the hang-up's wait is over.
func TestTheShellAgentsEntryDecidesTheHangup(t *testing.T) {
	rec, notes := signalRecorder(t)
	e := newTestEnvAgents(t, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), []catalog.Agent{
		{ID: catalog.ShellID, Name: "Shell", Command: []string{rec}},
	})
	id := e.createSession(catalog.ShellID)
	until(t, "the program listens", func() bool { return len(signalsNoted(notes)) > 0 })
	if resp, out := e.do("DELETE", "/api/sessions/"+id, adminToken, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("stop: %d %v", resp.StatusCode, out)
	}
	until(t, "the program noted its SIGTERM", func() bool { return strings.Contains(strings.Join(signalsNoted(notes), " "), "TERM") })
	if got := strings.Join(signalsNoted(notes), " "); got != "ready HUP TERM" {
		t.Fatalf("the signals the Shell agent's program was sent: %q, want the hang-up, then its SIGTERM", got)
	}
}
