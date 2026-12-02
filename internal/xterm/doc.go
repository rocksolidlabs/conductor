// Package xterm keeps a session's terminal as the app's terminal keeps it: a
// Go port of the core of xterm.js 6.0.0 (MIT, Copyright (c) 2017-2019 The
// xterm.js authors; the source the app runs is
// web/node_modules/@xterm/xterm/src/common), so that a window that opens a
// session late can be given exactly what a window that watched from the
// start holds (issue 1228).
//
// # The interface
//
//   - New(Options{Cols, Rows, Scrollback, MaxBytes}): a terminal as a fresh
//     xterm.js of that size holds it. Scrollback is the lines of history
//     (xterm's option); MaxBytes the budget for everything kept beside the
//     two screens (DefaultMaxBytes, 16 MiB, when 0). The screens are apart:
//     ScreensAllowance at most (the largest size a session can have).
//   - Terminal.Write(p): what the program wrote, in the chunks the viewers
//     get it. The work a chunk costs is bounded by its length, whatever it
//     asks for (a repeat of any count, erases of any size).
//   - Terminal.Resize(cols, rows): at the point of the stream where the
//     viewers apply theirs.
//   - Terminal.Snapshot(): the state at that moment, which nothing changes
//     after. Taking one copies a header a line (about 150 bytes) and the
//     links' index; the cells are shared until either side writes to them.
//   - Snapshot.Serialize(maxBytes, maxLines): the state written for a fresh
//     xterm.js of its size, or one the page has just reset (its begin: CAN,
//     reset(), resize()), in at most maxBytes (MaxStateBytes, 4 MiB, at most)
//     with at most maxLines lines of history, and what it is: Whole or
//     WholeLessHistory (the oldest lines left out to fit, or to begin on a
//     line's first row: Omitted); None only where ScreenBound was past
//     maxBytes. Where the history is cut (by maxLines or by maxBytes), the
//     first row written begins a line: a state holds at most one wrapped
//     line's rows less one fewer than it could, and none fewer where no
//     row kept begins a line. Inexact names what the bytes
//     do not bring a fresh xterm.js to exactly (the limits, below).
//   - FrameEnd(b, max): where the first frame of written bytes b ends when
//     they are sent in frames of at most max bytes: on a whole character
//     (xterm.js drops a character two writes split after a byte 0x80), a
//     fragment the state ends with sent as it is, last.
//   - ScreenBound, SnapshotCost, SerializeCost(maxBytes): upper bounds in
//     bytes, known before a snapshot is taken: what Serialize writes with no
//     history; what a snapshot holds while it lives (at most the budget and
//     the screens' allowance); what Serialize works in (about 4.1 MiB at
//     MaxStateBytes). Snapshot.Held is what one holds.
//   - HistoryState, HistoryRows, Capture, HeadLines: the history's rows as
//     xterm.js's selection gives their text (history.go), for the
//     copied-output check; HeadLines the first line a window shows whose
//     top is a given number of rows before the history's end, where that
//     row continues one it let go, every number in one walk.
//   - Usable: false once the budget dropped something on the screen, or one
//     call passed WorkBound units of work (work.go), until the terminal is
//     made anew; WhyUnusable says which. A model that gave up lets go of what
//     it held, takes no more bytes and writes no state.
//
// A Terminal is not safe for concurrent use: one lock (the caller's) guards
// every call on it; a Snapshot is written with no lock held. The model
// answers nothing a program asks (the viewers' own terminals do) and draws
// nothing.
//
// # The limits of the promise
//
// Each is named in Inexact where the state has it, with what a window that
// opens late then shows. The state as written is exact, and only later bytes
// can show the difference, for:
//
//   - a link without an id written in more than one run: hovering lights one
//     run of it (no buffer shows it);
//   - a link marked on other lines than xterm marked it: the link goes when
//     its last marked line goes, which differs (links without an id, whose
//     marks only a print makes);
//   - tab stops a wider size left past the last column: a later widening
//     sets others once the stops before them change;
//   - an alternate screen with room for more rows than the screen (xterm
//     sizes its list only while it holds lines: a terminal once taller):
//     when up it scrolls into rows of its own above what shows, which a late
//     window's does not, and a cursor saved on it before such a scroll is
//     restored that many rows lower in a late window;
//   - an OSC string past the model's bound (8 KiB), cut before its end: the
//     model let it go, and writes a string that takes the rest to its end
//     and does nothing; a late window says nothing back to it (a query in
//     what follows is not answered) and does not do what the watching
//     window's handler does with the whole string (a title, a colour, a
//     colour put back).
//
// What shows is exact (every row of both screens as xterm's renderer reads
// it, the cursors, the regions, the saved cursors as a restore puts them,
// the modes, the pen; the differential test judges these cuts on it), and
// the screens' lists hold otherwise, for:
//
//   - rows a list keeps out of view: the alternate screen's rows above what
//     shows (the room above, filled by a full-screen program that scrolls),
//     lines kept below the normal screen, and the last rows of a screen that
//     read past its list's end (xterm's own, after a growth into a full
//     list): a late window shows the same rows and keeps none out of view;
//     a later growth brings those rows into a watching window where a late
//     one adds blank rows, until the program draws them again;
//   - cells the alternate screen keeps past a narrower width (xterm sizes
//     its lines only to grow): they do not show; a later widening shows them
//     in a watching window, until the program draws those cells again;
//   - the alternate screen's saved cursor past its rows, saved while its
//     list held rows above what showed: read only by a restore after the
//     screen is entered again with no save between, where xterm puts the
//     cursor past the screen's end and a late window on the screen.
//
// Not written exactly at all (the state differs as written; limits_test.go
// holds each to these words):
//
//   - a wide character in the last column (the alternate screen narrowed
//     through one: no print puts one there), a wide character without its
//     second half, a wide character's second half alone where print cannot
//     leave it, a row of empty cells with a pen to its end, a cell whose
//     characters print would not give: a late window shows them blank or as
//     print makes them;
//   - the cursor past the last column over a cell emptied since, or further
//     past it than one: a late window has it in the last column or just past
//     it; a saved cursor below the last line: a late window has one on the
//     screen;
//   - a character a mark after the cut joins, under insert mode, where a
//     wide character's half meets the cells a delete and an insert of it
//     clear (a narrowing after the print): a late window shows it twice,
//     the rest of its line one place on; one the cursor has left since, or
//     whose cell has since another pen than the pen (a growth into a full
//     list moves the lines under the cursor): the mark lands as a late
//     window's print puts it;
//   - a pen or character set only a restored cursor makes where no saved
//     cursor holds it: the pen's colours as SGR makes them, the character set
//     as designated;
//   - a link xterm let go on the alternate screen's last row: the link reads
//     as the cells' own;
//   - a wrapped line on a terminal of one row: as the program last drew it;
//   - a write that threw in xterm: the watching window parses nothing more,
//     a late one goes on;
//   - over a bound of the model's (the budget, 32 code points a cell, 8 KiB
//     an OSC string, the links' table, a repeat xterm cannot make).
//
// # A port
//
// Each file names the xterm.js file it is ported from. Where xterm.js has a
// quirk, the port keeps it: the proof is a differential test against the
// real xterm.js (web/e2e/terminal-state.spec.ts), and a cleaner rule would be
// a different window. Left out, because none changes a buffer or a mode:
// answers to queries (DA, DSR, DECRQM, DECRQSS, colour and window reports),
// window operations (CSI t, DECCOLM: off in the app), the bell, focus and
// mouse reports (the modes that ask for them are kept). A state whose focus
// reports are on (DECSET 1004) makes a window that opens say its focus once
// as it reads the state, as a terminal does when the mode is set: in
// xterm.js, setting the mode asks for the report. What xterm ignores
// is ignored the same way. A write whose handler throws in xterm (ED 1 at the
// last column with no line below the screen; a list's own checks) leaves
// xterm parsing nothing more; the model does the same (it is wedged).
//
// # Its bounds
//
// Not ports, and named in Inexact when met: the budget (budget.go says what
// each kind does at it); 32 code points a cell; 8 KiB a string an OSC
// carries (a whole one past it is named at its end; one cut before its end
// is the limit above); 65,536 links, 4 MiB of their text, 262,144 markers; a repeat
// whose copies xterm would make into one array of a gigabyte or more (it
// throws or hangs the page). And one more that ends the model: the work of
// one call (Write, Resize, Capture, HistoryRows) is counted where it is
// done, and past WorkBound units (about 400 ms of work; the worst chunk and
// resize the gates measure cost under half of it) the model gives up.
package xterm
