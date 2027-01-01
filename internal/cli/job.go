package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/rocksolidlabs/conductor/internal/crew"
)

// jobTool is the tool an attempt's agent hands a job over with.
const jobTool = "task_job"

// askJob hands a job over, or asks how the last one goes, and waits as long as
// Conductor does.
func askJob(ctx context.Context, c *crewClient, ask any) (crew.Job, error) {
	ctx, cancel := context.WithTimeout(ctx, crew.JobWait+time.Minute)
	defer cancel()
	waits := *c.client
	waits.Timeout = 0 // ctx bounds it
	c = &crewClient{base: c.base, token: c.token, prefix: c.prefix, client: &waits}
	var out struct {
		Job crew.Job `json:"job"`
	}
	err := c.into(ctx, http.MethodPost, "/task/job", ask, &out)
	return out.Job, err
}

// jobText is a job as its agent reads of it.
func jobText(j crew.Job) string {
	switch j.State {
	case crew.JobWaits:
		return j.What + " waits for its turn: other work has the machine. " + jobGoesOn
	case crew.JobRuns:
		return j.What + " still runs. " + jobGoesOn
	}
	text := j.What + " " + j.Ended + "."
	if j.Log != "" {
		text += " Log: " + j.Log
	}
	if j.Tail != "" {
		text += "\n\n" + j.Tail
	}
	return text
}

const jobGoesOn = "End your turn now: one line here tells you how it ended. Do not look again before that."

// runTaskJob hands over the command after the flags, or a check, or asks for the
// last job again, prints the end of what it said and exits as it did.
func runTaskJob(ctx context.Context, args []string, stdout, stderr io.Writer) (int, error) {
	fs := flag.NewFlagSet("task job", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var ask crew.JobAsk
	fs.StringVar(&ask.Check, "check", "", "run a check of your task, of the project or of a task yours needs, by its id")
	fs.IntVar(&ask.TimeoutSeconds, "timeout", 0, "how long the command may run, in seconds (600 when not given)")
	fs.BoolVar(&ask.Stop, "stop", false, "stop your job")
	fs.Usage = func() { fmt.Fprint(stderr, taskUsage) }
	if err := fs.Parse(args); errors.Is(err, flag.ErrHelp) {
		return 0, nil
	} else if err != nil {
		return 2, err
	}
	ask.Argv = fs.Args()
	c, err := taskClient()
	if err != nil {
		return 1, err
	}
	j, err := askJob(ctx, c, ask)
	for err == nil && j.State != crew.JobEnded {
		j, err = askJob(ctx, c, crew.JobAsk{})
	}
	if err != nil {
		return 1, err
	}
	fmt.Fprint(stdout, j.Tail)
	said := errors.New(jobText(crew.Job{What: j.What, State: j.State, Ended: j.Ended, Log: j.Log}))
	switch {
	case j.Exit == nil:
		return 1, said
	case *j.Exit == 0:
		fmt.Fprintln(stderr, said)
		return 0, nil
	}
	return max(*j.Exit, 1), said
}
