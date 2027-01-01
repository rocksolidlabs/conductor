package agents

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// Tokens is what one session of an agent used, as the agent's own record of it
// counts: In what the model was sent, what it had read before included, and Out
// what it wrote.
type Tokens struct{ In, Out int64 }

// ReadTokens reads what the session id of adapter agentID's agent used from one
// moment to another, from the record the agent keeps of it under the folder its
// process's environment names (getenv). Numbers and times alone are taken from
// it. ok is false for an agent that keeps none Conductor can read, and for a
// session with no record.
func ReadTokens(agentID string, getenv func(string) string, id string, since, until time.Time) (t Tokens, ok bool) {
	a, found := Get(agentID)
	if !found || a.Tokens == nil || id == "" {
		return Tokens{}, false
	}
	return a.Tokens(getenv, id, since, until)
}

// maxRecordLine is the longest line of a record that is read: one that holds a
// picture or a large file is passed over, and names no use.
const maxRecordLine = 16 << 20

// eachRecord gives f every line of the files that match one of patterns, and
// reports whether there was a file.
func eachRecord(f func(line []byte), patterns ...string) bool {
	found := false
	for _, pattern := range patterns {
		files, _ := filepath.Glob(pattern)
		for _, name := range files {
			file, err := os.Open(name)
			if err != nil {
				continue
			}
			found = true
			lines := bufio.NewReaderSize(file, 1<<16)
			for err == nil {
				var line []byte
				line, err = recordLine(lines)
				f(line)
			}
			file.Close()
		}
	}
	return found
}

// recordLine reads the next line, nothing of it when it is too long.
func recordLine(r *bufio.Reader) (line []byte, err error) {
	long := false
	for {
		part, err := r.ReadSlice('\n')
		if long = long || len(line)+len(part) > maxRecordLine; long {
			line = nil
		} else {
			line = append(line, part...)
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return line, err
		}
	}
}

// claudeTokens adds up the answers of a Claude Code session and of its helpers:
// each answer's line, one for every piece of it, holds the whole answer's use.
// Seen in 2.1.358: <config>/projects/<folder>/<id>.jsonl, and the helpers' files
// in <id>/subagents.
func claudeTokens(getenv func(string) string, id string, since, until time.Time) (Tokens, bool) {
	dir := configDir(getenv, "CLAUDE_CONFIG_DIR", ".claude")
	if dir == "" {
		return Tokens{}, false
	}
	answers := map[string]Tokens{}
	ok := eachRecord(func(line []byte) {
		if !bytes.Contains(line, []byte(`"usage"`)) {
			return
		}
		var l struct {
			Type    string    `json:"type"`
			At      time.Time `json:"timestamp"`
			Message struct {
				ID    string `json:"id"`
				Usage struct {
					Input  int64 `json:"input_tokens"`
					Write  int64 `json:"cache_creation_input_tokens"`
					Read   int64 `json:"cache_read_input_tokens"`
					Output int64 `json:"output_tokens"`
				} `json:"usage"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &l) == nil && l.Type == "assistant" && !l.At.Before(since) && !l.At.After(until) {
			u := l.Message.Usage
			answers[l.Message.ID] = Tokens{In: u.Input + u.Write + u.Read, Out: u.Output}
		}
	}, filepath.Join(dir, "projects", "*", id+".jsonl"), filepath.Join(dir, "projects", "*", id, "subagents", "*.jsonl"))
	var sum Tokens
	for _, t := range answers {
		sum.In, sum.Out = sum.In+t.In, sum.Out+t.Out
	}
	return sum, ok
}

// codexTokens adds up what the totals in a Codex session's record grew by: each
// counts the whole session so far. Seen in 0.179.0:
// <config>/sessions/<year>/<month>/<day>/rollout-<time>-<id>.jsonl.
func codexTokens(getenv func(string) string, id string, since, until time.Time) (sum Tokens, ok bool) {
	dir := configDir(getenv, "CODEX_HOME", ".codex")
	if dir == "" {
		return Tokens{}, false
	}
	var last Tokens
	ok = eachRecord(func(line []byte) {
		if !bytes.Contains(line, []byte(`"total_token_usage"`)) {
			return
		}
		var l struct {
			At      time.Time `json:"timestamp"`
			Payload struct {
				Info struct {
					Total struct {
						Input  int64 `json:"input_tokens"`
						Output int64 `json:"output_tokens"`
					} `json:"total_token_usage"`
				} `json:"info"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &l) != nil {
			return
		}
		now := Tokens{In: l.Payload.Info.Total.Input, Out: l.Payload.Info.Total.Output}
		if now.In < last.In || now.Out < last.Out {
			last = Tokens{} // it began to count anew
		}
		if !l.At.Before(since) && !l.At.After(until) {
			sum.In, sum.Out = sum.In+now.In-last.In, sum.Out+now.Out-last.Out
		}
		last = now
	}, filepath.Join(dir, "sessions", "*", "*", "*", "rollout-*-"+id+".jsonl"))
	return sum, ok
}

// configDir is the folder the variable env names, or name in the home folder;
// "" when neither is known.
func configDir(getenv func(string) string, env, name string) string {
	if dir := getenv(env); dir != "" {
		return dir
	}
	if home := homeOf(getenv); home != "" {
		return filepath.Join(home, name)
	}
	return ""
}
