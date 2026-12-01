package agentproto

import (
	"bytes"
	"encoding/json"
)

// The Agent Client Protocol driver's JSON-RPC helpers.

// validID says raw is a JSON-RPC id: a string or an integer.
func validID(raw json.RawMessage) bool {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return len(s) <= 256
	}
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		_, err := n.Int64()
		return err == nil
	}
	return false
}

// idKey is an id as the driver keeps it: its JSON, compact.
func idKey(raw json.RawMessage) string {
	var b bytes.Buffer
	if json.Compact(&b, raw) != nil {
		return string(raw)
	}
	return b.String()
}

// extraFields says m holds a field, not null, that is not one of known.
func extraFields(m map[string]json.RawMessage, known []string) bool {
	for k, v := range m {
		if !contains(known, k) && !isNull(v) {
			return true
		}
	}
	return false
}
