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
//     WholeLessHistory (the oldest lines left out to fit: Omitted); None
//     only where ScreenBound was past maxBytes. Inexact names what the bytes
//     do not bring a fresh xterm.js to exactly (the limits, below).
//   - ScreenBound, SnapshotCost, SerializeCost(maxBytes): upper bounds in
//     bytes, known before a snapshot is taken: what Serialize writes with no
//     history; what a snapshot holds while it lives (at most the budget and
//     the screens' allowance); what Serialize works in (about 4.1 MiB at
//     MaxStateBytes). Snapshot.Held is what one holds.
//   - HistoryState, HistoryRows, Capture: the history's rows as xterm.js's
//     selection gives their text (history.go), for the copied-output check.
//   - Usable: false once the budget dropped something on the screen, until
//     the terminal is made anew.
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
//     sizes its list only while it holds lines): when next up it scrolls
//     into history of its own, which a late window's does not.
//
// Not written exactly at all (the state differs as written; limits_test.go
// holds each to these words):
//
//   - cells the alternate screen keeps past a narrower width, a wide
//     character without its second half, a wide character's second half
//     alone where print cannot leave it, a row of empty cells with a pen to
//     its end, a cell whose characters print would not give: a late window
//     shows them blank or as print makes them;
//   - the cursor past the last column over a cell emptied since, or further
//     past it than one: a late window has it in the last column or just past
//     it; a saved cursor below the last line: a late window has one on the
//     screen;
//   - a character a mark after the cut joins, printed again under insert
//     mode: a late window shows it twice, the rest of its line one place on;
//     one the cursor has left since: the mark lands as a late window's print
//     puts it;
//   - a pen or character set only a restored cursor makes where no saved
//     cursor holds it: the pen's colours as SGR makes them, the character set
//     as designated;
//   - a link xterm let go on the alternate screen's last row: the link reads
//     as the cells' own;
//   - lines kept below the screen, a wrapped line on a terminal of one row: as
//     the program last drew them; an alternate screen of another height: a
//     late window shows the normal screen;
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
// mouse reports (the modes that ask for them are kept). What xterm ignores
// is ignored the same way. A write whose handler throws in xterm (ED 1 at the
// last column with no line below the screen; a list's own checks) leaves
// xterm parsing nothing more; the model does the same (it is wedged).
//
// # Its bounds
//
// Not ports, and named in Inexact when met: the budget (budget.go says what
// each kind does at it); 32 code points a cell; 8 KiB a string an OSC
// carries; 65,536 links, 4 MiB of their text, 262,144 markers; a repeat
// whose copies xterm would make into one array of a gigabyte or more (it
// throws or hangs the page).
package xterm
