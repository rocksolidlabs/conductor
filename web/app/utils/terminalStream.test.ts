import { describe, expect, it } from 'vitest'
import { STATE_FORMAT } from './protocol'
import { BEGIN_BYTE, MAX_BARRIERS, TerminalStream, type OwedFit, type StreamTerminal } from './terminalStream'

/**
 * A terminal whose writes wait in a queue as xterm.js's do: `parse()` takes them in order and runs each one's callback once it is
 * taken, before the next. What happened is a list, in order.
 */
class FakeTerminal implements StreamTerminal {
  cols = 80
  rows = 24
  log: string[] = []
  queue: Array<{ data: Uint8Array; cb?: () => void }> = []
  write(data: Uint8Array, cb?: () => void) {
    this.queue.push({ data, cb })
  }
  reset() {
    this.log.push('reset')
  }
  resize(cols: number, rows: number) {
    this.cols = cols
    this.rows = rows
    this.log.push(`resize ${cols}x${rows}`)
  }
  /** Parses every write queued, in order, and those its callbacks write. */
  parse() {
    while (this.queue.length) {
      const { data, cb } = this.queue.shift()!
      if (data.length) this.log.push(data.length === 1 && data[0] === BEGIN_BYTE ? 'CAN' : `bytes ${new TextDecoder().decode(data)}`)
      cb?.()
    }
  }
}

function setup() {
  const term = new FakeTerminal()
  const calls = { giveUp: 0, fits: [] as OwedFit[], ended: 0 }
  const stream = new TerminalStream({ giveUp: () => calls.giveUp++, fit: (k) => calls.fits.push(k), ended: () => calls.ended++ })
  stream.term = term
  /** Bytes of the session, as the view writes them (straight into the queue). */
  const bytes = (s: string) => term.write(new TextEncoder().encode(s))
  return { term, stream, calls, bytes }
}

const welcome = (cols: number, rows: number, replay?: 'state' | 'raw' | 'none') => ({ cols, rows, ...(replay ? { replay } : {}) })

describe('the terminal stream', () => {
  it('begins at a welcome after every byte before it: CAN as a byte, then the terminal at the welcome size', () => {
    const { term, stream, bytes } = setup()
    stream.connect(5000)
    bytes('old')
    stream.welcome(welcome(120, 40), false)
    expect(term.queue[1]!.data).toEqual(new Uint8Array([0x18]))
    expect(term.queue[1]!.data).toBeInstanceOf(Uint8Array)
    bytes('replay')
    term.parse()
    expect(term.log).toEqual(['bytes old', 'CAN', 'resize 120x40', 'reset', 'bytes replay'])
  })

  it('resizes at a resize after the replay before it, never before it is drawn', () => {
    const { term, stream, bytes } = setup()
    stream.connect(5000)
    stream.welcome(welcome(160, 30, 'state'), false)
    bytes('written at 160')
    stream.barrier(() => term.resize(90, 30))
    bytes('after')
    stream.ready()
    expect(term.log).toEqual([])
    term.parse()
    expect(term.log).toEqual(['CAN', 'resize 160x30', 'reset', 'bytes written at 160', 'resize 90x30', 'bytes after'])
  })

  it("a welcome's own generation: an older welcome's ready barrier does nothing", () => {
    const { term, stream, calls } = setup()
    stream.connect(5000)
    stream.welcome(welcome(80, 24, 'state'), true)
    stream.ready()
    // A welcome that replaces it on the same connection (a relay's) before the first's ready is reached.
    stream.welcome(welcome(100, 30, 'state'), false)
    expect(stream.owe('fit')).toBe(true)
    term.parse()
    // The first welcome's ready did nothing: no end marked, and the second's replay is still being read, its fit still owed.
    expect(calls.ended).toBe(0)
    expect(calls.fits).toEqual([])
    expect(stream.replaying()).toBe(true)
    expect(stream.owed()).toBe('fit')
    // Its begin was fenced too: the terminal began once, at the second welcome.
    expect(term.log.filter((l) => l.startsWith('resize'))).toEqual(['resize 100x30'])
    stream.ready()
    term.parse()
    expect(stream.replaying()).toBe(false)
    expect(calls.fits).toEqual(['fit'])
  })

  it('a callback of an older connection or terminal does nothing', () => {
    const { term, stream, calls } = setup()
    stream.connect(5000)
    stream.welcome(welcome(70, 20), true)
    stream.ready()
    stream.barrier(() => term.resize(10, 10))
    stream.connect(5000)
    term.parse()
    expect(term.log).toEqual(['CAN'])
    expect(calls.ended).toBe(0)
    // Every write was reached: none is left counted.
    expect(stream.pending).toBe(0)

    const other = new FakeTerminal()
    stream.welcome(welcome(50, 10), false)
    stream.term = other
    term.parse()
    expect(term.log).toEqual(['CAN', 'CAN'])
    expect(stream.pending).toBe(0)
  })

  it('marks the session ended at the ready of a welcome that said so, after its replay', () => {
    const { term, stream, calls, bytes } = setup()
    stream.connect(5000)
    stream.welcome(welcome(80, 24, 'raw'), true)
    bytes('the last screen')
    stream.ready()
    expect(calls.ended).toBe(0)
    term.parse()
    expect(calls.ended).toBe(1)
  })

  it('a fit that waited takes the size: a press of Fit to my window wins over the view’s own fit', () => {
    const { term, stream, calls } = setup()
    // No replay being read: nothing is owed, the caller fits at once.
    expect(stream.owe('fit')).toBe(false)
    stream.connect(5000)
    expect(stream.owe('take')).toBe(false)
    stream.welcome(welcome(80, 24, 'state'), false)
    expect(stream.owe('fit')).toBe(true)
    expect(stream.owe('take')).toBe(true)
    expect(stream.owe('fit')).toBe(true)
    expect(stream.owed()).toBe('take')
    stream.ready()
    term.parse()
    expect(calls.fits).toEqual(['take'])
    expect(stream.owe('fit')).toBe(false)

    // The view's own fit alone stays a fit.
    stream.welcome(welcome(80, 24, 'state'), false)
    stream.owe('fit')
    stream.owe('fit')
    stream.ready()
    term.parse()
    expect(calls.fits).toEqual(['take', 'fit'])
    // A replay that owes nothing makes no fit.
    stream.welcome(welcome(80, 24, 'state'), false)
    stream.ready()
    term.parse()
    expect(calls.fits).toEqual(['take', 'fit'])
  })

  it("the barriers' bound: the 257th not yet reached gives the connection up, and nothing is written or acted on after", () => {
    const { term, stream, calls } = setup()
    stream.connect(5000)
    stream.welcome(welcome(80, 24, 'state'), false)
    let ran = 0
    for (let i = 1; i < MAX_BARRIERS; i++) stream.barrier(() => ran++)
    expect(stream.pending).toBe(MAX_BARRIERS)
    expect(calls.giveUp).toBe(0)
    stream.barrier(() => ran++)
    expect(calls.giveUp).toBe(1)
    expect(term.queue.length).toBe(MAX_BARRIERS)
    term.parse()
    // Given up: what was written for that connection does nothing once reached, and is no longer counted.
    expect(ran).toBe(0)
    expect(term.log).toEqual(['CAN'])
    expect(stream.pending).toBe(0)
  })

  it('steps down across the person’s Reconnects: its retention, then 1,000 lines, then no state, for the view’s life', () => {
    const { term, stream } = setup()
    const cut = (replay: 'state' | 'raw') => {
      stream.welcome(welcome(80, 24, replay), false)
      stream.ready()
      // The connection ends before the ready barrier is reached.
    }
    expect(stream.connect(5000)).toEqual({ format: STATE_FORMAT, lines: 5000 })
    cut('state')
    expect(stream.connect(5000)).toEqual({ format: STATE_FORMAT, lines: 1000 })
    cut('state')
    expect(stream.connect(5000)).toBeUndefined()
    // Once none, none: a whole replay after it changes nothing.
    stream.welcome(welcome(80, 24, 'raw'), false)
    stream.ready()
    term.parse()
    expect(stream.connect(5000)).toBeUndefined()
  })

  it('steps down only for a state cut before its ready', () => {
    const { term, stream } = setup()
    // A tile keeps 1,000 rows: it asks for those.
    expect(stream.connect(1000)?.lines).toBe(1000)
    // A raw replay cut, or a connection that never had its welcome: no step.
    stream.welcome(welcome(80, 24, 'raw'), false)
    stream.ready()
    expect(stream.connect(1000)?.lines).toBe(1000)
    expect(stream.connect(1000)?.lines).toBe(1000)
    // A state whose ready barrier was reached: no step, whatever came after.
    stream.welcome(welcome(80, 24, 'state'), false)
    stream.ready()
    term.parse()
    expect(stream.connect(5000)?.lines).toBe(5000)
    // A state cut: the step holds the smaller of the two.
    stream.welcome(welcome(80, 24, 'state'), false)
    expect(stream.connect(300)?.lines).toBe(300)
    // A welcome that replaced a state's on the same connection, cut before its own ready: one step.
    stream.welcome(welcome(80, 24, 'state'), false)
    stream.ready()
    term.parse()
    stream.welcome(welcome(80, 24, 'state'), false)
    expect(stream.connect(5000)).toBeUndefined()
  })

  it('a move back to the terminal begins it again at the last size known, then what follows it', () => {
    const { term, stream, bytes } = setup()
    stream.connect(5000)
    stream.welcome(welcome(80, 24), false)
    stream.ready()
    bytes('a chat drawn over it')
    let asked = ''
    stream.way(() => ({ cols: 100, rows: 30 }), () => (asked = `${term.cols}x${term.rows}`))
    term.parse()
    expect(term.log.slice(-3)).toEqual(['CAN', 'resize 100x30', 'reset'])
    expect(asked).toBe('100x30')
    // A size of none keeps the terminal's own.
    stream.way(() => ({ cols: 0, rows: 0 }))
    term.parse()
    expect(term.log.slice(-2)).toEqual(['CAN', 'reset'])
  })

  it("a move's begin reads the session's size as it runs, after the resizes written before it", () => {
    const { term, stream } = setup()
    stream.connect(5000)
    stream.welcome(welcome(80, 24), false)
    stream.ready()
    term.parse()
    // A resize, a move to the chat and back, none of them parsed yet: the resize's barrier sets the size the moves read.
    let size = { cols: 80, rows: 24 }
    stream.barrier(() => (size = { cols: 120, rows: 30 }))
    stream.way(() => size)
    stream.way(() => size)
    term.parse()
    expect(term.log.slice(-6)).toEqual(['CAN', 'resize 120x30', 'reset', 'CAN', 'resize 120x30', 'reset'])
    expect(`${term.cols}x${term.rows}`).toBe('120x30')
  })
})
