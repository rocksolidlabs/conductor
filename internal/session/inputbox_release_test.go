package session

import "testing"

// Two corrections in the box's model (#1142): a key's release is no key, and
// an Enter written while the agent's prompt shows lets edited text go there
// and then.

// TestAKeysReleaseIsNoKey: in the kitty keyboard protocol a key's release
// (event 3) is no key: an Enter's release after typed text changes
// nothing, nor, after a dialog's Enter, does its release written at the
// prompt (it lets no edited text go); an arrow's release at an empty prompt
// and on text changes nothing; a repeat (event 2) is the key.
func TestAKeysReleaseIsNoKey(t *testing.T) {
	if st := boxModelAt(true, "pear", "\x1b[13;1:3u"); st.typed != "pear" || st.entered || st.edited {
		t.Errorf("an Enter's release after text: %+v", st)
	}
	if st := boxModelAt(true, "\x1b[1;1:3D"); !st.empty() {
		t.Errorf("an arrow's release at an empty prompt: %+v", st)
	}
	if st := boxModelAt(true, "pear", "\x1b[1;1:3D"); st.typed != "pear" || st.edited {
		t.Errorf("an arrow's release on text: %+v", st)
	}
	if st := boxModelAt(true, "pear", "\x1b[97;1:2u"); st.typed != "peara" || st.edited {
		t.Errorf("a key's repeat: %+v", st)
	}
	var b inputBox
	prompt := func() boxView { return boxView{prompt: true, fed: 9} }
	b.wrote([]byte("pear\x1b[D"), false, false, 1, prompt)
	b.wrote([]byte("\x1b[13;1u"), true, false, 2, prompt)
	b.wrote([]byte("\x1b[13;1:3u"), false, false, 3, prompt)
	if st := b.state(); !st.edited || st.entered {
		t.Errorf("a dialog's Enter released at the prompt: %+v", st)
	}
}

// boxModelAt is the model after writes, each its own write, on a screen
// that shows the agent's prompt or not.
func boxModelAt(prompt bool, writes ...string) boxState {
	var b inputBox
	for i, w := range writes {
		b.wrote([]byte(w), false, false, uint64(i+1), func() boxView { return boxView{prompt: prompt, fed: uint64(i + 1)} })
	}
	return b.state()
}

// TestAnEnterAtThePromptLetsEditedTextGoWithNoFrameAfterIt: edited text,
// Ctrl-U (which clears nothing the model knows), then an Enter written
// while the agent's prompt shows and no output after it: the line is typed
// and entered alone. The same Enter written while the agent loads lets
// nothing go: the line is held.
func TestAnEnterAtThePromptLetsEditedTextGoWithNoFrameAfterIt(t *testing.T) {
	s, p := newLocalWith(t, quiet(Options{PromptShape: builtInShape(t, "claude")}))
	sub := controller(t, s, "ann")
	drawFrame(t, s, p, claudePlaceholderBox)
	typeKeys(t, s, p, sub, "pear\x1b[D")
	drawFrame(t, s, p, claudeHolding("pear", false))
	typeKeys(t, s, p, sub, "\x15")
	drawFrame(t, s, p, claudePlaceholderBox)
	held(t, s, p, ErrBoxHoldsEditedText, "the edited text cleared, its placeholder showing")
	typeKeys(t, s, p, sub, "\r")
	typedAlone(t, s, p, "after an Enter at the prompt, nothing drawn")

	s, p = newLocalWith(t, quiet(Options{PromptShape: builtInShape(t, "claude")}))
	sub = controller(t, s, "ann")
	drawFrame(t, s, p, "\x1b[?2026h\x1b[2J\x1b[H ▐▛███▜▌   Claude Code\r\n\r\n   Loading…\x1b[?2026l")
	typeKeys(t, s, p, sub, "pear\x1b[D\r")
	drawFrame(t, s, p, claudePlaceholderBox)
	held(t, s, p, ErrBoxHoldsEditedText, "an Enter written while the agent loads")
}
