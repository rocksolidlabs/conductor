package crew

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// The done lines of a ticket's run (#1333): its acceptance criteria read as
// lines, which each review of the run answers, met or not and how that was
// tried. They are the package's, as launched; a run no ticket launched has
// none, and neither has one whose ticket has no criteria: their reviews
// submit what they did before done lines.

const (
	// MaxDoneLines bounds the lines a review answers: the criteria past it
	// are answered together with the last (doneLines).
	MaxDoneLines = 50
	// maxDoneLine is a line's words as a task file and a result keep them,
	// in characters; ticket.md has the criteria whole.
	maxDoneLine = 300
	// maxLineHow is how a line was tried, in characters: with the line's
	// words, one repair finding (failedLines) within maxFindingText.
	maxLineHow = 500
)

// What a review's finding blocks the work for (Finding.Blocks), beside a
// done line that is not met.
const (
	BlocksBreak    = "break"    // a person would hit it
	BlocksSecurity = "security" // a security hole
	BlocksTest     = "test"     // a test beside the review fails: Conductor's own (tests.go)
)

// DoneLine is a done line as a review's task file lists it.
type DoneLine struct {
	N    int    `json:"n"` // from 1
	Text string `json:"text"`
}

// LineAnswer is a review's answer for one done line. Text is the line's
// words, which Conductor writes as it takes the result, whatever was sent.
type LineAnswer struct {
	N    int    `json:"n"`
	Met  bool   `json:"met"`
	How  string `json:"how"`
	Text string `json:"text,omitempty"`
}

var (
	listItem  = regexp.MustCompile(`^([ \t]*)(?:[-*+]|[0-9]{1,9}[.)])[ \t]+(\S.*)$`)
	taskBox   = regexp.MustCompile(`^\[[ xX]\][ \t]+`)
	mdHeading = regexp.MustCompile(`^ {0,3}#{1,6}(?:[ \t]|$)`)
	mdRule    = regexp.MustCompile(`^ {0,3}(?:(?:-[ \t]*){3,}|(?:\*[ \t]*){3,}|(?:_[ \t]*){3,})$`)
)

// doneLines reads acceptance criteria (Markdown) as lines: the items of
// its lists, each with what continues it or is nested in it, and its
// paragraphs, in the order they stand; headings and rules are neither.
// Each is on one line, cut to maxDoneLine characters. The lines past
// MaxDoneLines are answered with the last, which says so.
func doneLines(criteria string) []string {
	var out []string
	item, para := false, false // whether the line before is one's, the last of out
	indent := -1               // the lists' own, the first item's
	blank, fenced := false, false
	for line := range strings.Lines(criteria) {
		line = strings.TrimRight(line, " \t\r\n")
		text := strings.TrimSpace(line)
		in := len(line) - len(strings.TrimLeft(line, " \t"))
		fence := strings.HasPrefix(text, "```") || strings.HasPrefix(text, "~~~")
		if !fenced && !fence {
			if text == "" {
				blank, para = true, false
				continue
			}
			if mdHeading.MatchString(line) || mdRule.MatchString(line) {
				item, para = false, false
				continue
			}
			if m := listItem.FindStringSubmatch(line); m != nil && (indent < 0 || len(m[1]) <= indent+1) {
				if indent < 0 {
					indent = len(m[1])
				}
				out = append(out, taskBox.ReplaceAllString(m[2], ""))
				item, para, blank = true, false, false
				continue
			}
		}
		if fence {
			fenced = !fenced
		}
		if item && blank && in <= indent {
			item = false // a paragraph after the list
		}
		blank = false
		switch {
		case text == "":
		case item, para:
			out[len(out)-1] += " " + text
		default:
			out, para = append(out, text), true
		}
	}
	more := len(out) - MaxDoneLines
	if more > 0 {
		out = out[:MaxDoneLines]
	}
	for i, s := range out {
		s = strings.Join(strings.Fields(flatLine(s)), " ")
		if utf8.RuneCountInString(s) > maxDoneLine {
			s = string([]rune(s)[:maxDoneLine]) + "…"
		}
		out[i] = s
	}
	if more > 0 {
		out[MaxDoneLines-1] += fmt.Sprintf(" (and the %d lines after it in %s, answered together)", more, ticketFile)
	}
	return out
}

// doneLines is the lines a review of the run answers, none for a run with
// no package. The package is set once, before the run's first attempt.
func (r *run) doneLines() []string {
	if r.pkg == nil {
		return nil
	}
	return doneLines(r.pkg.p.Ticket.Acceptance)
}

// answersLines checks a review's answers against the run's done lines:
// each answered once, with how; and a needs_changes against what may send
// work back: a line not met, or a finding that blocks. An approval may
// leave a line not met (one that is another task's part): it says so, and
// the people reading see it.
func (r Result) answersLines(lines []string) error {
	bad := func(format string, args ...any) error {
		return fmt.Errorf("%w: "+format, append([]any{ErrBadResult}, args...)...)
	}
	if len(lines) == 0 {
		if len(r.DoneLines) > 0 {
			return bad("this run has no done lines to answer: leave doneLines out")
		}
		if r.Verdict == VerdictNeedsChanges && len(r.Findings) == 0 {
			return bad("needs_changes needs at least one finding")
		}
		return nil
	}
	answered := make([]bool, len(lines))
	unmet := false
	for _, a := range r.DoneLines {
		switch {
		case a.N < 1 || a.N > len(lines):
			return bad("there is no line %d: the ticket's done lines are 1 to %d", a.N, len(lines))
		case answered[a.N-1]:
			return bad("line %d is answered twice", a.N)
		case strings.TrimSpace(a.How) == "" || utf8.RuneCountInString(a.How) > maxLineHow:
			return bad("line %d needs how it was tried, at most %d characters", a.N, maxLineHow)
		}
		answered[a.N-1] = true
		unmet = unmet || !a.Met
	}
	var missing []string
	for i, ok := range answered {
		if !ok {
			missing = append(missing, fmt.Sprint(i+1))
		}
	}
	const how = "give each of the ticket's done lines in doneLines (or --line) its number, met or not, and how you tried it"
	switch len(missing) {
	case 0:
	case 1:
		return bad("line %s has no answer: %s", missing[0], how)
	default:
		return bad("lines %s have no answer: %s", strings.Join(missing, ", "), how)
	}
	blocks := slices.ContainsFunc(r.Findings, func(f Finding) bool { return f.Blocks != "" })
	switch {
	case r.Verdict == VerdictNeedsChanges && !unmet && !blocks:
		return bad("needs_changes names nothing that blocks: a done line not met, or a finding whose blocks is %s (a person would hit it) or %s (a security hole). With none of these, submit approved and keep your remarks as its findings", BlocksBreak, BlocksSecurity)
	case r.Verdict == VerdictApproved && blocks:
		return bad("a finding that blocks goes with needs_changes: submit that verdict, or leave blocks out of the finding")
	}
	return nil
}

// withLines is r with its answers in the lines' order, each with its
// line's words.
func (r Result) withLines(lines []string) Result {
	r.DoneLines = slices.Clone(r.DoneLines)
	slices.SortFunc(r.DoneLines, func(a, b LineAnswer) int { return a.N - b.N })
	for i := range r.DoneLines {
		r.DoneLines[i].Text = lines[r.DoneLines[i].N-1]
	}
	return r
}

// repairFindings is what a review's needs_changes asks the next attempt to
// address: each done line not met, then the review's findings. The lines
// come first, as a task file cuts findings from the last.
func (r Result) repairFindings() []Finding {
	var out []Finding
	for _, a := range r.DoneLines {
		if !a.Met {
			out = append(out, Finding{Severity: "blocker", Message: fmt.Sprintf("Done line %d is not met: %s (how it was tried: %s)", a.N, a.Text, strings.TrimSpace(a.How))})
		}
	}
	return append(out, r.Findings...)
}

// writeDoneLines writes a review's part on the ticket's done lines into
// task.md: the lines by number and what is asked of each.
func writeDoneLines(b *strings.Builder, f TaskFile) {
	if len(f.DoneLines) == 0 && !f.linesCut {
		return
	}
	fmt.Fprintf(b, "## The ticket's done lines\n\nAnswer for %s, by its number: met or not, and how you tried it (at most %d characters). `%s/%s` has them whole, under its acceptance criteria.\n\n", f.linesAsked("each"), maxLineHow, taskDir, ticketFile)
	if f.linesCut {
		fmt.Fprintf(b, "They are `doneLines` in `%s/%s`.\n\n", taskDir, taskMoreFile)
	}
	for _, l := range f.DoneLines {
		fmt.Fprintf(b, "%d. %s\n", l.N, l.Text)
	}
	if len(f.DoneLines) > 0 {
		b.WriteString("\n")
	}
	b.WriteString("Try each that you answer on the candidate, as a person would meet it. A line that holds in ordinary use is met: a case that needs several rare things at once is a remark, not a line that fails. One that is not this task's part is answered not met, saying so in how; that alone is no reason to send the work back.\n\n" +
		"`needs_changes` is for three things: a line this task should meet that fails, a break a person would hit (a finding with `blocks` `break`), or a security hole (`blocks` `security`). Any other remark is a finding of an `approved`.\n\n")
}

// LinesWords counts the lines a review found met, "" with no answers.
func LinesWords(answers []LineAnswer) string {
	if len(answers) == 0 {
		return ""
	}
	met := 0
	for _, a := range answers {
		if a.Met {
			met++
		}
	}
	return fmt.Sprintf("%d of %d done lines met", met, len(answers))
}
