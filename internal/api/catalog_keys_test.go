package api

import (
	"net/http"
	"strings"
	"testing"
)

// A startup question's keys through the catalog's routes: a saved agent's
// question naming space is stored and read back with it (the listing and
// the agent's own reading), and one naming any other key is refused, never
// stored. (The built-in Claude Code's question about a folder's tool servers
// names space: catalog's TestAQuestionNamesOnlySpace.)
func TestTheCatalogCarriesAQuestionsKeys(t *testing.T) {
	e := newTestEnv(t, nil)
	for _, keys := range [][]string{{"tab"}, {"escape"}, {"space", "space"}} {
		b := agentBody("ok")
		b["questions"] = []map[string]any{{"prompt": "Ready\\?", "inTerminal": true, "keys": keys}}
		resp, out := e.do("POST", "/api/catalog", adminToken, b)
		apiErr, _ := out["error"].(map[string]any)
		if msg, _ := apiErr["message"].(string); resp.StatusCode != http.StatusBadRequest || apiErr["code"] != "invalid_agent" || !strings.Contains(msg, "keys") {
			t.Errorf("%v: %d %v", keys, resp.StatusCode, out)
		}
	}
	b := agentBody("ok")
	b["questions"] = []map[string]any{{"prompt": "Ready\\?", "inTerminal": true, "keys": []string{"space"}}}
	if resp, out := e.do("POST", "/api/catalog", adminToken, b); resp.StatusCode/100 != 2 {
		t.Fatalf("a question naming space: %d %v", resp.StatusCode, out)
	}
	keysOf := func(agent map[string]any) any {
		qs, _ := agent["questions"].([]any)
		if len(qs) != 1 {
			t.Fatalf("questions %v", agent["questions"])
		}
		return qs[0].(map[string]any)["keys"]
	}
	resp, out := e.do("GET", "/api/catalog/ok", adminToken, nil)
	agent, _ := out["agent"].(map[string]any)
	if k, _ := keysOf(agent).([]any); resp.StatusCode != http.StatusOK || len(k) != 1 || k[0] != "space" {
		t.Fatalf("read back: %d %v", resp.StatusCode, out)
	}
	resp, out = e.do("GET", "/api/catalog", adminToken, nil)
	agents, _ := out["agents"].([]any)
	listed := false
	for _, a := range agents {
		if m, _ := a.(map[string]any); m["id"] == "ok" {
			listed = true
			if k, _ := keysOf(m).([]any); len(k) != 1 || k[0] != "space" {
				t.Fatalf("listed %v", m)
			}
		}
	}
	if resp.StatusCode != http.StatusOK || !listed {
		t.Fatalf("the listing: %d %v", resp.StatusCode, out)
	}
}
