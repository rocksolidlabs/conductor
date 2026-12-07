package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// A key message (proto.Key) on the server's own viewer socket: told by the
// welcome of a session that opens in Chat, written as INPUT is, in the read
// loop, so in its turn among the connection's keys; refused, the
// connection kept, past its bounds; read_only from a view link; on a
// session in its terminal that does not open in Chat, its bytes as INPUT's.

// programReads reads the next write the program p took, within a bound.
func programReads(t *testing.T, p *sessiontest.FakeProc) string {
	t.Helper()
	select {
	case b := <-p.Input:
		return string(b)
	case <-time.After(10 * time.Second):
		t.Fatal("the program read nothing")
		return ""
	}
}

// welcomeOf reads c's welcome after its hello.
func welcomeOf(t *testing.T, c *wsClient) map[string]any {
	t.Helper()
	c.hello(80, 24)
	return c.expectControl(proto.CtlWelcome)
}

func TestAKeyMessageIsWrittenInItsTurn(t *testing.T) {
	for _, opens := range []bool{true, false} {
		name := "a session that opens in Chat"
		if !opens {
			name = "a session in its terminal"
		}
		t.Run(name, func(t *testing.T) {
			c := newMoveEnv(t, nil, nil)
			terms := openingTerminals(c)
			body := map[string]any{}
			if opens {
				body["way"] = session.WayProtocol
			}
			code, out := c.launchAs(t, body)
			if code != http.StatusCreated {
				t.Fatalf("the launch: %d %v", code, out)
			}
			id := out["id"].(string)
			ws := dialViewer(t, c.testEnv, id, adminToken)
			if w := welcomeOf(t, ws); (w["escapeKey"] == true) != opens {
				t.Fatalf("the welcome: %v", w)
			}
			ws.expectControl(proto.CtlReady)
			p := terms()[0]
			key := proto.MustControl(proto.Key{T: proto.CtlKey, Key: proto.KeyEscape})
			ws.send(proto.Encode(proto.TypeInput, []byte("a")))
			ws.send(key)
			ws.send(proto.Encode(proto.TypeInput, []byte("b")))
			for _, want := range []string{"a", "\x1b", "b"} {
				if got := programReads(t, p); got != want {
					t.Fatalf("the program read %q, want %q", got, want)
				}
			}
			// Past its bounds: refused in words, nothing written, the
			// connection kept.
			ws.send(proto.Encode(proto.TypeControl, []byte(`{"t":"key","key":"tab"}`)))
			if e := ws.expectControl(proto.CtlError); e["code"] != proto.ErrCodeBadFrame {
				t.Fatalf("a key past its bounds: %v", e)
			}
			ws.send(proto.Encode(proto.TypeInput, []byte("c")))
			if got := programReads(t, p); got != "c" {
				t.Fatalf("after the refusal the program read %q", got)
			}
		})
	}
}

func TestAKeyMessageFromAViewLinkIsReadOnly(t *testing.T) {
	c := newMoveEnv(t, nil, nil)
	terms := openingTerminals(c)
	code, out := c.launchAs(t, map[string]any{"way": session.WayProtocol})
	if code != http.StatusCreated {
		t.Fatalf("the launch: %d %v", code, out)
	}
	id := out["id"].(string)
	_, lo := c.do("POST", "/api/sessions/"+id+"/links", adminToken, map[string]any{"role": "view"})
	ws := dialViewer(t, c.testEnv, id, lo["token"].(string))
	welcomeOf(t, ws)
	ws.send(proto.MustControl(proto.Key{T: proto.CtlKey, Key: proto.KeyEscape}))
	if e := ws.expectControl(proto.CtlError); e["code"] != proto.ErrCodeReadOnly {
		b, _ := json.Marshal(e)
		t.Fatalf("a view link's key: %s", b)
	}
	select {
	case b := <-terms()[0].Input:
		t.Fatalf("the program read %q", b)
	default:
	}
}
