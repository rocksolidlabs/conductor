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
//     xterm.js of its size, in at most maxBytes (MaxStateBytes, 4 MiB, at
//     most) with at most maxLines lines of history, and what it is: Whole,
//     WholeLessHistory (the oldest lines left out to fit: Omitted) or None
//     (not even the screen and the modes fit: no bytes). Inexact names what
//     the bytes do not bring a fresh xterm.js to exactly.
//
// A Terminal is not safe for concurrent use: one lock guards Write, Resize
// and Snapshot; a Snapshot is written with no lock held. The model answers
// nothing a program asks (the viewers' own terminals do) and draws nothing.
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
