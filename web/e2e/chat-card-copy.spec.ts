import { spawn } from 'node:child_process'
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import type { Locator, Page } from '@playwright/test'
import { dayPage, expect, test } from './fixtures'
import { budget, chatServer, firstTurn, launch, lineButton, LONG_MS, openSession, say, STEP_MS, toChat } from './chat-fixtures'
import { cardLeaves, cardWire, drawnCard, type CardWire } from './card-text'
import type { OwnServer } from './own-server'

// A copy, a cut and a drag of a selection over a chat's permission card (web/app/utils/cardCopy.ts), against the chat's stub on a
// server of the spec's own. Each copy is a real one (the keyboard's chord) read back off the clipboard, and its text is held to the
// EXACT text the card's leaves hold between the selection's two boundaries (the leaves as the session sent them, one line feed
// between): a boundary in a leaf's text, at an element's edge, before and after a line break, inside a drawn mark with no text,
// between the two halves of a character past the Basic Multilingual Plane, at a leaf's start, at the stretch's own edges, across an
// empty leaf, from text outside the card in and out to it, and across two cards; the text outside every card is the engine's
// innerText of that part. A cut writes the same and removes nothing. A drag of the selection over a card does not begin; a link's drag
// beside a card does. The copy of a card's whole text and its cut are then judged by the server's copied-output check, in the Go test
// that judges what a browser copied (internal/api TestACardCopiedOffThePageIsOutputFromTheCard). A selection of several ranges is
// one only Firefox makes: its branch is vitest's (cardCopy.test.ts) and a check by hand. Each step raises the test's timeout by its
// own waits' caps (budget).
test.describe.configure({ mode: 'serial' })

let own: OwnServer
const sessions: string[] = []
/** What the judged copies were copied off: the card part's bytes, and the copies. */
let judged: { card: Buffer; copies: string[] } | null = null

test.beforeAll(async () => {
  test.setTimeout(120_000)
  own = await chatServer('chat-card-copy')
})

test.afterAll(async () => {
  for (const id of sessions) await own.api.stopSession(id)
  await own.stop()
})

/** Where a boundary of a selection lies, on the card `card` of the chat (its place among the chat's cards), or outside every card. */
type Point =
  /** `at` characters into the leaf `leaf`'s drawn text (a line break one). */
  | { card: number; leaf: number; at: number }
  /** The leaf element's own first or last place. */
  | { card: number; leafEdge: number; end?: boolean }
  /** The place in the leaf's parent just before the leaf's element. */
  | { card: number; beforeLeaf: number }
  /** The stretch's own first or last place. */
  | { card: number; stretch: 'start' | 'end' }
  /** Just before, or just after, the stretch's n-th line-break element. */
  | { card: number; br: number; after?: boolean }
  /** Inside the stretch's n-th line's-end mark (an element with no text, its "↵" generated content). */
  | { card: number; eol: number }
  /** The first or last place of the stretch's n-th hidden character's mark. */
  | { card: number; mark: number; end?: boolean }
  /** Inside the open card's dot, before its head. */
  | { card: number; dot: true }
  /**
   * `at` characters into the nearest text before the card that has any (`before`), the nearest after the card's whole section
   * (`after`), or into its Allow once button's label.
   */
  | { card: number; outside: 'before' | 'after' | 'allow'; at: number }

/** The page's helpers for the points (window.__cc), put on the page before it loads. */
function helpers() {
  type P = Record<string, unknown> & { card: number }
  const cards = () => Array.from(document.querySelectorAll('[data-chat-view] [data-permission-question]'))
  const stretch = (p: P) => cards()[p.card]!.querySelector('[data-card-text]')!
  const leaves = (p: P) => Array.from(stretch(p).querySelectorAll('[data-card-leaf]'))
  const index = (n: Node) => Array.prototype.indexOf.call(n.parentNode!.childNodes, n) as number
  /** Each text node and line-break element of el, in order. */
  const pieces = (el: Node, out: Node[] = []): Node[] => {
    for (const c of Array.from(el.childNodes)) {
      if (c.nodeType === Node.TEXT_NODE) out.push(c)
      else if (c instanceof Element) {
        if (c.matches('[data-card-br]')) out.push(c)
        else pieces(c, out)
      }
    }
    return out
  }
  const textNear = (from: Node, back: boolean) => {
    const walk = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT)
    walk.currentNode = from
    for (let n = back ? walk.previousNode() : walk.nextNode(); n; n = back ? walk.previousNode() : walk.nextNode()) {
      if ((n as Text).data.trim()) return n as Text
    }
    throw new Error('no text there')
  }
  const point = (p: P): [Node, number] => {
    if ('leaf' in p) {
      const leaf = leaves(p)[p.leaf as number]!
      let left = p.at as number
      for (const n of pieces(leaf)) {
        const len = n.nodeType === Node.TEXT_NODE ? (n as Text).data.length : 1
        if (n.nodeType === Node.TEXT_NODE && left <= len) return [n, left]
        if (n.nodeType !== Node.TEXT_NODE && left === 0) return [n.parentNode!, index(n)]
        left -= len
      }
      if (left === 0) return [leaf, leaf.childNodes.length]
      throw new Error(`no character ${p.at} in leaf ${p.leaf}`)
    }
    if ('leafEdge' in p) {
      const leaf = leaves(p)[p.leafEdge as number]!
      return [leaf, p.end ? leaf.childNodes.length : 0]
    }
    if ('beforeLeaf' in p) {
      const leaf = leaves(p)[p.beforeLeaf as number]!
      return [leaf.parentNode!, index(leaf)]
    }
    if ('stretch' in p) return [stretch(p), p.stretch === 'start' ? 0 : stretch(p).childNodes.length]
    if ('br' in p) {
      const br = stretch(p).querySelectorAll('[data-card-br]')[p.br as number]!
      return [br.parentNode!, index(br) + (p.after ? 1 : 0)]
    }
    if ('eol' in p) return [stretch(p).querySelectorAll('[data-line-end]')[p.eol as number]!, 0]
    if ('mark' in p) {
      const m = stretch(p).querySelectorAll('[data-hidden-mark]')[p.mark as number]!
      return [m, p.end ? m.childNodes.length : 0]
    }
    if ('dot' in p) return [stretch(p).querySelector('span.rounded-full')!, 0]
    if (p.outside === 'after') {
      let last: Node = cards()[p.card]!
      while (last.lastChild) last = last.lastChild
      const t = textNear(last, false)
      return [t, Math.min(p.at as number, t.data.length)]
    }
    if (p.outside === 'before') {
      const t = textNear(cards()[p.card]!, true)
      return [t, Math.min(p.at as number, t.data.length)]
    }
    const label = textNear(cards()[p.card]!.querySelector('[data-permission-allow]')!, false)
    return [label, p.at as number]
  }
  const range = (a: P, b: P) => {
    const r = document.createRange()
    r.setStart(...point(a))
    r.setEnd(...point(b))
    return r
  }
  /**
   * The engine's innerText of a part outside every card, its clone attached off screen, any card in it taken out: the copy's own
   * rule for that part.
   */
  const innerOf = (r: Range) => {
    const box = document.createElement('div')
    box.style.cssText = 'position:fixed;left:-100000px;top:0;width:1000px'
    box.append(r.cloneContents())
    for (const s of Array.from(box.querySelectorAll('[data-card-text]'))) s.remove()
    document.body.append(box)
    const t = box.innerText
    box.remove()
    return t
  }
  ;(window as unknown as { __cc: object }).__cc = {
    /** The selection made the one range from a to b, nothing focused. */
    select(a: P, b: P) {
      ;(document.activeElement as HTMLElement | null)?.blur()
      const sel = document.getSelection()!
      sel.removeAllRanges()
      sel.addRange(range(a, b))
      return sel.toString().length
    },
    /** Which leaf a point lies in and how many characters into it (a line break one): null outside every leaf. */
    charOf(p: P) {
      const [node, offset] = point(p)
      const el = node instanceof Element ? node : node.parentElement!
      const leaf = el.closest('[data-card-leaf]')
      if (!leaf || !stretch(p).contains(leaf)) return null
      const r = document.createRange()
      r.setStart(leaf, 0)
      r.setEnd(node, offset)
      const n = pieces(r.cloneContents()).reduce((s, x) => s + (x.nodeType === Node.TEXT_NODE ? (x as Text).data.length : 1), 0)
      return { leaf: leaves(p).indexOf(leaf), at: n }
    },
    /** The engine's text of the part from a to the start of card b's stretch, or from the end of card a's stretch to b. */
    outside(a: P, b: P, toStretch: boolean) {
      const r = document.createRange()
      if (toStretch) {
        r.setStart(...point(a))
        r.setEndBefore(stretch(b))
      } else {
        r.setStartAfter(stretch(a))
        r.setEnd(...point(b))
      }
      return innerOf(r)
    },
  }
}

type CC = {
  select: (a: Point, b: Point) => number
  charOf: (p: Point) => { leaf: number; at: number } | null
  outside: (a: Point, b: Point, toStretch: boolean) => string
}
const cc = <K extends keyof CC>(page: Page, k: K, ...args: Parameters<CC[K]>): Promise<ReturnType<CC[K]>> =>
  page.evaluate(([k, args]) => ((window as unknown as { __cc: Record<string, (...a: unknown[]) => unknown> }).__cc[k as string]!(...(args as unknown[])) as never), [k, args] as const)

/** What the clipboard holds before each copy: a copy that writes nothing leaves it, and fails every exact expectation. */
const BEFORE = 'the clipboard before the copy'

/** The selection made a to b, copied (or cut) with the keyboard's chord, and what the clipboard then holds. */
async function copied(page: Page, a: Point, b: Point, key: 'C' | 'X' = 'C'): Promise<string> {
  await page.evaluate((t) => navigator.clipboard.writeText(t), BEFORE)
  expect(await cc(page, 'select', a, b)).toBeGreaterThanOrEqual(0)
  await page.keyboard.press(`ControlOrMeta+${key}`)
  return page.evaluate(() => navigator.clipboard.readText())
}

/** A session in its chat on a page with the points' helpers, as the operator, its clipboard open to the page. */
async function chatPage(browser: Parameters<typeof dayPage>[0], name: string) {
  const { s } = await launch(own.api, sessions, name, 'asker-proto')
  const page = await dayPage(browser, { server: own.started, width: 1440, height: 900 })
  await page.context().grantPermissions(['clipboard-read', 'clipboard-write'], { origin: new URL(own.started.baseURL).origin })
  await page.addInitScript(helpers)
  const wire = cardWire(page, s.id)
  const view = await openSession(page, s.id)
  await firstTurn(page, own.api, s.id)
  await toChat(own.api, s.id, view)
  return { page, wire, id: s.id }
}

/** The newest permission entry the session sent the page, once it has come. */
async function newest(wire: CardWire): Promise<number> {
  await expect.poll(() => wire.entries.size, { timeout: LONG_MS }).toBeGreaterThan(0)
  return Math.max(...wire.entries.keys())
}

/**
 * Says `message` (its words ask for a card), opens the card whole where it has a line to open, and answers its leaves as the session
 * sent them, once the page draws exactly them.
 */
async function openCard(page: Page, wire: CardWire, message: string): Promise<{ q: Locator; leaves: string[]; seq: number }> {
  budget(6 * STEP_MS + 5 * LONG_MS)
  const before = wire.entries.size ? Math.max(...wire.entries.keys()) : 0
  await say(page, message)
  await expect.poll(async () => (await newest(wire)) > before, { timeout: LONG_MS }).toBe(true)
  const seq = await newest(wire)
  await expect.poll(() => wire.cards.has(seq), { timeout: LONG_MS }).toBe(true)
  const q = page.locator('[data-chat-view] [data-permission-question][data-permission-state="open"]')
  await expect(q.locator('[data-permission-allow]')).toBeVisible({ timeout: LONG_MS })
  if (await lineButton(q).isVisible()) await lineButton(q).click()
  await expect(q.locator('[data-permission-whole]')).toBeVisible({ timeout: LONG_MS })
  const leaves = cardLeaves(wire.cards.get(seq)!).texts
  await expect.poll(async () => (await drawnCard(q)).leaves, { timeout: LONG_MS }).toEqual(leaves)
  return { q, leaves, seq }
}

/** Denies the open card and waits for its turn to end. */
async function deny(page: Page, q: Locator): Promise<void> {
  budget(STEP_MS + LONG_MS)
  await q.locator('[data-permission-deny]').click()
  await expect(page.locator('[data-chat-view] [data-chat-turn]').last()).toHaveAttribute('data-turn-outcome', 'done', { timeout: LONG_MS })
}

/** Where `at` characters into leaf `leaf` stand in the card's text (its leaves, one line feed between). */
const pos = (leaves: string[], leaf: number, at: number) => leaves.slice(0, leaf).reduce((s, l) => s + l.length + 1, 0) + at

test("a copy off a card writes exactly the card's text between the selection's boundaries, wherever they lie, and a cut writes the same", async ({ browser }) => {
  const { page, wire } = await chatPage(browser, 'e2e card copy')
  try {
    // A command of ten lines: a tab drawn as a mark, spaces at a line's end, line breaks each with its line's end drawn before it.
    const { q, leaves: L, seq } = await openCard(page, wire, 'ask marks')
    const whole = L.join('\n')
    const c = 0
    const tool = L.indexOf('Bash')
    const value = L.findIndex((l) => l.includes('\n'))
    expect([tool, value].every((i) => i > 0)).toBe(true)
    const charOf = async (p: Point) => {
      const at = await cc(page, 'charOf', p)
      expect(at, JSON.stringify(p)).not.toBeNull()
      return pos(L, at!.leaf, at!.at)
    }
    budget(30 * STEP_MS)

    // The stretch's own two edges: the card's text whole.
    const all = await copied(page, { card: c, stretch: 'start' }, { card: c, stretch: 'end' })
    expect(all).toBe(whole)
    // Inside one leaf: that leaf's text alone, the leaf's own element not cloned.
    expect(await copied(page, { card: c, leaf: value, at: 1 }, { card: c, leaf: value, at: 4 })).toBe(L[value]!.slice(1, 4))
    // Across leaves: one line feed between consecutive leaves.
    expect(await copied(page, { card: c, leaf: 0, at: 4 }, { card: c, leaf: value, at: 6 })).toBe(whole.slice(pos(L, 0, 4), pos(L, value, 6)))
    // At an element's edge: a leaf's own first and last places, and a hidden character's mark's.
    expect(await copied(page, { card: c, leafEdge: value }, { card: c, leafEdge: value, end: true })).toBe(L[value])
    const mark = await charOf({ card: c, mark: 0 })
    expect(await copied(page, { card: c, mark: 0 }, { card: c, mark: 0, end: true })).toBe(whole.slice(mark, await charOf({ card: c, mark: 0, end: true })))
    expect(whole.slice(mark, mark + 2)).toBe(String.fromCharCode(92) + 't')
    // Before and after a line-break element.
    const br = await charOf({ card: c, br: 0 })
    expect(whole[br]).toBe('\n')
    expect(await copied(page, { card: c, br: 0 }, { card: c, br: 0, after: true })).toBe('\n')
    expect(await copied(page, { card: c, leaf: value, at: 2 }, { card: c, br: 0 })).toBe(whole.slice(pos(L, value, 2), br))
    expect(await copied(page, { card: c, br: 0, after: true }, { card: c, br: 1 })).toBe(whole.slice(br + 1, await charOf({ card: c, br: 1 })))
    // Inside a drawn mark that holds no text (a line's end), and inside the open card's dot before its head.
    expect(await charOf({ card: c, eol: 0 })).toBe(br)
    expect(await copied(page, { card: c, eol: 0 }, { card: c, leaf: value, at: (br - pos(L, value, 0)) + 5 })).toBe(whole.slice(br, br + 5))
    expect(await copied(page, { card: c, dot: true }, { card: c, leaf: tool, at: 2 })).toBe(whole.slice(0, pos(L, tool, 2)))
    // A range that ends exactly at a leaf's start: at the leaf's own first place its line feed is written; just before its element,
    // none.
    expect(await copied(page, { card: c, leaf: 0, at: 4 }, { card: c, leafEdge: tool })).toBe(whole.slice(pos(L, 0, 4), pos(L, tool, 0)))
    expect(await copied(page, { card: c, leaf: 0, at: 4 }, { card: c, beforeLeaf: tool })).toBe(whole.slice(pos(L, 0, 4), pos(L, tool, 0) - 1))
    // From outside the card in, and from inside it out: the card's part as above, the rest the engine's text of it.
    const inward = await cc(page, 'outside', { card: c, outside: 'before', at: 1 }, { card: c, stretch: 'start' }, true)
    expect(inward.trim()).not.toBe('')
    expect(await copied(page, { card: c, outside: 'before', at: 1 }, { card: c, leaf: tool, at: 2 })).toBe(`${inward}\n${whole.slice(0, pos(L, tool, 2))}`)
    const outward = await cc(page, 'outside', { card: c, stretch: 'end' }, { card: c, outside: 'allow', at: 5 }, false)
    expect(outward.trim()).not.toBe('')
    expect(await copied(page, { card: c, leaf: value, at: 3 }, { card: c, outside: 'allow', at: 5 })).toBe(`${whole.slice(pos(L, value, 3))}\n${outward}`)

    // A cut writes the same, and the card it was cut from is drawn as before.
    const cut = await copied(page, { card: c, stretch: 'start' }, { card: c, stretch: 'end' }, 'X')
    expect(cut).toBe(whole)
    expect((await drawnCard(q)).leaves).toEqual(L)
    judged = { card: wire.cards.get(seq)!, copies: [all, cut] }
    await deny(page, q)

    // A boundary between the two halves of a character past the Basic Multilingual Plane is moved outward: the character whole.
    const astral = await openCard(page, wire, 'ask astral')
    const A = astral.leaves
    const v = A.findIndex((l) => l.includes('\u{1F600}'))
    expect(v).toBeGreaterThan(0)
    const from = A[v]!.indexOf('\u{1F600}')
    const to = A[v]!.indexOf('\u{1F680}')
    // The closed card above is the chat's first; this one its second.
    expect(await copied(page, { card: 1, leaf: v, at: from + 1 }, { card: 1, leaf: v, at: to + 1 })).toBe(A[v]!.slice(from, to + 2))

    // Two cards: the first's part, the engine's text between their stretches, the second's part.
    const closed = (await drawnCard(page.locator('[data-chat-view] [data-permission-question]').first())).leaves
    const between = await cc(page, 'outside', { card: 0, stretch: 'end' }, { card: 1, stretch: 'start' }, false)
    expect(between.trim()).not.toBe('')
    expect(await copied(page, { card: 0, leaf: 0, at: 2 }, { card: 1, leaf: 1, at: 2 })).toBe(
      [closed.join('\n').slice(2), between, A.join('\n').slice(0, pos(A, 1, 2))].filter((p) => p !== '').join('\n'),
    )
    await deny(page, astral.q)

    // An empty leaf between two others (a nested member with an empty name): written as an empty line.
    const named = await openCard(page, wire, 'ask json names')
    const N = named.leaves
    const empty = N.indexOf('', 1)
    expect(empty).toBeGreaterThan(0)
    expect(await copied(page, { card: 2, leaf: empty - 1, at: 1 }, { card: 2, leaf: empty + 1, at: 1 })).toBe(N.join('\n').slice(pos(N, empty - 1, 1), pos(N, empty + 1, 1)))
    expect(await copied(page, { card: 2, leaf: empty - 1, at: 1 }, { card: 2, leaf: empty + 1, at: 1 })).toContain('\n\n')
    await deny(page, named.q)
  } finally {
    await page.context().close()
  }
})

test("a drag of a selection over a card does not begin; a link's drag beside a card does", async ({ browser }) => {
  const { page, wire } = await chatPage(browser, 'e2e card drag')
  try {
    await page.evaluate(() => {
      const w = window as unknown as { __drags: Array<{ prevented: boolean; link: boolean; meets: boolean }> }
      w.__drags = []
      // After the page's own listener on the document: what the drag's start came to.
      window.addEventListener('dragstart', (e) => {
        const sel = document.getSelection()
        const stretch = document.querySelector('[data-card-text]')
        w.__drags.push({ prevented: e.defaultPrevented, link: e.target instanceof Element && !!e.target.closest('a'), meets: !!sel && sel.rangeCount > 0 && !!stretch && sel.getRangeAt(0).intersectsNode(stretch) })
      })
    })
    const drags = () => page.evaluate(() => (window as unknown as { __drags: Array<{ prevented: boolean; link: boolean; meets: boolean }> }).__drags)
    const { q, leaves: L } = await openCard(page, wire, 'markdown ask short')
    budget(10 * STEP_MS + 2 * LONG_MS)
    const value = L.length - 1
    // The selection over the card's last leaf, dragged from the middle of its text.
    expect(await cc(page, 'select', { card: 0, leaf: value, at: 0 }, { card: 0, leafEdge: value, end: true })).toBeGreaterThan(0)
    const box = (await q.locator('[data-card-leaf]').nth(value).boundingBox())!
    await page.mouse.move(box.x + Math.min(box.width / 2, 20), box.y + box.height / 2)
    await page.mouse.down()
    await page.mouse.move(box.x + 200, box.y + 120, { steps: 8 })
    await page.mouse.up()
    await expect.poll(async () => (await drags()).length, { timeout: STEP_MS }).toBe(1)
    expect((await drags())[0]).toEqual({ prevented: true, link: false, meets: true })
    await deny(page, q)

    // The turn's words hold a link: dragged while a selection over the card above stands, it is the engine's drag.
    const link = page.locator('[data-chat-view] [data-chat-turn]').last().locator('a[href^="https:"]')
    await expect(link).toBeVisible({ timeout: LONG_MS })
    await link.scrollIntoViewIfNeeded()
    expect(await cc(page, 'select', { card: 0, leaf: 0, at: 0 }, { card: 0, leafEdge: 0, end: true })).toBeGreaterThan(0)
    const at = (await link.boundingBox())!
    await page.mouse.move(at.x + at.width / 2, at.y + at.height / 2)
    await page.mouse.down()
    await page.mouse.move(at.x + 200, at.y + 120, { steps: 8 })
    await page.mouse.up()
    await expect.poll(async () => (await drags()).length, { timeout: STEP_MS }).toBe(2)
    expect((await drags())[1]).toEqual({ prevented: false, link: true, meets: true })
  } finally {
    await page.context().close()
  }
})

/** What the page's copy, cut and drag came to, after the page's own listener on the document: whether it was cancelled. */
async function recordEvents(page: Page): Promise<void> {
  await page.evaluate(() => {
    const w = window as unknown as { __events: Array<{ type: string; prevented: boolean }> }
    w.__events = []
    for (const type of ['copy', 'cut', 'dragstart']) window.addEventListener(type, (e) => w.__events.push({ type, prevented: e.defaultPrevented }))
  })
}
const lastEvent = (page: Page, type: string) =>
  page.evaluate((t) => (window as unknown as { __events: Array<{ type: string; prevented: boolean }> }).__events.filter((e) => e.type === t).at(-1) ?? null, type)
const eventCount = (page: Page, type: string) =>
  page.evaluate((t) => (window as unknown as { __events: Array<{ type: string }> }).__events.filter((e) => e.type === t).length, type)

/** A drag begun on the selected text at (x, y): its dragstart, once it has come. */
async function dragFrom(page: Page, at: { x: number; y: number }): Promise<{ type: string; prevented: boolean } | null> {
  const before = await eventCount(page, 'dragstart')
  await page.mouse.move(at.x, at.y)
  await page.mouse.down()
  await page.mouse.move(at.x + 200, at.y + 120, { steps: 8 })
  await page.mouse.up()
  await expect.poll(() => eventCount(page, 'dragstart'), { timeout: STEP_MS }).toBe(before + 1)
  return lastEvent(page, 'dragstart')
}

/** The selection's text as the engine reads it, and the middle of its first line's first characters on screen. */
const selectionNow = (page: Page) =>
  page.evaluate(() => {
    const sel = document.getSelection()!
    const r = document.createRange()
    r.setStart(sel.anchorNode!, sel.anchorOffset)
    r.setEnd(sel.anchorNode!, Math.min(sel.anchorOffset + 2, (sel.anchorNode as Text).data.length))
    const box = r.getBoundingClientRect()
    return { text: sel.toString(), x: box.x + box.width / 2, y: box.y + box.height / 2 }
  })

/**
 * On the Yard: the selection made from the drawn text before the tile's chat of session sid to the drawn text after it, nothing focused, and,
 * with drag, a drag's start put to its first text; whether it meets the tile's card, and whether the drag begins.
 */
function enclosingTheTile([sid, drag]: readonly [string, boolean]): { meets: boolean; begins: boolean } {
  const chat = document.querySelector(`[data-session-tile][data-session-id="${sid}"] [data-chat-tile]`)!
  const walk = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT)
  const near = (from: Node, back: boolean) => {
    walk.currentNode = from
    for (let n = back ? walk.previousNode() : walk.nextNode(); n; n = back ? walk.previousNode() : walk.nextNode()) {
      // Text a person sees: not a style's or a script's, drawn.
      const el = n.parentElement
      if ((n as Text).data.trim() && el && !el.closest('style, script') && el.checkVisibility()) return n as Text
    }
    throw new Error('no text there')
  }
  let last: Node = chat
  while (last.lastChild) last = last.lastChild
  const a = near(chat, true)
  const b = near(last, false)
  ;(document.activeElement as HTMLElement | null)?.blur()
  const r = document.createRange()
  r.setStart(a, 0)
  r.setEnd(b, b.data.length)
  const sel = document.getSelection()!
  sel.removeAllRanges()
  sel.addRange(r)
  const meets = r.intersectsNode(chat.querySelector('[data-card-text]')!)
  if (!drag) return { meets, begins: true }
  // A drag's start put to the first element of selected text that the selection holds as the engine reads it (text a person cannot
  // select, the tile's header, is not), outside the tile's chat, in the same task, so that no redraw of the Yard moves it between.
  walk.currentNode = a
  for (let n: Node | null = a; n && r.intersectsNode(n); n = walk.nextNode()) {
    const el = n.parentElement
    if (el && !el.closest('[inert]') && sel.containsNode(el, true)) return { meets, begins: el.dispatchEvent(new DragEvent('dragstart', { bubbles: true, cancelable: true })) }
  }
  throw new Error('no selected text to drag')
}

test("a card no one can select, in a tile's preview or a hidden pane, is no card for the copy or the drag; a copy where no card is and the box's cut and paste are the engine's", async ({ browser }) => {
  const { page, wire, id } = await chatPage(browser, 'e2e card unseen')
  const yard = await dayPage(browser, { server: own.started, width: 2000, height: 810, path: '/yard' })
  try {
    await yard.context().grantPermissions(['clipboard-read', 'clipboard-write'], { origin: new URL(own.started.baseURL).origin })
    const first = await openCard(page, wire, 'ask short')
    budget(20 * STEP_MS + 4 * LONG_MS)

    // The Yard's tile of the chat previews its card behind `inert`: a selection from the text before the tile's chat to the text
    // after it encloses the card, and the copy is the engine's, nothing of the card in it; a drag of it begins.
    const tile = yard.locator(`[data-session-tile][data-session-id="${id}"] [data-chat-tile]`)
    await expect(tile.locator('[data-card-text] [data-card-leaf]').first()).toBeAttached({ timeout: LONG_MS })
    await expect(tile).toHaveAttribute('inert', /.*/)
    await recordEvents(yard)
    const tileCard = (await drawnCard(tile.locator('[data-permission-question]').first())).leaves.filter((l) => l.length >= 8)
    expect(tileCard.length).toBeGreaterThan(0)
    expect(await yard.evaluate(enclosingTheTile, [id, false] as const)).toEqual({ meets: true, begins: true })
    const inTile = await selectionNow(yard)
    await yard.evaluate((t) => navigator.clipboard.writeText(t), BEFORE)
    await yard.keyboard.press('ControlOrMeta+C')
    const yardCopy = await yard.evaluate(() => navigator.clipboard.readText())
    expect(await lastEvent(yard, 'copy')).toEqual({ type: 'copy', prevented: false })
    expect(yardCopy).toBe(inTile.text)
    for (const leaf of tileCard) expect(yardCopy).not.toContain(leaf)
    // The tile's text before its chat cannot be selected, so no mouse's press there begins a drag: the drag's start is put to the
    // selected text.
    expect(await yard.evaluate(enclosingTheTile, [id, true] as const)).toEqual({ meets: true, begins: true })
    expect(await lastEvent(yard, 'dragstart')).toEqual({ type: 'dragstart', prevented: false })

    // A pane kept hidden: the first card, answered, its section not drawn. A selection that encloses it alone copies as the engine
    // does, nothing of the card in it, and its drag begins; one that runs on into the next card writes that card's part, the
    // engine's text before it, and nothing of the hidden card.
    await deny(page, first.q)
    const second = await openCard(page, wire, 'ask short')
    await recordEvents(page)
    await page.evaluate(() => {
      ;(document.querySelectorAll('[data-chat-view] [data-permission-question]')[0] as HTMLElement).style.display = 'none'
    })
    expect(await cc(page, 'select', { card: 0, outside: 'before', at: 0 }, { card: 0, outside: 'after', at: 3 })).toBeGreaterThan(0)
    const hidden = await selectionNow(page)
    expect(await copied(page, { card: 0, outside: 'before', at: 0 }, { card: 0, outside: 'after', at: 3 })).toBe(hidden.text)
    expect(await lastEvent(page, 'copy')).toEqual({ type: 'copy', prevented: false })
    expect(hidden.text).not.toContain('Run a command?')
    expect(await dragFrom(page, hidden)).toEqual({ type: 'dragstart', prevented: false })
    const L = second.leaves
    const before = await cc(page, 'outside', { card: 0, outside: 'before', at: 0 }, { card: 1, stretch: 'start' }, true)
    expect(before).not.toContain('Run a command?')
    expect(await copied(page, { card: 0, outside: 'before', at: 0 }, { card: 1, leaf: 1, at: 2 })).toBe(
      [before, L.join('\n').slice(0, pos(L, 1, 2))].filter((p) => p !== '').join('\n'),
    )
    expect(await lastEvent(page, 'copy')).toEqual({ type: 'copy', prevented: true })
    await page.evaluate(() => {
      ;(document.querySelectorAll('[data-chat-view] [data-permission-question]')[0] as HTMLElement).style.display = ''
    })

    // The same card hidden by `visibility` in an engine that gives no `checkVisibility` (its leaves answer for themselves here):
    // its leaves keep their boxes, and it is still no card for the copy, the cut or the drag.
    const veil = (on: boolean) =>
      page.evaluate((hide) => {
        const q = document.querySelectorAll('[data-chat-view] [data-permission-question]')[0] as HTMLElement
        q.style.visibility = hide ? 'hidden' : ''
        for (const l of Array.from(q.querySelectorAll('[data-card-leaf]'))) {
          if (hide) Object.defineProperty(l, 'checkVisibility', { value: undefined, configurable: true })
          else delete (l as unknown as { checkVisibility?: unknown }).checkVisibility
        }
        return Array.from(q.querySelectorAll<HTMLElement>('[data-card-leaf]')).some((l) => l.getClientRects().length > 0)
      }, on)
    // Hidden so, the leaves still have boxes: the look at a box alone would take the card for one a person can select.
    expect(await veil(true)).toBe(true)
    expect(await cc(page, 'select', { card: 0, outside: 'before', at: 0 }, { card: 0, outside: 'after', at: 3 })).toBeGreaterThan(0)
    const veiled = await selectionNow(page)
    expect(await copied(page, { card: 0, outside: 'before', at: 0 }, { card: 0, outside: 'after', at: 3 })).toBe(veiled.text)
    expect(await lastEvent(page, 'copy')).toEqual({ type: 'copy', prevented: false })
    await copied(page, { card: 0, outside: 'before', at: 0 }, { card: 0, outside: 'after', at: 3 }, 'X')
    expect(await lastEvent(page, 'cut')).toEqual({ type: 'cut', prevented: false })
    expect(await cc(page, 'select', { card: 0, outside: 'before', at: 0 }, { card: 0, outside: 'after', at: 3 })).toBeGreaterThan(0)
    expect(await dragFrom(page, await selectionNow(page))).toEqual({ type: 'dragstart', prevented: false })
    await veil(false)

    // Where no card is, the copy is the engine's: part of the agent's words, exactly.
    const words = await page.evaluate(() => {
      const el = Array.from(document.querySelectorAll('[data-chat-view] [data-chat-words]')).at(-1)!
      const t = document.createTreeWalker(el, NodeFilter.SHOW_TEXT).nextNode() as Text
      ;(document.activeElement as HTMLElement | null)?.blur()
      const r = document.createRange()
      r.setStart(t, 0)
      r.setEnd(t, Math.min(10, t.data.length))
      document.getSelection()!.removeAllRanges()
      document.getSelection()!.addRange(r)
      return r.toString()
    })
    expect(words.length).toBeGreaterThan(3)
    await page.evaluate((t) => navigator.clipboard.writeText(t), BEFORE)
    await page.keyboard.press('ControlOrMeta+C')
    expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(words)
    expect(await lastEvent(page, 'copy')).toEqual({ type: 'copy', prevented: false })

    // The box's own cut and paste, with a card on the page.
    const box = page.locator('[data-chat-box] textarea').first()
    await box.fill('a line cut and pasted back')
    await box.focus()
    await page.keyboard.press('ControlOrMeta+A')
    await page.keyboard.press('ControlOrMeta+X')
    await expect(box).toHaveValue('')
    expect(await page.evaluate(() => navigator.clipboard.readText())).toBe('a line cut and pasted back')
    expect(await lastEvent(page, 'cut')).toEqual({ type: 'cut', prevented: false })
    await page.keyboard.press('ControlOrMeta+V')
    await expect(box).toHaveValue('a line cut and pasted back')
    await box.fill('')
    await deny(page, second.q)
  } finally {
    await yard.context().close()
    await page.context().close()
  }
})


/** The repository's root, where the Go test runs. */
const root = fileURLToPath(new URL('../..', import.meta.url))
/** The most the Go test that judges the copies may take to build and run: a bound on a hang. */
const JUDGE_MS = 20 * 60_000

test("a card's text copied and cut off the page is judged output from the card by the server's copied-output check", async ({ browserName }, testInfo) => {
  void browserName
  testInfo.setTimeout(testInfo.timeout + JUDGE_MS)
  expect(judged, 'the copies of the first test').not.toBeNull()
  const dir = mkdtempSync(join(tmpdir(), 'card-copy-'))
  const file = join(dir, 'copies.json')
  writeFileSync(file, JSON.stringify({ card: judged!.card.toString('base64'), copies: judged!.copies }))
  let out = ''
  try {
    const code = await new Promise<number>((resolve) => {
      const child = spawn('go', ['test', './internal/api/', '-run', '^TestACardCopiedOffThePageIsOutputFromTheCard$', '-count=1', '-v'], {
        cwd: root,
        env: { ...process.env, CARD_COPY_FILE: file, GOFLAGS: '-buildvcs=false' },
        stdio: ['ignore', 'pipe', 'pipe'],
      })
      const bound = setTimeout(() => child.kill(), JUDGE_MS)
      child.stdout.on('data', (d: Buffer) => (out += d.toString()))
      child.stderr.on('data', (d: Buffer) => (out += d.toString()))
      child.on('exit', (c) => {
        clearTimeout(bound)
        resolve(c ?? -1)
      })
    })
    expect(code, out).toBe(0)
    expect(out, 'the Go test ran').toContain('--- PASS: TestACardCopiedOffThePageIsOutputFromTheCard')
  } finally {
    rmSync(dir, { recursive: true, force: true })
  }
})
