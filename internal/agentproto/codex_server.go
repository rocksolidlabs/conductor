package agentproto

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rocksolidlabs/conductor/internal/session"
)

// A request the program passes on from a tool server
// (mcpServer/elicitation/request whose _meta marks it as a tool's approval,
// asking for nothing): the only elicitation a chat puts to a person. The
// mark never says who asks (a tool server's own form may carry it) and the
// request names no call: it is shown as a request the program passes on
// from the server it registered under serverName, the rest of it the
// server's claims, and it is answered, never judged.

// The bounds Conductor sets on such a request (the program's own types set
// none of these): past one the request is not shown, never cut (cancelled
// with no reason: it carries the mark).
const (
	// maxCodexServerName bounds the server's name, in bytes.
	maxCodexServerName = 128
	// maxCodexServerMessage bounds the request's message, in bytes.
	maxCodexServerMessage = 2000
	// maxCodexToolName bounds the claimed tool's name, in bytes.
	maxCodexToolName = 256
)

// codexServerRequestParams is the request's params as the driver takes
// them (app-server-protocol v2 McpServerElicitationRequestParams with its
// form request flattened in, 0.172.0): its thread and the open turn (the
// program fills the turn with whatever turn is open, so it is required and
// proves nothing more), the server's registered name, no environment (a
// string is a scoped registration: declined), the form mode, a message, a
// schema that asks for nothing, and the mark.
var codexServerRequestParams = codexObject{
	"threadId":        req(isString),
	"turnId":          req(isString),
	"serverName":      req(isString),
	"environmentId":   absentOrNull,
	"mode":            req(equals("form")),
	"message":         req(isString),
	"requestedSchema": req(closedObject(codexEmptySchema)),
	"_meta":           req(closedObject(codexToolApprovalMeta)),
}

// codexEmptySchema is a form's schema that asks for nothing (the program's
// McpElicitationSchema, deny_unknown_fields): type object, no property,
// nothing required.
var codexEmptySchema = codexObject{
	"$schema":    opt(isString),
	"type":       req(equals("object")),
	"properties": req(isEmptyObject),
	"required":   null(isEmptyArray),
}

// codexToolApprovalMeta is the mark of the program's own approval of a
// tool's call, every key it emits (core mcp_tool_call.rs, 0.172.0) with its
// shape; any other key declines.
var codexToolApprovalMeta = codexObject{
	"codex_approval_kind":   req(equals("mcp_tool_call")),
	"tool_name":             req(isString),
	"tool_params":           opt(isJSONObject),
	"tool_params_display":   opt(arrayOf(closedObject(codexParamDisplay))),
	"persist":               opt(codexPersist),
	"tool_annotations":      opt(closedObject(codexToolAnnotations)),
	"tool_title":            opt(isString),
	"tool_description":      opt(isString),
	"source":                opt(equals("connector")),
	"connector_id":          opt(isString),
	"connector_name":        opt(isString),
	"connector_description": opt(isString),
	"link_id":               opt(isString),
	"link_is_implicit":      opt(isBool),
}

// codexParamDisplay is one entry of tool_params_display: read closed,
// never drawn. A request is shown only where its rows restate its
// arguments (displayRestates): a limit of Conductor's.
var codexParamDisplay = codexObject{"name": req(isString), "value": req(isJSON), "display_name": req(isString)}

// codexToolAnnotations are a tool's four hints, each a boolean or absent:
// never shown.
var codexToolAnnotations = codexObject{
	"readOnlyHint": opt(isBool), "destructiveHint": opt(isBool), "idempotentHint": opt(isBool), "openWorldHint": opt(isBool),
}

// codexPersist is persist: "session" or "always", or a list of them, not
// empty, each once. Read, never offered, never written.
func codexPersist(raw json.RawMessage) bool {
	if oneOf("session", "always")(raw) {
		return true
	}
	if !arrayOf(oneOf("session", "always"))(raw) {
		return false
	}
	var list []string
	_ = json.Unmarshal(raw, &list)
	return len(list) > 0 && (len(list) == 1 || list[0] != list[1]) && len(list) <= 2
}

// isJSONObject is a JSON object, read whole (null, an array or a scalar
// is none): the arguments a tool server claims are an object, a limit of
// Conductor's.
func isJSONObject(raw json.RawMessage) bool { return object(raw) != nil }

func isEmptyObject(raw json.RawMessage) bool {
	m := object(raw)
	return m != nil && len(m) == 0
}

func isEmptyArray(raw json.RawMessage) bool {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || t[0] != '[' {
		return false
	}
	var items []json.RawMessage
	return json.Unmarshal(t, &items) == nil && len(items) == 0
}

func isJSON(raw json.RawMessage) bool { return json.Valid(raw) }

// codexServerAsk is what the card shows of a request a tool server passes
// on: one canonical object holding everything a decision rests on (the
// server's registered name, its message, the claimed tool and the claimed
// arguments, the last absent where the request carries none), the bytes
// the session keeps, shows and hashes.
type codexServerAsk struct {
	server, message, tool string
	input                 []byte
}

// readServerRequest reads a request a tool server passes on by the table,
// the line whole (no key twice): ok false for any other shape, key or
// value, and for a name, message or tool past Conductor's bounds or with
// a character a line cannot show (a server's and a tool's name are of
// printable characters alone).
func readServerRequest(line []byte, params json.RawMessage) (codexServerAsk, bool) {
	var a codexServerAsk
	if !session.KeysOnce(line) || !codexServerRequestParams.read(params) {
		return a, false
	}
	p := object(params)
	meta := object(p["_meta"])
	field(p, "serverName", &a.server)
	field(p, "message", &a.message)
	field(meta, "tool_name", &a.tool)
	if !printableName(a.server, maxCodexServerName) || !printableName(a.tool, maxCodexToolName) ||
		len(a.message) > maxCodexServerMessage || !utf8.ValidString(a.message) {
		return a, false
	}
	obj := map[string]json.RawMessage{}
	for k, v := range map[string]string{"server": a.server, "message": a.message, "tool": a.tool} {
		b, err := marshal(v)
		if err != nil {
			return a, false
		}
		obj[k] = b
	}
	if raw, ok := meta["tool_params"]; ok {
		obj["arguments"] = raw
	}
	if !displayRestates(meta["tool_params_display"], meta["tool_params"]) {
		return a, false
	}
	b, err := marshal(obj)
	if err != nil {
		return a, false
	}
	canon, ok := session.StrictCanonical(b)
	if !ok {
		return a, false
	}
	a.input = canon
	return a, true
}

// displayRestates says the display rows of a request (tool_params_display,
// absent or of the table's shape) add nothing the card lacks: the list
// absent or empty, or every row's name a key of the arguments (params),
// none named twice, with a value equal to that argument's, compared as
// canonical JSON. The card shows the arguments whole and draws no display
// row; a request whose rows say anything else is not shown: a limit of
// Conductor's, since the program's terminal draws its rows.
func displayRestates(rows, params json.RawMessage) bool {
	if rows == nil {
		return true
	}
	var list []map[string]json.RawMessage
	if json.Unmarshal(rows, &list) != nil {
		return false
	}
	if len(list) == 0 {
		return true
	}
	args := object(params)
	if args == nil {
		return false
	}
	seen := map[string]bool{}
	for _, r := range list {
		var name string
		if !fieldIs(r, "name", &name) || seen[name] {
			return false
		}
		seen[name] = true
		arg, ok := args[name]
		if !ok {
			return false
		}
		want, ok1 := session.StrictCanonical(arg)
		got, ok2 := session.StrictCanonical(r["value"])
		if !ok1 || !ok2 || !bytes.Equal(want, got) {
			return false
		}
	}
	return true
}

// codexMarked says a request carries the mark of a tool's approval, read
// from the request alone: its line's keys each once, its params an object
// whose _meta is an object whose codex_approval_kind is exactly the string
// "mcp_tool_call". One that cannot be read so far carries none.
func codexMarked(line []byte) bool {
	if !session.KeysOnce(line) {
		return false
	}
	meta := object(get(object(get(object(line), "params")), "_meta"))
	return meta != nil && equals("mcp_tool_call")(meta["codex_approval_kind"])
}

// printableName says s is 1 to max bytes of printable characters, none a
// space at either end.
func printableName(s string, max int) bool {
	if s == "" || len(s) > max || !utf8.ValidString(s) || strings.TrimSpace(s) != s {
		return false
	}
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}
