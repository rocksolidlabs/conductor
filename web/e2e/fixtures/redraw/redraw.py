#!/usr/bin/env python3
"""A command-line program that draws as an agent's CLI does (issue 1228): what it printed scrolls up, and under it a box of
three lines (a rule as wide as the terminal, the prompt, a rule) that it draws again in place, each time inside a
synchronized update (DEC mode 2026): the cursor up to the box's first line, the rows from there erased, the box drawn. It
reads the terminal's size as it starts and again when told the size changed (SIGWINCH), and draws the box again then.

  redraw.py <tag> <control fifo> <state file>

It prints three screens of lines, then its box. A line written to the control FIFO is a step: `draw N` draws the box
again N times, as a CLI's spinner does while its agent works; `out N` prints N more lines above the box. The prompt line
says how many times the box was drawn (`> <tag> box #<draws>`). After every step the state file holds
`<draws> <cols> <rows> <lines printed>`, written whole (a rename), so that a test waits on the step itself."""

import os
import select
import signal
import sys

TAG, CTL, STATE = sys.argv[1], sys.argv[2], sys.argv[3]
BOX = 3
BSU, ESU = '\x1b[?2026h', '\x1b[?2026l'
# From the box's last line, where the cursor rests, to its first line's start, and every row from there down.
ERASE = '\r\x1b[%dA\x1b[J' % (BOX - 1)

draws = 0
printed = 0
cols, rows = 80, 24


def put(s):
    data = s.encode()
    while data:
        n = os.write(1, data)
        data = data[n:]


def measure():
    global cols, rows
    size = os.get_terminal_size(1)
    cols, rows = size.columns, size.lines


def box():
    rule = '=' * cols
    return '\r\n'.join([rule, f'> {TAG} box #{draws}'[:cols], rule])


def note():
    tmp = STATE + '.new'
    with open(tmp, 'w') as f:
        f.write(f'{draws} {cols} {rows} {printed}\n')
    os.rename(tmp, STATE)


def lines(n):
    global printed
    out = []
    for _ in range(n):
        printed += 1
        out.append(f'{TAG} line {printed}\r\n')
    return ''.join(out)


def draw(more=''):
    global draws
    draws += 1
    put(BSU + ERASE + more + box() + ESU)


def main():
    global draws
    measure()
    draws += 1
    put(lines(rows * 3) + box())
    note()
    r, w = os.pipe()
    os.set_blocking(w, False)
    signal.set_wakeup_fd(w)
    signal.signal(signal.SIGWINCH, lambda *_: None)
    ctl = os.open(CTL, os.O_RDONLY | os.O_NONBLOCK)
    # Held open so that the FIFO never reads as ended between two writers.
    keep = os.open(CTL, os.O_WRONLY)
    pending = b''
    try:
        while True:
            ready, _, _ = select.select([0, r, ctl], [], [])
            if r in ready:
                os.read(r, 512)
                measure()
                draw()
                note()
            if 0 in ready and not os.read(0, 512):
                return
            if ctl in ready:
                pending += os.read(ctl, 4096)
                while b'\n' in pending:
                    line, pending = pending.split(b'\n', 1)
                    parts = line.decode().split()
                    if len(parts) != 2:
                        continue
                    if parts[0] == 'draw':
                        for _ in range(int(parts[1])):
                            draw()
                    elif parts[0] == 'out':
                        draw(lines(int(parts[1])))
                    note()
    finally:
        os.close(keep)


main()
