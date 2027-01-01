package cli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
)

// jobServer answers a session's asks for a job, each with the next of answers
// (an error when it is one), and keeps what was asked.
func jobServer(t *testing.T, answers *[]string) *[]string {
	t.Helper()
	asked := &[]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		*asked = append(*asked, strings.TrimSpace(r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization")+" "+string(body)))
		answer := (*answers)[0]
		*answers = (*answers)[1:]
		if strings.HasPrefix(answer, `{"error"`) {
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, answer)
			return
		}
		_, _ = fmt.Fprintf(w, `{"job":%s}`, answer)
	}))
	t.Cleanup(srv.Close)
	inSession(t, srv)
	return asked
}

const jobAsk = "POST /api/sessions/s1/task/job Bearer agent-tok "

// The tool task_job hands a command over as it is given and says how it ended,
// or that the agent is told later.
func TestTheJobToolSaysHowItEnded(t *testing.T) {
	var answers []string
	asked := jobServer(t, &answers)
	for _, tc := range []struct{ answer, text string }{
		{`{"what":"npm test","state":"ended","ended":"exited 1 after 4m10s","exit":1,"tail":"2 failed\n","log":".conductor/job.log"}`, "npm test exited 1 after 4m10s. Log: .conductor/job.log\n\n2 failed\n"},
		{`{"what":"npm test","state":"ended","ended":"was interrupted: the run was stopped"}`, "npm test was interrupted: the run was stopped."},
		{`{"what":"npm test","state":"runs"}`, "npm test still runs. " + jobGoesOn},
		{`{"what":"npm test","state":"waits"}`, "npm test waits for its turn: other work has the machine. " + jobGoesOn},
	} {
		answers, *asked = []string{tc.answer}, nil
		reply := mcpRun(t, os.Getenv, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"task_job","arguments":{"argv":["npm","test"],"timeoutSeconds":900}}}`)[0]
		if text, isErr := toolText(t, reply); isErr || text != tc.text {
			t.Errorf("%s: %v %q, want %q", tc.answer, isErr, text, tc.text)
		}
		if want := jobAsk + `{"argv":["npm","test"],"timeoutSeconds":900}`; !slices.Equal(*asked, []string{want}) {
			t.Errorf("asked %q, want %q", *asked, want)
		}
	}
	answers = []string{`{"error":{"code":"job_open","message":"your last job has not ended"}}`}
	if text, isErr := toolText(t, mcpRun(t, os.Getenv, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"task_job","arguments":{"argv":["true"]}}}`)[0]); !isErr || !strings.Contains(text, "your last job has not ended") {
		t.Errorf("a job while one is open: %v %q", isErr, text)
	}
}

// conductor task job waits until the job has ended, however many calls that
// takes, prints its last words and exits as it did.
func TestTaskJobExitsAsItsJob(t *testing.T) {
	var answers []string
	asked := jobServer(t, &answers)
	runs := `{"what":"npm test","state":"runs"}`
	for _, tc := range []struct {
		args    []string
		answers []string
		asked   []string
		code    int
		out     string
		said    string
	}{
		{[]string{"--", "npm", "test", "--ci"}, []string{runs, runs, `{"what":"npm test --ci","state":"ended","ended":"exited 3 after 20m0s","exit":3,"tail":"2 failed\n","log":".conductor/job.log"}`},
			[]string{`{"argv":["npm","test","--ci"]}`, `{}`, `{}`}, 3, "2 failed\n", "npm test --ci exited 3 after 20m0s. Log: .conductor/job.log"},
		{[]string{"--timeout", "900", "make"}, []string{`{"what":"make","state":"ended","ended":"exited 0 after 9s","exit":0,"tail":"built\n","log":".conductor/job.log"}`},
			[]string{`{"argv":["make"],"timeoutSeconds":900}`}, 0, "built\n", ""},
		{[]string{"--check", "unit"}, []string{`{"what":"npm test","state":"ended","ended":"was interrupted: the run was stopped"}`}, []string{`{"check":"unit"}`}, 1, "", "npm test was interrupted: the run was stopped."},
		{[]string{"--stop"}, []string{`{"what":"npm test","state":"ended","ended":"was stopped: its agent stopped it","tail":"up\n"}`}, []string{`{"stop":true}`}, 1, "up\n", "npm test was stopped: its agent stopped it."},
		{nil, []string{`{"error":{"code":"no_job","message":"there is no job"}}`}, []string{`{}`}, 1, "", "there is no job (no_job)"},
	} {
		answers, *asked = tc.answers, nil
		code, out, err := task(t, "", append([]string{"job"}, tc.args...)...)
		said := ""
		if err != nil {
			said = err.Error()
		}
		if code != tc.code || out != tc.out || !strings.HasSuffix(said, tc.said) || (tc.said == "") != (err == nil) {
			t.Errorf("%v: %d %q %v", tc.args, code, out, err)
		}
		for i := range tc.asked {
			tc.asked[i] = jobAsk + tc.asked[i]
		}
		if !slices.Equal(*asked, tc.asked) {
			t.Errorf("%v: asked %q, want %q", tc.args, *asked, tc.asked)
		}
	}
	if code, _, _ := task(t, "", "job", "--again"); code != 2 {
		t.Errorf("a flag it has not: exit %d, want 2", code)
	}
}

// A job's call holds no other call of its agent back, and the end of the
// agent's stdin ends it.
func TestAJobsCallHoldsNoOtherBack(t *testing.T) {
	held := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/task/job") {
			_, _ = io.Copy(io.Discard, r.Body)
			close(held)
			<-r.Context().Done()
			return
		}
		_, _ = io.WriteString(w, `{"messages":[],"next":0}`)
	}))
	t.Cleanup(srv.Close)
	inSession(t, srv)
	c := startMCP(t, &mcpServer{getenv: os.Getenv})
	c.send(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"task_job","arguments":{"argv":["npm","test"]}}}`)
	<-held
	c.send(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"inbox_read","arguments":{}}}`)
	if _, isErr := toolText(t, c.byID(2)); isErr {
		t.Fatal("the inbox could not be read while a job ran")
	}
	if code, err := c.end(); code != 0 || err != nil {
		t.Fatalf("serve: %d %v", code, err)
	}
	c.noReplyTo(1, c.rest()...)
}

// An agent's call for a job waits as long as Conductor does, past the minute
// its other calls are given.
func TestAJobsCallWaitsAsLongAsConductor(t *testing.T) {
	var answers []string
	jobServer(t, &answers)
	c, err := taskClient()
	if err != nil {
		t.Fatal(err)
	}
	c.client.Timeout = 1 // no other call would end
	answers = []string{`{"what":"npm test","state":"runs"}`}
	if j, err := askJob(context.Background(), c, nil); err != nil || j.What != "npm test" {
		t.Fatalf("%+v %v", j, err)
	}
}
