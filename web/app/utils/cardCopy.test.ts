import { describe, expect, it } from 'vitest'
import { cloneText, copyPlan, slotText, type CopyNode } from './cardCopy'

// A copy of a permission card (utils/cardCopy.ts): what the page's own serializer writes of a clone of the card's stretch, and what a
// selection of several ranges writes. What a browser clips, clones and puts on the clipboard is chat-card-copy.spec.ts's.

const text = (data: string): CopyNode => ({ nodeType: 3, childNodes: [], data })
const comment = (): CopyNode => ({ nodeType: 8, childNodes: [], data: 'v-if' })
const el = (attrs: string[], ...kids: CopyNode[]): CopyNode => ({ nodeType: 1, childNodes: kids, hasAttribute: (n) => attrs.includes(n) })
const leaf = (...kids: CopyNode[]) => el(['data-card-leaf'], ...kids)
const br = () => el(['data-card-br'])
/** The mark before a value's line break: an element with no text (its "↵" is generated content). */
const eol = () => el(['data-line-end'])
const frag = (...kids: CopyNode[]): CopyNode => ({ nodeType: 11, childNodes: kids })

/** The card these clones are cut from: its leaves "Run a command?", "Bash", "", "abcdef", "one\ntwo", one line feed between. */
const CARD = ['Run a command?', 'Bash', '', 'abcdef', 'one\ntwo'].join('\n')

describe("a card's copy", () => {
  it('slotTextReadsTextAndBreaks: a slot is its text nodes and line breaks in order, a mark its text, a decoration and a comment nothing', () => {
    const s = leaf(text('one'), eol(), br(), el(['data-hidden-mark'], text('\\t')), comment(), text('two'))
    expect(slotText(s)).toBe('one\n\\ttwo')
  })

  it("selectionInsideOneLeafIsThatLeafsText: a clone of a range inside one leaf (in abcdef, offsets 1 to 4) writes bcd, the leaf's own element not cloned", () => {
    const got = cloneText(frag(text('bcd')), true)
    expect(got).toBe('bcd')
    expect(CARD).toContain(got)
    // Inside one leaf, its line breaks are line feeds and nothing is put between its pieces.
    expect(cloneText(frag(text('ne'), eol(), br(), text('t')), true)).toBe('ne\nt')
  })

  it('slotsAreJoinedByOneLineFeed: across leaves, the cloned leaf elements in order, an empty one counted, none at a container edge', () => {
    // From "Bash" to the middle of "one\ntwo": its boxes partly cloned, the decoration around the leaves dropped.
    const clone = frag(
      el(['data-head'], el(['data-dot']), leaf(text('Bash'))),
      el(['data-permission-whole'], el(['data-row'], leaf(), leaf(text('abcdef'))), el(['data-row'], leaf(text('one'), eol(), br(), text('tw')))),
    )
    const got = cloneText(clone, false)
    expect(got).toBe('Bash\n\nabcdef\none\ntw')
    expect(CARD).toContain(got)
  })

  it("aRangeThatEndsAtALeafsStart: a leaf cloned empty is a slot and writes its line feed before it; a leaf not cloned writes none", () => {
    expect(cloneText(frag(leaf(text('ef')), el([], leaf())), false)).toBe('ef\n')
    expect(cloneText(frag(leaf(text('ef')), el([])), false)).toBe('ef')
    expect(CARD).toContain('ef\n')
  })

  it("aCloneHoldingNoLeafWritesNothing: a range over the stretch's decoration alone (a dot, a line's end mark) writes the empty text", () => {
    expect(cloneText(frag(el(['data-dot']), eol()), false)).toBe('')
  })

  it('aStretchWholeIsTheCardsText: every leaf cloned writes the card\'s text', () => {
    const whole = frag(
      el([], leaf(text('Run a command?')), leaf(text('Bash'))),
      el([], el([], leaf(), leaf(text('abcdef'))), el([], leaf(text('one'), eol(), br(), text('two')))),
    )
    expect(cloneText(whole, false)).toBe(CARD)
  })
})

describe('a selection of several ranges', () => {
  /** A stand-in range that meets the stretches it names. */
  const range = (...meets: string[]) => ({ meets, intersectsNode: (n: never) => meets.includes(n as unknown as string) })
  const sel = (...ranges: ReturnType<typeof range>[]) => ({ rangeCount: ranges.length, getRangeAt: (i: number) => ranges[i]! })

  it('severalRangesThatMeetACardWriteNothing: the copy is cancelled and nothing is written, whatever the other range holds', () => {
    let asked = 0
    const write = () => {
      asked++
      return 'written'
    }
    expect(copyPlan(sel(range(), range('card-1')), ['card-1', 'card-2'], write)).toEqual({ text: null })
    expect(copyPlan(sel(range('card-2'), range('card-1')), ['card-1', 'card-2'], write)).toEqual({ text: null })
    expect(asked).toBe(0)
  })

  it("aSelectionThatMeetsNoCardIsTheEngines: one range or several, none meeting a card's stretch, is left to the engine", () => {
    expect(copyPlan(sel(range()), ['card-1'], () => 'x')).toBeNull()
    expect(copyPlan(sel(range(), range()), ['card-1'], () => 'x')).toBeNull()
  })

  it('oneRangeWritesItsStretchesInDocumentOrder: one range is written from the stretches it meets, in their order', () => {
    expect(copyPlan(sel(range('card-2', 'card-1')), ['card-1', 'card-2', 'card-3'], (_, met) => met.join('+'))).toEqual({ text: 'card-1+card-2' })
  })
})
