package xterm

import (
	"fmt"
	"math/rand"
	"strings"
)

// The corpora of every handler that changes a buffer or a mode, each a case
// of its own with cuts, compared with xterm.js by the browser's differential
// spec (the model, the written state and the promise). A case's text is made-up words only.

func cuts(c *corpusCase, why string) {
	c.Cuts = append(c.Cuts, cut{At: len(c.Steps), Why: why})
}

func add(c *corpusCase, chunks ...string) {
	for _, s := range chunks {
		c.Steps = append(c.Steps, w(s))
	}
}

func filled(rows int, word string) string {
	var b strings.Builder
	for i := 0; i < rows; i++ {
		fmt.Fprintf(&b, "\x1b[3%dm%s %02d %s\x1b[0m\r\n", i%8, word, i, strings.Repeat("~", i%17))
	}
	return b.String()
}

const huge = "2147483647"

// big is a count past any screen that xterm.js still carries out in the
// browser: it runs IL, DL, SU, SD, CHT, CBT and REP one step a count (a
// REP of 2^31-1 first allocates gigabytes and throws), so the browser's
// cases use this; the Go tests of the worst chunks use huge.
const big = "99999"

func handlerCorpora() []corpusCase {
	var out []corpusCase
	{
		c := corpusCase{Name: "lines inserted, deleted and scrolled in regions", Cols: 40, Rows: 12, Scrollback: 30}
		add(&c, filled(30, "alpha"), "\x1b[3;9r\x1b[5;1H\x1b[2L\x1b[M\x1b[1;31mred\x1b[0m")
		cuts(&c, "IL and DL inside a region")
		add(&c, "\x1b[2S\x1b[T\x1b[4;1H\x1b["+big+"L\x1b[1;1H\x1b[5L", "\x1b[3;1H\x1bM\x1bM\x1bD\x1bE")
		cuts(&c, "huge IL, SU, SD, RI at the top of the region, IND, NEL")
		add(&c, "\x1b[12;1Hbelow\x1b[2M\x1b[r\x1b[12;1H\n\n\x1b[42m\x1b["+big+"S\x1b[0m", "\x1b[5;20r\x1b[20;1H\r\nx\x1b[r")
		cuts(&c, "a region past the screen refused, SU of everything in a colour")
		add(&c, "\x1b[2;11r\x1b[11;1H"+strings.Repeat("line in region\r\n", 15)+"\x1b[r\x1bM\x1b[H\x1bM\x1bM")
		out = append(out, c)
	}
	{
		c := corpusCase{Name: "characters inserted, deleted, erased; protected cells", Cols: 30, Rows: 8, Scrollback: 10}
		add(&c, "0123456789日本語abcdefghij\r\n", "\x1b[1;5H\x1b[3@\x1b[1;12H\x1b[2P\x1b[1;20H\x1b[5X")
		cuts(&c, "ICH, DCH, ECH over wide characters")
		add(&c, "\x1b[2;1H\x1b[1\"qprotected\x1b[0\"q plain\x1b[2;3H\x1b[?K\x1b[3;1Hmore\x1b[1\"qP\x1b[2\"qtext\x1b[?1J")
		cuts(&c, "DECSCA, DECSEL, DECSED")
		add(&c, "\x1b[44m\x1b[4;5H\x1b[1K\x1b[5;5H\x1b[K\x1b[6;1Hwords\x1b[2K\x1b[7;3H\x1b[J\x1b[0m\x1b[1;1H\x1b["+huge+"@\x1b[2;1H\x1b["+huge+"P\x1b[3;1H\x1b["+huge+"X")
		cuts(&c, "EL and ED in a colour, huge counts")
		add(&c, "\x1b[H\x1b[2J\x1b[3J"+filled(12, "beta"), "\x1b[3J\x1b[?2J\x1b[1\"qkeep\x1b[0\"q\x1b[2J")
		out = append(out, c)
	}
	{
		c := corpusCase{Name: "tab stops", Cols: 50, Rows: 6, Scrollback: 5}
		add(&c, "a\tb\tc\x1b[3g\td\r\x1b[5C\x1bH\x1b[12C\x1bH\r\te\tf\x1b[2Z!")
		cuts(&c, "HTS, TBC 3, HT, CBT")
		add(&c, "\r\n\x1b[g\x1b["+big+"I|\x1b["+big+"Z|\x1b[1;50Hx\tq\r\n\x1b[10C\x1b[0g\t*")
		cuts(&c, "huge CHT and CBT, a tab at the pending wrap")
		c.Steps = append(c.Steps, resize(20, 6))
		add(&c, "\r\n\t1\t2\t3")
		cuts(&c, "after a narrower resize")
		c.Steps = append(c.Steps, resize(70, 6))
		add(&c, "\r\n\t1\t2\t3\t4\t5\t6\t7\t8\t9")
		out = append(out, c)
	}
	{
		c := corpusCase{Name: "character sets", Cols: 60, Rows: 8, Scrollback: 5}
		var b strings.Builder
		for _, f := range "0AB4C5RQKYE6ZH7=" {
			fmt.Fprintf(&b, "\x1b(%c#$@[\\]^_`{|}~qx\x1b(B\r\n", f)
		}
		add(&c, b.String())
		cuts(&c, "every set in G0")
		add(&c, "\x1b)0\x0eqqq\x0fqqq\x1b*A\x1bn#\x1b+0\x1boq\x1b|x\x1b}#\x1b~q\x1b%G#")
		cuts(&c, "G1 to G3 by SO, SI, LS2, LS3, LS1R..LS3R, ESC % G")
		add(&c, "\x1b(0\x1b7\x1b(Bqq\x1b8qq\x1b[!pqq\x1b(0\x1b[sx\x1b(B\x1b[ux\x1b/A\x1b(Xx")
		cuts(&c, "a saved set, DECSTR, ESC / and an unknown set")
		add(&c, "\x1b)0\x0e\x1bcqq")
		out = append(out, c)
	}
	{
		c := corpusCase{Name: "links: ids, runs, pruning", Cols: 40, Rows: 6, Scrollback: 8}
		add(&c, "\x1b]8;;http://a.example.com/x\x1b\\one\x1b]8;;\x1b\\ \x1b]8;id=k;http://b.example.com\x07two\x1b]8;;\x07\r\n")
		add(&c, "\x1b]8;id=k;http://b.example.com\x07again\x1b]8;;\x07 \x1b]8;id=k;http://c.example.com\x07other\x1b]8;;\x07\r\n")
		cuts(&c, "links with and without ids")
		add(&c, "\x1b]8;;http://long.example.com/held\x1b\\h"+strings.Repeat("\n", 20)+"after")
		cuts(&c, "a link held by the pen while its line scrolls away")
		add(&c, "\x1b]8;;\x1b\\\r\n\x1b]8;;http://d.example.com\x1b\\\x1b[1\"qkept\x1b[0\"q\x1b]8;;\x1b\\\x1b[?2J\x1b[Hx")
		cuts(&c, "a protected linked cell after DECSED cleared its line's marker")
		add(&c, "\x1b]8;;http://e.example.com\x1b\\e\x1b[2J\x1b[Hstill")
		cuts(&c, "the pen's link after ED 2 cleared its only line")
		add(&c, "\x1b[2;5r\x1b[5;1H\x1b]8;;http://f.example.com\x1b\\f\x1b]8;;\x1b\\\n\n\n\x1b[r\x1b[2;1H\x1b[2K")
		cuts(&c, "a region scroll leaves the marker behind")
		add(&c, "\x1b[?1049h\x1b]8;;http://g.example.com\x1b\\alt\x1b[?1049l\x1b]8;id=z;http://h.example.com\x1b\\z\x1bc\x1b]8;id=z;http://h.example.com\x1b\\z2")
		out = append(out, c)
	}
	{
		c := corpusCase{Name: "SGR in every form", Cols: 40, Rows: 6, Scrollback: 5}
		add(&c, "\x1b[1;2;3;4;5;7;8;9;53mA\x1b[22;23;24;25;27;28;29;55mB\x1b[38;5;200;48;5;17mC\x1b[38;2;1;2;3;48;2;250;251;252mD")
		cuts(&c, "flags, 256 colours, true colours")
		add(&c, "\x1b[38:2::10:20:30mE\x1b[48:5:99mF\x1b[58:2::1:2:3;4:3mG\x1b[4:0mH\x1b[21mI\x1b[59mJ\x1b[58;5;9mK\x1b[39;49mL\x1b[91;102mM\x1b[0;4:5mN")
		cuts(&c, "colons, underline styles and colours, SGR 59")
		add(&c, "\x1b[38;2;"+huge+";-1;300mO\x1b[38;5mP\x1b[38;2;1mQ\x1b[38:5:1:2:3:4:5:6:7mR\x1b[100;107;100mS\x1b[mT")
		cuts(&c, "huge and short colours")
		add(&c, "\x1b[;;;1;;;4mU\x1b[0m")
		out = append(out, c)
	}
	{
		c := corpusCase{Name: "modes", Cols: 30, Rows: 8, Scrollback: 5}
		add(&c, "\x1b[?1h\x1b[?66h\x1b=\x1b[?2004h\x1b[?1004h\x1b[?1000h\x1b[?1006h\x1b[?12l\x1b[?25l\x1b[3 q\x1b[?2026h")
		cuts(&c, "keys, paste, focus, mouse, cursor modes")
		add(&c, "\x1b[?2026l\x1b[?1002h\x1b[?1016h\x1b[?9h\x1b[?1003h\x1b[?1003l\x1b[?1006l\x1b>\x1b[0 q\x1b[6 q\x1b[?25h\x1b[ q")
		cuts(&c, "more mouse and shapes")
		add(&c, "\x1b[20hline\nfeed\x1b[20l\nnext\x1b[?7l"+strings.Repeat("w", 40)+"\x1b[?7h\r\n\x1b[4hins\x1b[1Gab\x1b[4l")
		cuts(&c, "LNM, autowrap off, insert")
		add(&c, "\x1b[3;6r\x1b[?6h\x1b[1;1Horigin\x1b[10;1Hclamp\x1b[?6l\x1b[r\x1b[8;1H"+strings.Repeat("r", 35)+"\x1b[?45h\b\b\b\b\b\b\b\bX\x1b[?45l\b")
		cuts(&c, "origin mode, reverse wrap over a wrapped line")
		add(&c, "\x1b[?1048h\x1b[2;2H\x1b[?1048l*")
		out = append(out, c)
	}
	{
		c := corpusCase{Name: "DECSTR, RIS, DECALN, titles", Cols: 30, Rows: 6, Scrollback: 5}
		add(&c, "\x1b]0;first title\x07\x1b]1;icon\x07\x1b]2;second\x1b\\\x1b[4h\x1b[?6h\x1b[2;4r\x1b[1;31;4:2m\x1b7\x1b[!p after")
		cuts(&c, "titles, then DECSTR")
		add(&c, "\x1b[?25l\x1b[1;4:3;58;5;3m\x1b#8\x1b[3;3Hx")
		cuts(&c, "DECALN with an underline style in the pen")
		add(&c, "\x1b]0;\x07\x1b]2\x07\x1b]x;y\x07\x1bc after reset")
		cuts(&c, "empty titles, RIS")
		// A title past the model's bound is named over it (no later cut is judged).
		add(&c, "\x1b]2;"+strings.Repeat("t", 9000)+"\x07\x1b]0;\x07\x1b]2;kept")
		out = append(out, c)
	}
	{
		c := corpusCase{Name: "colours a program sets", Cols: 20, Rows: 4, Scrollback: 2}
		add(&c, "\x1b]4;1;rgb:ff/00/80;2;#123;3;rgb:f/e/d;4;#112233445566;5;?;300;#fff;x;#fff;7\x07")
		cuts(&c, "OSC 4 in several forms")
		add(&c, "\x1b]10;#abcdef;rgb:1234/5678/9abc;#010203\x07\x1b]11;?\x07\x1b]12;nonsense\x07\x1b]4;9;RGB:AA/BB/CC\x07")
		cuts(&c, "OSC 10 setting three, a query, a bad colour")
		add(&c, "\x1b]104;1;3\x07\x1b]110\x07\x1bc\x1b]4;6;#a0b0c0\x07")
		cuts(&c, "OSC 104 some, 110, RIS keeps them")
		add(&c, "\x1b]104\x07\x1b]111\x07\x1b]112;x\x07")
		out = append(out, c)
	}
	{
		c := corpusCase{Name: "the parser's states", Cols: 40, Rows: 6, Scrollback: 5}
		add(&c, "a\x1bP1$qm\x1b\\b\x1bPq#0;2;0;0;0\x18c\x1bX sos \x1b\\d\x1b^pm\x9ce\x1b_apc\x1b\\f")
		cuts(&c, "DCS, SOS, PM, APC")
		add(&c, "\u0084\u0085x\u0088\u008dy\u0090junk\u009cz\u009b31mred\u009b0m\u009d2;c1 title\u009c")
		cuts(&c, "C1 controls as UTF-8")
		var p strings.Builder
		p.WriteString("\x1b[")
		for i := 0; i < 40; i++ {
			fmt.Fprintf(&p, "%d;", 31+i%7)
		}
		p.WriteString("m40\x1b[1:2:3:4:5:6:7:8:9:10:11:12:13:14:15:16:17:18:19:20:21:22:23:24:25:26:27:28:29:30:31:32:33:34m")
		add(&c, p.String(), "\x1b[1;2 $ ?q\x1b[?1;2>h\x1b[31\x1b[32mesc\x1b[33\x18can\x1b[34\x1asub\x1b[0m")
		cuts(&c, "40 parameters, 34 sub-parameters, ignore, ESC, CAN and SUB inside a CSI")
		add(&c, "\x1b[3", "1;4", "2m", "split\x1b]2;sp", "lit\x07", "\xe6", "\x97\xa5", "\xf0\x9f", "\x9a\x80", "\xe6\x80", "x\xc3")
		cuts(&c, "sequences and characters cut by reads, a broken UTF-8 character")
		add(&c, "\xa9 ok\x1b[0m")
		out = append(out, c)
	}
	{
		c := corpusCase{Name: "a write that throws in xterm", Cols: 20, Rows: 4, Scrollback: 10}
		add(&c, "top\x1b[4;1H"+strings.Repeat("z", 20))
		cuts(&c, "the cursor at the last column of the last row, no line below")
		add(&c, "\x1b[1Jafter the throw", "more")
		cuts(&c, "after ED 1 threw")
		c.Steps = append(c.Steps, resize(30, 5))
		add(&c, "still nothing")
		out = append(out, c)
	}
	{
		c := corpusCase{Name: "re-wrap and resize whole", Cols: 30, Rows: 8, Scrollback: 20}
		var b strings.Builder
		for i := 0; i < 15; i++ {
			fmt.Fprintf(&b, "\x1b[3%dm%02d %s日本語é 👍 \x1b[0m\r\n", i%8, i, strings.Repeat("wrap ", i%9))
		}
		add(&c, b.String(), "\x1b7prompt "+strings.Repeat("日", 20))
		cuts(&c, "wrapped lines with wide characters, a saved cursor")
		for _, sz := range [][2]int{{17, 8}, {9, 5}, {31, 12}, {4, 3}, {45, 4}, {29, 9}} {
			c.Steps = append(c.Steps, resize(sz[0], sz[1]))
			add(&c, fmt.Sprintf("~%d", sz[0]))
			cuts(&c, fmt.Sprintf("after a resize to %d x %d", sz[0], sz[1]))
		}
		add(&c, "\x1b8\x1b[?1049h"+strings.Repeat("alt ", 20))
		c.Steps = append(c.Steps, resize(10, 3))
		c.Steps = append(c.Steps, resize(50, 10))
		add(&c, "\x1b[?1049lback")
		cuts(&c, "the alternate screen through two resizes")
		c.Steps = append(c.Steps, resize(1, 0))
		c.Steps = append(c.Steps, resize(2, 1))
		add(&c, "tiny")
		out = append(out, c)
	}
	{
		c := corpusCase{Name: "repeats", Cols: 21, Rows: 5, Scrollback: 12}
		add(&c, "x\x1b[3b\r\n日\x1b[30b|\r\n\x1b[1;4;58;5;2mé\x1b["+big+"b\x1b[0m.")
		cuts(&c, "REP of a wide character on an odd width, a huge REP of a combined cell")
		add(&c, "\x1b[2;4ra\x1b[200b\x1b[r\x1b[5;1H\x1b[4hq\x1b[50b\x1b[4l")
		cuts(&c, "REP in a region, under insert mode")
		add(&c, "\x1b[?7lk\x1b[99999b\x1b[?7h\x1b]8;;http://r.example.com\x1b\\L\x1b[80b\x1b]8;;\x1b\\")
		cuts(&c, "REP without autowrap, REP with a link")
		add(&c, "\x1b[?1049hA\x1b["+big+"b\x1b[?1049l\x1b[1;1H\x1b[12;1H\x1b[2;5r\x1b[9;1Hz\x1b[100b")
		out = append(out, c)
	}
	{
		// Two limits of the promise no other case reaches (limits_test.go): a wide character's second half left alone by an
		// insert between its halves, with a character printed over its emptied first half; the character set a restored
		// cursor made, the alternate screen then up with a saved cursor of its own.
		c := corpusCase{Name: "what a late window is not written exactly", Cols: 20, Rows: 4, Scrollback: 10}
		add(&c, "ab\xe4\xb8\xadz\x1b[1;4H\x1b[@\x1b[1;3Hq")
		cuts(&c, "a wide character's second half alone where print cannot leave it")
		add(&c, "\r\n\x1b(0\x1b7\x1b(B\x1b8\x1b[?1049h")
		cuts(&c, "a character set only a restored cursor makes where no saved cursor holds it")
		add(&c, "lqqk\x1b[?1049lwords")
		out = append(out, c)
	}
	{
		// A terminal once taller, a full-screen program that filled the room it left by scrolling, a print with the cursor
		// high, then a growth: xterm adds rows to the full list without moving its base, and the lines under the cursor move.
		c := corpusCase{Name: "a growth that moves the lines under the cursor", Cols: 20, Rows: 8, Scrollback: 10}
		c.Steps = append(c.Steps, resize(20, 4))
		add(&c, "\x1b[?1049h\x1b[31mone\r\n\x1b[32mtwo\r\n\x1b[33mthree\r\n\x1b[34mfour\n\rfive\n\rsix\n\rseven\n\reight\x1b[2;1H\x1b[35mmark")
		c.Steps = append(c.Steps, resize(20, 6))
		cuts(&c, "a mark's character moved from under the cursor")
		add(&c, "\u0301 after\x1b[?1049l")
		out = append(out, c)
	}
	{
		// A print under insert mode, then a narrowing of the alternate screen through a wide character on its line: the
		// join outlives the resize, and the delete and the insert of the cell would clear the wide character's half.
		c := corpusCase{Name: "a print under insert mode, then a narrowing through a wide character", Cols: 10, Rows: 3, Scrollback: 10}
		add(&c, "\x1b[?1049h\x1b[1;7H\u65e5\x1b[1;2H\x1b[4hx")
		c.Steps = append(c.Steps, resize(8, 3))
		cuts(&c, "a character to join under insert mode, a wide character in the last column")
		add(&c, "\u0301y\x1b[4l\x1b[?1049l")
		out = append(out, c)
	}
	{
		// FuzzHistory's finds: the alignment pattern reaching slots past the list's end that a narrowing let go; a repeat of
		// a character a narrowing left before the cursor other than the one the join holds (a wide one; a lone mark).
		c := corpusCase{Name: "an alignment pattern and repeats after a narrowing", Cols: 9, Rows: 4, Scrollback: 12}
		add(&c, strings.Repeat("0", 29)+"\x1b[?6h")
		c.Steps = append(c.Steps, resize(48, 48))
		add(&c, "\x1b[2r\x1b#8")
		cuts(&c, "the alignment pattern under origin mode past the list's end")
		add(&c, "\x1b[?6l\x1b[r\x1b[H\x1b[2J000\u11000")
		c.Steps = append(c.Steps, resize(5, 48))
		add(&c, "\x1b[99999b")
		cuts(&c, "a repeat of a wide character a narrowing left before the cursor")
		add(&c, "\x1b[H\x1b[2J\u05930")
		c.Steps = append(c.Steps, resize(2, 4))
		add(&c, "\x1b[99999b")
		out = append(out, c)
	}
	// Sub-parameters past their bound (32), then ordinary parameters: a digit after the cut goes to the parameter it went to in
	// the stream (a private mode of five digits is ignored, a colour of two digits is that colour), each cut, a case each so
	// that what one changes is not undone by another.
	colons := strings.Repeat(":", 33)
	for _, p := range []struct{ why, before, after string }{
		{"a private mode's digits after exhausted sub-parameters", "\x1b[?" + colons + ";1004", "0h"},
		{"a colour's first digit after exhausted sub-parameters", "\x1b[" + colons + ";3", "1mred\x1b[m"},
		{"a parameter begun after exhausted sub-parameters", "\x1b[" + colons + ";", "4hins"},
		{"digits refused to a sub-parameter past the bound", "\x1b[" + colons + "5", "5;4hins"},
		{"sub-parameters exhausted over two parameters, a third begun", "\x1b[1" + strings.Repeat(":7", 20) + ";2" + strings.Repeat(":8", 12) + ":;", "4hins"},
		{"two parameters after exhausted sub-parameters", "\x1b[?" + colons + ";1;100", "4h"},
	} {
		c := corpusCase{Name: "ordinary parameters after exhausted sub-parameters: " + p.why, Cols: 30, Rows: 4, Scrollback: 5}
		add(&c, "words\r\n"+p.before)
		cuts(&c, "after the parameters")
		add(&c, p.after, " words after")
		out = append(out, c)
	}
	out = append(out, ignoreCutCases()...)
	out = append(out, frameCases()...)
	return append(out, stringCutCases()...)
}

// ignoreCutCases cut a window open inside a sequence the parser is ignoring
// (a prefix byte after the parameters, a parameter byte after an
// intermediate), and beside it in the states it is restored from, a case
// each: a letter of two bytes, digits, a final and text follow, and for a
// DCS the string's end. A late window ignores what the watching one ignores.
func ignoreCutCases() []corpusCase {
	var out []corpusCase
	for _, p := range []struct{ why, before, after string }{
		{"a CSI with a prefix byte after its first parameter", "\x1b[0<", "\u00e9123mX"},
		{"a CSI with a prefix byte after two zeros", "\x1b[00>", "\u00e9123mX"},
		{"a CSI with a question mark after its first parameter, then parameters", "\x1b[0?1;2", "\u00e9123mX"},
		{"a CSI opened by C1 with a prefix byte after its first parameter", "\u009b0=", "1;4hX"},
		{"a CSI with a prefix byte after a prefix", "\x1b[<<", "\u00e9123mX"},
		{"a CSI with a prefix byte after a private mode's number", "\x1b[?1<", "\u00e9123mX"},
		{"a CSI with a digit after an intermediate", "\x1b[$0", "\u00e9123mX"},
		{"a CSI with a prefix byte after a parameter", "\x1b[1<", "\u00e94hX"},
		{"a DCS with a prefix byte after its first parameter", "\x1bP0<", "\u00e9123mX\x1b\\Z"},
		{"a DCS with a question mark after two zeros", "\x1bP00?", "\u00e9123mX\x1b\\Z"},
		{"a DCS opened by C1 with a prefix byte after its first parameter", "\u00900<", "1$qm\u009cZ"},
		{"a DCS with a prefix byte after a prefix", "\x1bP??", "\u00e9123mX\x1b\\Z"},
		{"a DCS with a digit after an intermediate", "\x1bP$0", "\u00e9123mX\x1b\\Z"},
		{"a DCS with a prefix byte after a parameter", "\x1bP1<", "\u00e9123mX\x1b\\Z"},
		{"a CSI's first parameter", "\x1b[0", "\u00e9123mX"},
		{"a DCS's first parameter", "\x1bP0", "\u00e9123mX\x1b\\Z"},
		{"an OSC opened by C1 inside an ignored CSI", "\x1b[0<\u009d2;ti", "tle\x07X"},
	} {
		c := corpusCase{Name: "a cut inside a sequence: " + p.why, Cols: 30, Rows: 4, Scrollback: 5}
		add(&c, "words\r\n"+p.before)
		cuts(&c, "after "+fmt.Sprintf("%q", p.before))
		add(&c, p.after, " words after")
		out = append(out, c)
	}
	return out
}

// stringCutCases cut a window open inside each kind of string the parser
// can be in whose payload the model keeps none or only part of: an OSC of
// every number xterm handles, past the model's bound (8 KiB), and one xterm
// does not handle or that aborted; a DCS xterm answers and one it does not;
// SOS, PM and APC. What follows the cut would be a query, or a change, read
// alone: a late window must take it as the rest of the string, and do
// nothing with it.
func stringCutCases() []corpusCase {
	over := strings.Repeat("x", maxOSCData+1)
	list := []struct {
		name, before, open, rest string
		endBut                   []string
	}{
		{"OSC 10 past the bound, ended by a question mark", "", "\x1b]10;" + over, "?\x07", nil},
		{"OSC 11 past the bound, ended by a question mark", "", "\x1b]11;" + over, "?\x07", nil},
		{"OSC 12 past the bound, ended by a question mark", "", "\x1b]12;" + over, "?\x1b\\", nil},
		{"OSC 10 opened by C1 past the bound, ended by a question mark", "", "\u009d10;" + over, "?\u009c", nil},
		{"OSC 4 past the bound, ended by an index and a question mark", "\x1b]4;1;#102030\x07", "\x1b]4;" + over, "1;?\x07", nil},
		{"OSC 104 past the bound", "\x1b]4;1;#102030\x07", "\x1b]104;" + over, "\x07", nil},
		{"OSC 110 past the bound", "\x1b]10;#102030\x07", "\x1b]110;" + over, "\x07", []string{"palette"}},
		{"OSC 111 past the bound", "\x1b]11;#102030\x07", "\x1b]111;" + over, "\x07", []string{"palette"}},
		{"OSC 112 past the bound", "\x1b]12;#102030\x07", "\x1b]112;" + over, "\x07", []string{"palette"}},
		{"OSC 0 past the bound", "\x1b]0;before\x07", "\x1b]0;" + over, "tail\x07", []string{"title", "icon"}},
		{"OSC 1 past the bound", "\x1b]1;before\x07", "\x1b]1;" + over, "tail\x07", []string{"icon"}},
		{"OSC 2 past the bound", "\x1b]2;before\x07", "\x1b]2;" + over, "tail\x07", []string{"title"}},
		{"OSC 8 past the bound", "", "\x1b]8;" + over, "\x07", nil},
		{"an OSC no handler takes", "", "\x1b]7;" + over, "?\x07", nil},
		{"an OSC aborted by its number", "", "\x1b]1x" + over, "0;?\x07", nil},
		{"a DCS xterm answers", "", "\x1bP$q" + over, "m\x1b\\", nil},
		{"a DCS no handler takes", "", "\x1bP1;2|" + over, "?\x1b\\", nil},
		{"SOS", "", "\x1bX" + over, "?\x1b\\", nil},
		{"PM", "", "\x1b^" + over, "?\u009c", nil},
		{"APC", "", "\x1b_" + over, "?\x1b\\", nil},
	}
	var out []corpusCase
	for _, s := range list {
		c := corpusCase{Name: "a cut inside a string: " + s.name, Cols: 30, Rows: 4, Scrollback: 5}
		add(&c, "words before\r\n"+s.before, s.open)
		c.Cuts = append(c.Cuts, cut{At: len(c.Steps), Why: "inside the string", StringCut: true, EndBut: s.endBut})
		add(&c, s.rest, "words after\r\n")
		out = append(out, c)
	}
	return out
}

// The generated cases: a grammar of the sequences the handlers take, with
// random parameters (huge ones among them), cut into reads at random places
// and with resizes between, from a fixed seed. The browser judges the model
// against xterm.js at each cut and at the end.

func genToken(r *rand.Rand) string {
	num := func() string {
		switch r.Intn(10) {
		case 0:
			return big
		case 1:
			return ""
		case 2:
			return fmt.Sprint(r.Intn(1000))
		}
		return fmt.Sprint(r.Intn(12))
	}
	words := []string{"alpha", "beta", "日本", "é", "👍🏽", "─│┌", "가", "ab\tcd", "x", "  "}
	switch r.Intn(30) {
	case 0, 1, 2, 3, 4, 5, 6:
		return words[r.Intn(len(words))]
	case 7:
		return "\r\n"
	case 8:
		return string("\r\n\b\t\x0b\x0c\x0e\x0f"[r.Intn(8)])
	case 9:
		return "\x1b[" + num() + ";" + num() + "H"
	case 10:
		return "\x1b[" + num() + string("ABCDEFGIZabde`"[r.Intn(14)])
	case 11:
		return "\x1b[" + num() + string("JKLMPSTX@"[r.Intn(9)])
	case 12:
		return "\x1b[?" + num() + string("JK"[r.Intn(2)])
	case 13:
		return "\x1b[" + num() + ";" + num() + "r"
	case 14:
		modes := []string{"1", "6", "7", "25", "45", "47", "66", "1000", "1004", "1006", "1047", "1048", "1049", "2004", "2026", "12", "9", "1016"}
		return "\x1b[?" + modes[r.Intn(len(modes))] + string("hl"[r.Intn(2)])
	case 15:
		return "\x1b[" + []string{"4", "20"}[r.Intn(2)] + string("hl"[r.Intn(2)])
	case 16:
		sgr := []string{"0", "1", "2", "3", "4", "4:3", "7", "9", "21", "22", "24", "31", "42", "38;5;" + num(), "48;2;" + num() + ";" + num() + ";9", "58;5;3", "59", "53", "39", "49", "91", "107"}
		return "\x1b[" + sgr[r.Intn(len(sgr))] + "m"
	case 17:
		return "\x1b" + string("78DEHMc=>no|}~"[r.Intn(14)])
	case 18:
		return "\x1b" + string("()*+"[r.Intn(4)]) + string("0AB4K"[r.Intn(5)])
	case 19:
		return "\x1b[" + num() + string("gIZ"[r.Intn(3)])
	case 20:
		return "\x1b[" + num() + "b"
	case 21:
		return "\x1b[" + num() + " " + string("@Aq"[r.Intn(3)])
	case 22:
		return "\x1b[" + num() + "'" + string("}~"[r.Intn(2)])
	case 23:
		return "\x1b[" + num() + "\"q"
	case 24:
		return "\x1b[!p"
	case 25:
		return "\x1b#8"
	case 26:
		links := []string{"\x1b]8;;http://p.example.com\x1b\\", "\x1b]8;id=q;http://q.example.com\x07", "\x1b]8;;\x1b\\"}
		return links[r.Intn(len(links))]
	case 27:
		// Colours are the handler corpora's: a generated case's terminal is
		// not opened (an unopened xterm.js keeps no colours), for speed.
		return "\x1b]2;title " + num() + "\x07"
	case 28:
		return "\x1b[s"
	}
	return "\x1b[u"
}

func generatedCases(seed int64, n int) []corpusCase {
	r := rand.New(rand.NewSource(seed))
	var out []corpusCase
	for i := 0; i < n; i++ {
		c := corpusCase{Name: fmt.Sprintf("generated %d", i), Cols: 2 + r.Intn(40), Rows: 1 + r.Intn(12), Scrollback: r.Intn(20), Unopened: true}
		var stream strings.Builder
		for k := 20 + r.Intn(120); k > 0; k-- {
			stream.WriteString(genToken(r))
		}
		raw := []byte(stream.String())
		for len(raw) > 0 {
			if r.Intn(12) == 0 {
				c.Steps = append(c.Steps, resize(r.Intn(45), r.Intn(14)))
			}
			k := min(len(raw), 1+r.Intn(200))
			c.Steps = append(c.Steps, step{W: raw[:k]})
			raw = raw[k:]
			if r.Intn(4) == 0 {
				c.Cuts = append(c.Cuts, cut{At: len(c.Steps), Why: fmt.Sprintf("after step %d", len(c.Steps))})
			}
		}
		if len(c.Cuts) == 0 {
			c.Cuts = append(c.Cuts, cut{At: len(c.Steps) / 2, Why: "half way"})
		}
		out = append(out, c)
	}
	return out
}
