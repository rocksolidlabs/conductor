import { describe, expect, it } from 'vitest'
import { buttonGivesWayTo, DESCRIPTION_MAX, EARLIER_MAX, earlierActions, evidenceParts, FAILURES_MAX, keptWords, LineStore, lineKind, lineRowHeight, oneLine, TITLE_MAX, WORD_MS, type LineMessage } from './line'

// The line's store (docs/design/system.md, Saying what happened, #1270): every rule on its own clock, the times passed in.

const failure = (title: string, description = 'why'): LineMessage => ({ title, description, color: 'warning' })
const word = (title: string, description?: string): LineMessage => ({ title, description, color: 'success' })
const withButton = (title: string, onClick = () => {}): LineMessage => ({ title, description: 'more', color: 'neutral', actions: [{ label: 'Open', onClick }] })

describe('the class of a message, from its shape', () => {
  it('a warning or an error is a failure, whatever else it carries', () => {
    expect(lineKind({ color: 'warning' })).toBe('failure')
    expect(lineKind({ color: 'error', actions: [{ label: 'Show the log', onClick: () => {} }] })).toBe('failure')
  })
  it('a button makes a message one with a button; anything else is a word', () => {
    expect(lineKind({ color: 'info', actions: [{ label: 'Settings', onClick: () => {} }] })).toBe('button')
    expect(lineKind({ color: 'success' })).toBe('word')
    expect(lineKind({ color: 'neutral', actions: [] })).toBe('word')
    expect(lineKind({})).toBe('word')
  })
})

describe("a word's time", () => {
  it('shows for five seconds, then leaves the row', () => {
    const s = new LineStore()
    s.add(word('Copied'), 1000)
    expect(s.word?.title).toBe('Copied')
    expect(s.deadline()).toBe(1000 + WORD_MS)
    s.expire(1000 + WORD_MS - 1)
    expect(s.word).not.toBeNull()
    s.expire(1000 + WORD_MS)
    expect(s.word).toBeNull()
  })
  it('a longer duration is kept, a shorter one is never under five seconds', () => {
    const s = new LineStore()
    s.add({ title: 'Checking', color: 'info', duration: 10_000 }, 0)
    expect(s.deadline()).toBe(10_000)
    s.add({ title: 'Short', duration: 1000 }, 0)
    expect(s.deadline()).toBe(WORD_MS)
  })
  it('the same word again while it shows is one word, its five seconds started again', () => {
    const s = new LineStore()
    const k = s.add(word('Copied'), 0)
    for (let i = 1; i <= 9; i++) expect(s.add(word('Copied'), i * 1000)).toBe(k)
    expect(s.word?.key).toBe(k)
    expect(s.deadline()).toBe(9000 + WORD_MS)
  })
  it("a bare Copy is not listed in Earlier; one with a description is", () => {
    const s = new LineStore()
    s.add({ ...word('Copied'), earlier: false }, 0)
    s.add(word('Link copied', 'Paste it to whoever should join.'), 1)
    expect(s.earlier.map((e) => e.title)).toEqual(['Link copied'])
  })
  it('does not run while the window is hidden, and runs on where it stopped once it shows', () => {
    const s = new LineStore()
    s.add(word('Saved'), 0)
    s.pause('hidden', true, 2000)
    expect(s.deadline()).toBeNull()
    s.expire(60_000)
    expect(s.word).not.toBeNull()
    s.pause('hidden', false, 60_000)
    expect(s.deadline()).toBe(63_000)
  })
  it('said while the window is hidden, it shows for its five seconds once the window shows', () => {
    const s = new LineStore()
    s.pause('covered', true, 0)
    s.add(word('Saved'), 100)
    s.expire(10_000)
    expect(s.word?.title).toBe('Saved')
    s.pause('covered', false, 10_000)
    expect(s.deadline()).toBe(10_000 + WORD_MS)
  })
  it('does not run while the pointer rests on it', () => {
    const s = new LineStore()
    s.add(word('Copied'), 0)
    s.pause('hover', true, 4000)
    s.expire(30_000)
    expect(s.word).not.toBeNull()
    s.pause('hover', false, 30_000)
    s.expire(31_000)
    expect(s.word).toBeNull()
  })
})

describe('failures', () => {
  it('a failure stands at the left until it is dismissed; a word beside it passes', () => {
    const s = new LineStore()
    const f = s.add(failure('Already answered'), 0)
    s.add(word('Copied'), 1)
    expect(s.left?.key).toBe(f)
    expect(s.word?.title).toBe('Copied')
    s.expire(1 + WORD_MS)
    expect(s.left?.key).toBe(f)
    s.dismiss(f)
    expect(s.left).toBeUndefined()
    expect(s.earlier.find((e) => e.key === f)?.dismissed).toBe(true)
  })
  it('the same failure again is one entry, with the later time; the row does not change; it is said again', () => {
    const s = new LineStore()
    const a = s.add(failure('Copy failed', 'Select the text and copy it by hand.'), 0)
    const b = s.add(failure('Not sent', 'other'), 10)
    const n = s.said!.n
    expect(s.add(failure('Copy failed', 'Select the text and copy it by hand.'), 20)).toBe(a)
    expect(s.left?.key).toBe(b)
    expect(s.earlier.filter((e) => e.title === 'Copy failed')).toHaveLength(1)
    expect(s.entry(a)!.at).toBe(20)
    expect(s.said).toMatchObject({ part: 'alert', text: 'Copy failed Select the text and copy it by hand.', n: n + 1 })
    s.dismiss(a)
    expect(s.failures).toEqual([b])
  })
  it('two failures: the newer takes the left, the older waits and takes the left again after a Dismiss', () => {
    const s = new LineStore()
    const older = s.add(failure('Not sent'), 0)
    const newer = s.add(failure('Stop failed'), 1)
    expect(s.left?.key).toBe(newer)
    s.dismiss(newer)
    expect(s.left?.key).toBe(older)
  })
  it("a failure's own button is pressed: it leaves the row, dismissed", () => {
    const s = new LineStore()
    const f = s.add({ title: 'Conductor 1.4 did not install', color: 'warning', actions: [{ label: 'Show the log', onClick: () => {} }] }, 0)
    s.pressed(f)
    expect(s.left).toBeUndefined()
    expect(s.entry(f)?.dismissed).toBe(true)
  })
})

describe('messages with a button', () => {
  it('stands at the left until the next thing is said: a word sends it behind Earlier at once', () => {
    const s = new LineStore()
    const m = s.add(withButton('billing-jobs opened a link'), 0)
    expect(s.left?.key).toBe(m)
    s.add(word('Copied'), 1)
    expect(s.left).toBeUndefined()
    expect(s.earlier.find((e) => e.key === m)?.actions.map((a) => a.label)).toEqual(['Open'])
  })
  it('the rule that it gives way to a word is one predicate (the maintainers may answer otherwise)', () => {
    expect(buttonGivesWayTo('word')).toBe(true)
    expect(buttonGivesWayTo('button')).toBe(true)
    expect(buttonGivesWayTo('failure')).toBe(true)
  })
  it('a newer one takes the left; the older is behind Earlier', () => {
    const s = new LineStore()
    const a = s.add(withButton('a'), 0)
    const b = s.add(withButton('b'), 1)
    expect(s.left?.key).toBe(b)
    expect(s.earlier.map((e) => e.key)).toEqual([a, b])
  })
  it('a failure takes the left from it; it is behind Earlier', () => {
    const s = new LineStore()
    const m = s.add(withButton('Asked as br-3'), 0)
    const f = s.add(failure('Not sent'), 1)
    expect(s.left?.key).toBe(f)
    s.dismiss(f)
    expect(s.left).toBeUndefined()
    expect(s.entry(m)).toBeDefined()
  })
  it('said while a failure stands: its title passes at the end without its button, and it never takes the left', () => {
    const s = new LineStore()
    const f = s.add(failure('Not sent'), 0)
    const m = s.add(withButton('Asked as br-3'), 1)
    expect(s.left?.key).toBe(f)
    expect(s.word).toMatchObject({ key: m, title: 'Asked as br-3', description: '' })
    s.dismiss(f)
    expect(s.left).toBeUndefined()
    expect(s.entry(m)!.actions).toHaveLength(1)
  })
  it('a press of its button takes it off the row', () => {
    const s = new LineStore()
    const m = s.add(withButton('x'), 0)
    s.pressed(m)
    expect(s.left).toBeUndefined()
  })
  it('a button that only closes (Later) is on the row, takes its message off it, and is not drawn in Earlier', () => {
    const s = new LineStore()
    const m = s.add({ title: 'Conductor 1.4 is ready', color: 'info', duration: 30_000, actions: [{ label: 'Restart to update', onClick: () => {} }, { label: 'Later', color: 'neutral', variant: 'outline' }] }, 0)
    expect(s.left?.key).toBe(m)
    expect(s.left!.actions.map((a) => a.label)).toEqual(['Restart to update', 'Later'])
    expect(earlierActions(s.entry(m)!).map((a) => a.label)).toEqual(['Restart to update'])
    expect(s.deadline()).toBeNull()
    s.pressed(m)
    expect(s.left).toBeUndefined()
    expect(s.earlier.map((e) => e.key)).toEqual([m])
  })
  it("a page's own button goes when its page is left, and the message goes behind Earlier", () => {
    const s = new LineStore()
    const m = s.add({ title: 'Opened example.com', actions: [{ label: 'Preview in pane', onClick: () => {}, page: true }] }, 0)
    s.pageLeft([m])
    expect(s.left).toBeUndefined()
    expect(s.entry(m)!.actions).toEqual([])
  })
})

describe('by id', () => {
  it('a later message with the same id takes its place on the row and in Earlier, as one entry', () => {
    const s = new LineStore()
    s.add({ id: 'terminal-link-offer', title: 'https://a.test', actions: [{ label: 'Open in new tab', onClick: () => {} }] }, 0)
    const b = s.add({ id: 'terminal-link-offer', title: 'https://b.test', actions: [{ label: 'Open in new tab', onClick: () => {} }] }, 1)
    expect(s.left?.key).toBe(b)
    expect(s.earlier.map((e) => e.title)).toEqual(['https://b.test'])
  })
  it('remove takes it off the line; it stays behind Earlier', () => {
    const s = new LineStore()
    const k = s.add({ id: 'terminal-link-offer', title: 'https://a.test', actions: [{ label: 'Open in new tab', onClick: () => {} }] }, 0)
    s.remove('terminal-link-offer')
    expect(s.left).toBeUndefined()
    expect(s.entry(k)).toBeDefined()
  })
})

describe('Earlier', () => {
  it('keeps the last 50; the oldest leaves first; a failure not yet dismissed never leaves', () => {
    const s = new LineStore()
    const f = s.add(failure('Not sent'), 0)
    for (let i = 1; i <= 80; i++) s.add(word(`w${i}`), i)
    const listed = s.earlier
    expect(listed).toHaveLength(EARLIER_MAX)
    expect(listed.some((e) => e.key === f)).toBe(true)
    expect(listed.filter((e) => e.kind === 'word').map((e) => e.title)[0]).toBe('w32')
    s.dismiss(f)
    s.add(word('w81'), 81)
    expect(s.earlier.some((e) => e.key === f)).toBe(false)
  })
  it('lists the oldest first, and the message standing on the row last', () => {
    const s = new LineStore()
    s.add(word('one'), 0)
    const f = s.add(failure('Already answered'), 1)
    s.add(word('Copied', 'the reply'), 2)
    expect(s.earlier.map((e) => e.title)).toEqual(['one', 'Copied', 'Already answered'])
    expect(s.left?.key).toBe(f)
  })
  it('is emptied, the row with it, when the window changes hands', () => {
    const s = new LineStore()
    s.add(failure('Not sent'), 0)
    s.add(withButton('x'), 1)
    s.add(word('y'), 2)
    s.clear()
    expect(s.earlier).toEqual([])
    expect(s.left).toBeUndefined()
    expect(s.word).toBeNull()
    expect(s.failures).toEqual([])
  })
})

describe('what the line holds is bounded', () => {
  it("a message's words are kept to their lengths, cut at their end with an ellipsis, never through a pair", () => {
    expect(keptWords('short', 10)).toBe('short')
    expect(keptWords('x'.repeat(10), 10)).toBe('x'.repeat(10))
    expect(keptWords('x'.repeat(11), 10)).toBe(`${'x'.repeat(9)}\u2026`)
    // A pair that the cut would split goes whole.
    const pair = '\ud83d\ude00'
    const cut = keptWords(`${'x'.repeat(8)}${pair}yz`, 10)
    expect(cut).toBe(`${'x'.repeat(8)}\u2026`)
    expect(cut.length).toBeLessThanOrEqual(10)
    const s = new LineStore()
    s.add({ title: 't'.repeat(TITLE_MAX + 50), description: 'd'.repeat(DESCRIPTION_MAX + 5000), color: 'error' }, 0)
    expect(s.left!.title.length).toBe(TITLE_MAX)
    expect(s.left!.description.length).toBe(DESCRIPTION_MAX)
    expect(s.left!.description.endsWith('\u2026')).toBe(true)
    // The same long failure again is still one entry: it is compared as kept.
    s.add({ title: 't'.repeat(TITLE_MAX + 50), description: 'd'.repeat(DESCRIPTION_MAX + 5000), color: 'error' }, 1)
    expect(s.failures).toHaveLength(1)
    s.add({ title: 'w'.repeat(TITLE_MAX + 1) }, 2)
    expect(s.word!.title.length).toBe(TITLE_MAX)
  })
  it('no failure leaves before it is dismissed, up to a far backstop; past it the oldest is let go and the row holds the newest', () => {
    const s = new LineStore()
    // Far more than Earlier lists of anything else: every one waits.
    for (let i = 0; i < EARLIER_MAX * 3; i++) s.add(failure(`Failed ${i}`, `why ${i}`), i)
    expect(s.failures).toHaveLength(EARLIER_MAX * 3)
    expect(s.entry(s.failures[0])!.title).toBe('Failed 0')
    for (let i = EARLIER_MAX * 3; i < FAILURES_MAX + 30; i++) s.add(failure(`Failed ${i}`, `why ${i}`), i)
    expect(s.failures).toHaveLength(FAILURES_MAX)
    expect(s.left!.title).toBe(`Failed ${FAILURES_MAX + 29}`)
    expect(s.entry(s.failures[0])!.title).toBe('Failed 30')
    // Those let go are gone from Earlier too: nothing grows with what keeps failing.
    expect(s.entries).toHaveLength(FAILURES_MAX)
  })
  it('one Earlier does not list stands on the row alone, a failure too, and is gone once it leaves the row', () => {
    const s = new LineStore()
    s.add({ title: 'Late', description: 'an answer to the holder before', color: 'error', earlier: false }, 0)
    expect(s.left?.title).toBe('Late')
    expect(s.earlier).toEqual([])
    s.dismiss(s.left!.key)
    expect(s.entries).toEqual([])
  })
  it('what is said is counted across an emptying, so that the next thing said is a new one to hear', () => {
    const s = new LineStore()
    s.add(word('Copied'), 0)
    const first = s.said!.n
    s.clear()
    expect(s.said).toBeNull()
    s.add(word('Copied'), 1)
    expect(s.said!.n).toBeGreaterThan(first)
  })
})

describe("the row's words", () => {
  it("a description's line breaks are ' · ' on the row", () => {
    expect(oneLine('a.go\nb.go\n')).toBe('a.go · b.go')
  })
  it('a run that starts like an address or a path is evidence', () => {
    expect(evidenceParts('Opened https://example.com/pulls/128 now')).toEqual([
      { text: 'Opened ', mono: false },
      { text: 'https://example.com/pulls/128', mono: true },
      { text: ' now', mono: false },
    ])
    expect(evidenceParts('~/code/shop-api and /tmp/x')).toEqual([
      { text: '~/code/shop-api', mono: true },
      { text: ' and ', mono: false },
      { text: '/tmp/x', mono: true },
    ])
    expect(evidenceParts('a/b c')).toEqual([{ text: 'a/b c', mono: false }])
  })
  it('the row is 29 px with a mouse and 44 px on a touch screen (the maintainers may answer otherwise)', () => {
    expect(lineRowHeight(false)).toBe(29)
    expect(lineRowHeight(true)).toBe(44)
  })
})
