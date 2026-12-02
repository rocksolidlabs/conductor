package agentproto

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
)

// The closed shapes the Codex driver reads (the stable schema of
// CodexMinVersion): every object it decides by is read whole, each key
// known, each value of a kind and, where the schema closes it, of a value
// the schema names. A key the table does not hold, even with a null value,
// a key the table requires that is absent, a value of another kind or an
// unknown enum value makes the object one the driver does not read.

// codexValue says one value is of its row's shape; present is false for a
// key the object does not hold.
type codexValue func(raw json.RawMessage, present bool) bool

// codexObject is a closed table: the keys an object may hold, each with its
// shape.
type codexObject map[string]codexValue

// read says raw is an object holding no key but the table's, each of its
// shape, and every key the table requires.
func (o codexObject) read(raw json.RawMessage) bool {
	m := object(raw)
	if m == nil {
		return false
	}
	for k := range m {
		if _, known := o[k]; !known {
			return false
		}
	}
	for k, ok := range o {
		v, present := m[k]
		if !ok(v, present) {
			return false
		}
	}
	return true
}

// req is a required key of shape ok; opt one that may be absent; null one
// that may be absent or null; absentOrNull one that must be either.
func req(ok func(json.RawMessage) bool) codexValue {
	return func(raw json.RawMessage, present bool) bool { return present && ok(raw) }
}

func opt(ok func(json.RawMessage) bool) codexValue {
	return func(raw json.RawMessage, present bool) bool { return !present || ok(raw) }
}

func null(ok func(json.RawMessage) bool) codexValue {
	return func(raw json.RawMessage, present bool) bool { return !present || isNull(raw) || ok(raw) }
}

func absentOrNull(raw json.RawMessage, present bool) bool { return !present || isNull(raw) }

func isString(raw json.RawMessage) bool {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || t[0] != '"' {
		return false
	}
	var s string
	return json.Unmarshal(t, &s) == nil
}

func isBool(raw json.RawMessage) bool {
	t := string(bytes.TrimSpace(raw))
	return t == "true" || t == "false"
}

func isInt(raw json.RawMessage) bool {
	_, ok := intOf(raw)
	return ok
}

// oneOf is a string that is one of values.
func oneOf(values ...string) func(json.RawMessage) bool {
	return func(raw json.RawMessage) bool {
		var s string
		return isString(raw) && json.Unmarshal(raw, &s) == nil && contains(values, s)
	}
}

// equals is a string equal to want.
func equals(want string) func(json.RawMessage) bool {
	return func(raw json.RawMessage) bool {
		var s string
		return isString(raw) && json.Unmarshal(raw, &s) == nil && s == want
	}
}

// arrayOf is an array each of whose items is of shape ok.
func arrayOf(ok func(json.RawMessage) bool) func(json.RawMessage) bool {
	return func(raw json.RawMessage) bool {
		t := bytes.TrimSpace(raw)
		if len(t) == 0 || t[0] != '[' {
			return false
		}
		var items []json.RawMessage
		if json.Unmarshal(t, &items) != nil {
			return false
		}
		for _, it := range items {
			if !ok(it) {
				return false
			}
		}
		return true
	}
}

// closedObject is an object of the closed table o.
func closedObject(o codexObject) func(json.RawMessage) bool { return o.read }

// intOf is raw as an integer, read exactly from its digits, never through
// a float: a JSON number whose value is a whole number an int64 holds, in
// any of its spellings (5, 5.0, 5e0 and 0.5e1 are one value). A fraction,
// however close to a whole number, a value outside int64's range and an
// exponent of more than four digits are none.
func intOf(raw json.RawMessage) (int64, bool) {
	t := string(bytes.TrimSpace(raw))
	if len(t) == 0 || !(t[0] == '-' || t[0] >= '0' && t[0] <= '9') {
		return 0, false
	}
	var n json.Number
	if json.Unmarshal([]byte(t), &n) != nil {
		return 0, false
	}
	t = n.String()
	neg := strings.HasPrefix(t, "-")
	t = strings.TrimPrefix(t, "-")
	mant, exp := t, 0
	if i := strings.IndexAny(t, "eE"); i >= 0 {
		e := strings.TrimLeft(t[i+1:], "+")
		if len(strings.TrimPrefix(e, "-")) > 4 {
			return 0, false
		}
		v, err := strconv.Atoi(e)
		if err != nil {
			return 0, false
		}
		mant, exp = t[:i], v
	}
	whole, frac, _ := strings.Cut(mant, ".")
	digits := whole + frac
	// The point stands after point digits of digits.
	point := len(whole) + exp
	if strings.Trim(digits, "0") == "" {
		return 0, true
	}
	var intPart string
	switch {
	case point <= 0:
		// All of it after the point, and not all zeros: a fraction.
		return 0, false
	case point >= len(digits):
		if point-len(digits) > 19 {
			return 0, false
		}
		intPart = digits + strings.Repeat("0", point-len(digits))
	default:
		if strings.Trim(digits[point:], "0") != "" {
			return 0, false
		}
		intPart = digits[:point]
	}
	intPart = strings.TrimLeft(intPart, "0")
	if intPart == "" {
		intPart = "0"
	}
	if neg {
		intPart = "-" + intPart
	}
	i, err := strconv.ParseInt(intPart, 10, 64)
	if err != nil {
		return 0, false
	}
	return i, true
}

// requestKey is a JSON-RPC id by its value: a string by the string it
// decodes to, a number by the whole number it is, read exactly (intOf: 7,
// 7.0 and 7e0 name one request, "7" another). Null, a fraction, a number
// outside int64's range, a boolean, an array or an object name none: such a
// request cannot be answered, and the chat goes back to its terminal.
func requestKey(raw json.RawMessage) (string, bool) {
	t := bytes.TrimSpace(raw)
	if len(t) > 0 && t[0] == '"' {
		var s string
		if json.Unmarshal(t, &s) != nil || len(s) > 256 {
			return "", false
		}
		return "s:" + s, true
	}
	if i, ok := intOf(t); ok {
		return "n:" + strconv.FormatInt(i, 10), true
	}
	return "", false
}

// The command actions an item and its approval carry, each closed by its
// type (CommandAction).
var codexCommandAction = func(raw json.RawMessage) bool {
	var kind string
	field(object(raw), "type", &kind)
	switch kind {
	case "read":
		return codexObject{"type": req(isString), "command": req(isString), "name": req(isString), "path": req(isString)}.read(raw)
	case "listFiles":
		return codexObject{"type": req(isString), "command": req(isString), "path": null(isString)}.read(raw)
	case "search":
		return codexObject{"type": req(isString), "command": req(isString), "path": null(isString), "query": null(isString)}.read(raw)
	case "unknown":
		return codexObject{"type": req(isString), "command": req(isString)}.read(raw)
	}
	return false
}

// codexCommandItem is a command's item (ThreadItem commandExecution, with
// the times the program adds to every item).
var codexCommandItem = codexObject{
	"type":             req(equals("commandExecution")),
	"id":               req(isString),
	"command":          req(isString),
	"cwd":              req(isString),
	"status":           req(oneOf("inProgress", "completed", "failed", "declined")),
	"commandActions":   req(arrayOf(codexCommandAction)),
	"aggregatedOutput": null(isString),
	"exitCode":         null(isInt),
	"durationMs":       null(isInt),
	"processId":        null(isString),
	"source":           opt(oneOf("agent", "userShell", "unifiedExecStartup", "unifiedExecInteraction")),
	"pluginId":         null(isString),
	"scriptPath":       null(isString),
	"startedAtMs":      null(isInt),
	"completedAtMs":    null(isInt),
}

// codexChangeKind is a change's kind (PatchChangeKind), closed by its type.
var codexChangeKind = func(raw json.RawMessage) bool {
	var kind string
	field(object(raw), "type", &kind)
	switch kind {
	case "add", "delete":
		return codexObject{"type": req(isString)}.read(raw)
	case "update":
		return codexObject{"type": req(isString), "move_path": null(isString)}.read(raw)
	}
	return false
}

// codexFileChangeItem is a file change's item (ThreadItem fileChange).
var codexFileChangeItem = codexObject{
	"type": req(equals("fileChange")),
	"id":   req(isString),
	"changes": req(arrayOf(closedObject(codexObject{
		"path": req(isString),
		"kind": req(codexChangeKind),
		"diff": req(isString),
	}))),
	"status":        req(oneOf("inProgress", "completed", "failed", "declined")),
	"startedAtMs":   null(isInt),
	"completedAtMs": null(isInt),
}

// codexDecision is one entry of a command approval's availableDecisions
// (CommandExecutionApprovalDecision), closed with its payload.
var codexDecision = func(raw json.RawMessage) bool {
	if oneOf("accept", "acceptForSession", "decline", "cancel")(raw) {
		return true
	}
	return codexObject{"acceptWithExecpolicyAmendment": req(closedObject(codexObject{
		"execpolicy_amendment": req(arrayOf(isString)),
	}))}.read(raw) || codexObject{"applyNetworkPolicyAmendment": req(closedObject(codexObject{
		"network_policy_amendment": req(closedObject(codexNetworkAmendment)),
	}))}.read(raw)
}

var codexNetworkAmendment = codexObject{"action": req(oneOf("allow", "deny")), "host": req(isString)}

// MaxCodexReason bounds a command's request's reason, in bytes of its text
// as it decodes (whatever its JSON spelling).
const MaxCodexReason = 4096

// codexReason is a reason a command's request may carry: a string whose
// decoded text is at most MaxCodexReason bytes, the empty string and one of
// spaces alone too.
func codexReason(raw json.RawMessage) bool {
	var s string
	return isString(raw) && json.Unmarshal(raw, &s) == nil && len(s) <= MaxCodexReason
}

// codexCommandApproval is item/commandExecution/requestApproval's params
// as the driver takes them: what it asks no more than its item showed, and
// its reason, which the card shows with the command and the folder. A
// network context, added permissions, a sub-approval or another
// environment are values the card does not show: present (not null), the
// request is not read; so is a reason past its bound or of another type.
var codexCommandApproval = codexObject{
	"threadId":                        req(isString),
	"turnId":                          req(isString),
	"itemId":                          req(isString),
	"startedAtMs":                     req(isInt),
	"kind":                            opt(equals("command")),
	"environmentId":                   null(equals("local")),
	"command":                         req(isString),
	"cwd":                             req(isString),
	"commandActions":                  null(arrayOf(codexCommandAction)),
	"proposedExecpolicyAmendment":     null(arrayOf(isString)),
	"proposedNetworkPolicyAmendments": null(arrayOf(closedObject(codexNetworkAmendment))),
	"availableDecisions":              null(arrayOf(codexDecision)),
	"reason":                          null(codexReason),
	"networkApprovalContext":          absentOrNull,
	"additionalPermissions":           absentOrNull,
	"approvalId":                      absentOrNull,
}

// codexFileChangeApproval is item/fileChange/requestApproval's params: no
// reason and no root to write under.
var codexFileChangeApproval = codexObject{
	"threadId":    req(isString),
	"turnId":      req(isString),
	"itemId":      req(isString),
	"startedAtMs": req(isInt),
	"reason":      absentOrNull,
	"grantRoot":   absentOrNull,
}

// codexSandbox is the resume answer's sandbox (SandboxPolicy), closed by
// its type; a member the schema gives a default may be absent.
var codexSandbox = func(raw json.RawMessage) bool {
	var kind string
	field(object(raw), "type", &kind)
	switch kind {
	case "dangerFullAccess":
		return codexObject{"type": req(isString)}.read(raw)
	case "readOnly":
		return codexObject{"type": req(isString), "networkAccess": opt(isBool)}.read(raw)
	case "externalSandbox":
		return codexObject{"type": req(isString), "networkAccess": opt(oneOf("restricted", "enabled"))}.read(raw)
	case "workspaceWrite":
		return codexObject{"type": req(isString), "writableRoots": opt(arrayOf(isString)), "networkAccess": opt(isBool),
			"excludeTmpdirEnvVar": opt(isBool), "excludeSlashTmp": opt(isBool)}.read(raw)
	}
	return false
}

// codexProfile is the resume answer's activePermissionProfile where it is
// an object: its id, and the profile it extends.
var codexProfile = codexObject{"id": req(isString), "extends": null(isString)}
