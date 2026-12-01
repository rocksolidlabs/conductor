// Package xterm keeps a session's terminal as the app's terminal keeps it: a
// Go port of the core of xterm.js 6.0.0 (MIT, Copyright (c) 2017-2019 The
// xterm.js authors; the source the app runs is
// web/node_modules/@xterm/xterm/src/common), so that a window that opens a
// session late can be given exactly what a window that watched from the
// start holds (issue 1228).
//
// Bytes and resizes go in (Terminal.Write, Terminal.Resize); the state comes
// out as bytes for a fresh xterm.js of the same size (Terminal.Serialize).
// It answers nothing a program asks (the viewers' own terminals do) and draws
// nothing.
//
// Each file names the xterm.js file it is ported from. Where xterm.js has a
// quirk, the port keeps it: the proof is a differential test against the
// real xterm.js (web/e2e/terminal-state.spec.ts), and a cleaner rule would be
// a different window.
//
// A Terminal is not safe for concurrent use: one goroutine feeds it, and a
// read takes the same lock as the feed.
package xterm
