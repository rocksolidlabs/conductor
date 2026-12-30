package session

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"unicode"

	"github.com/rocksolidlabs/conductor/internal/proto"
)

// A plan a chat's agent asks approval for with its own plan tool
// (docs/protocol.md, Permission requests): the tool's call comes to
// Conductor's prompt tool as any other, and is answered as any other, an
// allow approving the plan, a deny sending it back with what should be
// different. The session keeps the plan's text as a part of its own
// (PartPlan), which the page draws as it draws the agent's replies.

// PlanTool is Claude Code's plan tool, as its calls name it.
const PlanTool = "ExitPlanMode"

// PartPlan is a plan's text as the agent wrote it, a part of its request's
// entry, held while the request is open.
const PartPlan = "plan"

// MaxPlan bounds a plan's text, in bytes. A plan past it is asked about as
// any other call is.
const MaxPlan = 64 << 10

const (
	// PlanWords are the attention's message of a plan, fixed: the plan's own
	// words stay in the transcript.
	PlanWords = "The agent has a plan for you to approve."
	// PlanChangedWords is the refusal of a plan's request whose call was
	// announced with another plan: nobody is asked, and the agent can ask
	// again.
	PlanChangedWords = "The plan changed after you asked for its approval, so nobody has seen it yet. Call ExitPlanMode again to ask with the plan as it is now."
	// sentBackWords stand in the transcript for the plan tool's result where
	// the person wrote what should be different, which that result repeats.
	sentBackWords = "Sent back in the person's own words."
)

// plainPlan is the plain words' kind of a plan's request
// (permissionQuestions): its entry's stays its tool's.
const plainPlan = "plan"

// deniedWords stand in the transcript for the result of any other call denied
// with a reason, which that result repeats.
const deniedWords = "Denied in the person's own words."

// typedCall is a call whose result repeats what a person typed
// (protocolWay.typed), which its sender alone is shown: its digest, and the
// fixed words the transcript keeps in place of that result.
type typedCall struct{ digest, words string }

// typedWords are those fixed words for the answer a to r, "" for an answer in
// no words of the person's own.
func typedWords(r *openPermission, a proto.PermissionAnswer, allow bool) string {
	switch {
	case a.Text != "":
		return typedAnswerWords
	case allow || a.Message == "" && a.Revise == "":
		return ""
	case r.plain == plainPlan:
		return sentBackWords
	}
	return deniedWords
}

// drawnBlank are the letters that draw as blank: the Hangul fillers and the
// blank Braille pattern (the page's UNSEEN, web/app/utils/argComplete.ts).
const drawnBlank = "\u115f\u1160\u2800\u3164\uffa0"

// planOf is the plan the plan tool's input asks approval for, "" for one
// that stays a call like any other: an input with a member besides plan and
// planFilePath (what it grants would go unsaid), a plan that holds a control
// character but a tab or a line feed, begins with a byte-order mark (which a
// page's decoder drops), has no character a person can see, or is past
// MaxPlan.
func planOf(input []byte) string {
	var call map[string]json.RawMessage
	if json.Unmarshal(input, &call) != nil {
		return ""
	}
	plan := ""
	for k, v := range call {
		var s string
		if k != "plan" && k != "planFilePath" || !askedText(v, &s) {
			return ""
		}
		if k == "plan" {
			plan = s
		}
	}
	seen := func(r rune) bool {
		return !unicode.IsSpace(r) && !hiddenRune(r) && !strings.ContainsRune(drawnBlank, r)
	}
	if len(plan) > MaxPlan || strings.HasPrefix(plan, "\ufeff") || !strings.ContainsFunc(plan, seen) ||
		!noControlRunes(strings.NewReplacer("\n", "", "\t", "").Replace(plan)) {
		return ""
	}
	return plan
}

// entryPlan is plan as its entry names it.
func entryPlan(plan string, unasked bool) *EntryPlan {
	sum := sha256.Sum256([]byte(plan))
	return &EntryPlan{Bytes: len(plan), Sha256: hex.EncodeToString(sum[:]), Unasked: unasked}
}

// buildsUnasked says the driver d's agent asks nobody before it acts once
// its plan is approved: its word, where it says one (Claude Code's).
func buildsUnasked(d Protocol) bool {
	u, ok := d.(interface{ BuildsUnasked() bool })
	return ok && u.BuildsUnasked()
}
