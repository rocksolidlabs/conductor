package proto

import (
	"strings"
	"testing"
)

// A key message names a standalone Escape and nothing else: read strictly,
// within its bound; one past its bound, with a field it does not know, or
// naming any other key is refused.
func TestAKeyMessageNamesEscapeAlone(t *testing.T) {
	m, err := DecodeKey([]byte(`{"t":"key","key":"escape"}`))
	if err != nil || m.Key != KeyEscape {
		t.Fatalf("%+v %v", m, err)
	}
	if b := MustControl(Key{T: CtlKey, Key: KeyEscape}); string(b[1:]) != `{"t":"key","key":"escape"}` {
		t.Fatalf("encoded %s", b[1:])
	}
	for name, payload := range map[string]string{
		"another key":              `{"t":"key","key":"tab"}`,
		"Escape's case":            `{"t":"key","key":"Escape"}`,
		"no key":                   `{"t":"key"}`,
		"a field it does not know": `{"t":"key","key":"escape","bytes":"\u001b[A"}`,
		"another message":          `{"t":"submit","key":"escape"}`,
		"past its bound":           `{"t":"key","key":"escape"` + strings.Repeat(" ", MaxKeyMessage) + `}`,
		"not JSON":                 `key escape`,
	} {
		if _, err := DecodeKey([]byte(payload)); err == nil {
			t.Fatalf("%s: taken", name)
		}
	}
}
