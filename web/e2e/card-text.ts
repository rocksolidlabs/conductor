import type { Locator, Page, WebSocket as WireSocket } from '@playwright/test'

// A permission card's text as the session made it and as the page draws it (web/app/utils/cardTree.ts, cardNodes.ts): what the specs
// of the card read off the wire and off the drawn card, and a seam on the page's sockets that hands the page a changed card or entry.

/** What the session sent the page of its permission requests: each entry at its latest, and each card part's bytes by seq. */
export interface CardWire {
  entries: Map<number, { seq: number; head?: { text: string }; cardSha256?: string; state?: string }>
  cards: Map<number, Buffer>
  /** The parts the page asked for, by name. */
  asked: string[]
}

/** Keeps what the session sends the page on its session's sockets (TRANSCRIPT frames, 0x0b) and the parts the page asks for. */
export function cardWire(page: Page, sessionId: string): CardWire {
  const wire: CardWire = { entries: new Map(), cards: new Map(), asked: [] }
  const take = (ws: WireSocket) => {
    if (!ws.url().includes(`/ws/sessions/${sessionId}`)) return
    ws.on('framereceived', (f) => {
      if (typeof f.payload === 'string' || f.payload[0] !== 0x0b) return
      const m = JSON.parse(f.payload.subarray(1).toString('utf8')) as { t: string; entry?: { seq: number; kind: string }; entries?: Array<{ seq: number; kind: string }>; seq?: number; name?: string; offset?: number; data?: string }
      for (const e of m.t === 'entry' && m.entry ? [m.entry] : m.t === 'page' ? (m.entries ?? []) : []) if (e.kind === 'permission') wire.entries.set(e.seq, e)
      if (m.t === 'part' && m.name === 'card' && m.seq !== undefined) {
        const before = m.offset ? (wire.cards.get(m.seq) ?? Buffer.alloc(0)).subarray(0, m.offset) : Buffer.alloc(0)
        wire.cards.set(m.seq, Buffer.concat([before, Buffer.from(m.data ?? '', 'base64')]))
      }
    })
    ws.on('framesent', (f) => {
      if (typeof f.payload === 'string' || f.payload[0] !== 0x03) return
      const m = JSON.parse(f.payload.subarray(1).toString('utf8')) as { t: string; part?: { name: string } }
      if (m.t === 'transcript_get' && m.part) wire.asked.push(m.part.name)
    })
  }
  page.on('websocket', take)
  return wire
}

/** A card part's leaves' texts, in drawn order, split by its header's tree, and which of them stand at its top (before its box). */
export function cardLeaves(part: Buffer): { texts: string[]; top: number } {
  const nl = part.indexOf(0x0a)
  const header = JSON.parse(part.subarray(0, nl).toString('utf8')) as { tree: unknown[] }
  const text = part.subarray(nl + 1)
  const texts: string[] = []
  let at = 0
  const walk = (n: unknown[]) => {
    const [t, ...rest] = n as [string, ...unknown[]]
    if (['whole', 'member', 'object', 'array', 'item', 'inset'].includes(t)) {
      for (const k of rest) walk(k as unknown[])
      return
    }
    if (texts.length) at++
    const len = (rest as Array<[string, number]>).reduce((s, p) => s + p[1], 0)
    texts.push(text.subarray(at, at + len).toString('utf8'))
    at += len
  }
  let top = 0
  for (const n of header.tree) {
    walk(n as unknown[])
    if (['ask', 'tool', 'server', 'line'].includes((n as string[])[0]!)) top = texts.length
  }
  return { texts, top }
}

/**
 * The card's stretch as drawn: the text of each leaf in document order (its text nodes, a line break a line feed), and every text node
 * of the stretch that lies in no leaf (none may).
 */
export function drawnCard(q: Locator): Promise<{ leaves: string[]; strays: string[]; nodes: number }> {
  return q.evaluate((section) => {
    const stretch = section.querySelector('[data-card-text]')!
    const leafText = (el: Element): string => {
      let out = ''
      for (const c of Array.from(el.childNodes)) {
        if (c.nodeType === Node.TEXT_NODE) out += (c as Text).data
        else if (c instanceof Element) out += c.matches('[data-card-br]') ? '\n' : leafText(c)
      }
      return out
    }
    const strays: string[] = []
    let nodes = 0
    const walk = document.createTreeWalker(stretch, NodeFilter.SHOW_TEXT)
    for (let n = walk.nextNode(); n; n = walk.nextNode()) {
      nodes++
      const leaf = n.parentElement?.closest('[data-card-leaf]')
      if (!leaf || !stretch.contains(leaf)) strays.push(JSON.stringify((n as Text).data))
    }
    return { leaves: Array.from(stretch.querySelectorAll('[data-card-leaf]')).map(leafText), strays, nodes }
  })
}

/** What the seam does to what the page is handed, one or more of: a byte of a card's text changed, an entry's head or input digest
 *  changed, an entry's head (or its head and its card) taken away, the card's pieces held until released. */
export type Tamper = 'byte' | 'head' | 'input' | 'nohead' | 'nocard' | 'hold'

/**
 * The seam, put on the page before it loads: every socket kept (window.__sockets); `window.__tamper` set to a Tamper changes what
 * TRANSCRIPT frames hand the page; `window.__cardReads` counts the card reads sent; `window.__releaseCard()` hands over what was held.
 */
export async function cardSeam(page: Page): Promise<void> {
  await page.addInitScript(() => {
    type W = { __sockets: WebSocket[]; __tamper?: string; __cardReads: number; __held: Array<() => void>; __releaseCard: () => void }
    const w = window as unknown as W
    w.__sockets = []
    w.__cardReads = 0
    w.__held = []
    w.__releaseCard = () => {
      w.__tamper = undefined
      for (const go of w.__held.splice(0)) go()
    }
    const enc = new TextEncoder()
    const dec = new TextDecoder()
    /** Whether the words t (each ended by a space) hold k. */
    const has = (t: string, k: string) => ` ${t}`.includes(` ${k} `)
    const b64 = (b: Uint8Array) => btoa(Array.from(b, (c) => String.fromCharCode(c)).join(''))
    const unb64 = (s: string) => Uint8Array.from(atob(s), (c) => c.charCodeAt(0))
    /** The first ASCII letter at or after i in b, its case changed: lengths, UTF-8 and the partition all kept. */
    const flip = (b: Uint8Array, i: number) => {
      for (; i < b.length; i++) {
        if ((b[i]! | 0x20) >= 0x61 && (b[i]! | 0x20) <= 0x7a) {
          b[i] = b[i]! ^ 0x20
          return
        }
      }
    }
    const change = (e: { kind?: string; head?: { text: string }; inputSha256?: string; cardSha256?: string }) => {
      if (e.kind !== 'permission') return
      const t = w.__tamper ?? ''
      if (has(t, 'head') && e.head) {
        const t = enc.encode(e.head.text)
        flip(t, 0)
        e.head.text = dec.decode(t)
      }
      if (has(t, 'input') && e.inputSha256) e.inputSha256 = e.inputSha256.slice(0, -1) + (e.inputSha256.endsWith('0') ? '1' : '0')
      if (has(t, 'nohead') || has(t, 'nocard')) delete e.head
      if (has(t, 'nocard')) delete e.cardSha256
    }
    const Native = window.WebSocket
    const handler = Object.getOwnPropertyDescriptor(Native.prototype, 'onmessage')!
    window.WebSocket = class extends Native {
      constructor(url: string | URL, protocols?: string | string[]) {
        super(url, protocols)
        w.__sockets.push(this)
      }
      send(data: string | ArrayBufferLike | Blob | ArrayBufferView) {
        if (data instanceof Uint8Array && data[0] === 0x03 && dec.decode(data.subarray(1)).includes('"name":"card"')) w.__cardReads++
        super.send(data)
      }
      set onmessage(fn: ((ev: MessageEvent) => void) | null) {
        handler.set!.call(this, !fn
          ? null
          : (ev: MessageEvent) => {
              const raw = ev.data instanceof ArrayBuffer ? new Uint8Array(ev.data) : null
              const t = w.__tamper ?? ''
              if (!raw || raw[0] !== 0x0b || !t) return fn(ev)
              const m = JSON.parse(dec.decode(raw.subarray(1))) as { t: string; entry?: object; entries?: object[]; name?: string; offset?: number; data?: string }
              if (m.t === 'part' && m.name === 'card') {
                if (has(t, 'hold')) {
                  w.__held.push(() => fn(ev))
                  return
                }
                if (has(t, 'byte') && m.offset === 0 && m.data) {
                  const b = unb64(m.data)
                  flip(b, b.indexOf(0x0a) + 1)
                  m.data = b64(b)
                }
              }
              for (const e of m.t === 'entry' && m.entry ? [m.entry] : m.t === 'page' ? (m.entries ?? []) : []) change(e)
              const body = enc.encode(JSON.stringify(m))
              const out = new Uint8Array(body.length + 1)
              out[0] = 0x0b
              out.set(body, 1)
              fn(new MessageEvent('message', { data: out.buffer }))
            })
      }
      get onmessage() {
        return handler.get!.call(this) as ((ev: MessageEvent) => void) | null
      }
    } as typeof WebSocket
  })
}

/** Sets what the seam does from now on. */
export async function tamper(page: Page, ...t: Tamper[]): Promise<void> {
  await page.evaluate((v) => {
    ;(window as unknown as { __tamper?: string }).__tamper = v
  }, t.length ? `${t.join(' ')} ` : undefined)
}

/** Hands the page what the seam held, and changes nothing more. */
export async function release(page: Page): Promise<void> {
  await page.evaluate(() => (window as unknown as { __releaseCard: () => void }).__releaseCard())
}

/** How many card reads the page has sent. */
export function cardReads(page: Page): Promise<number> {
  return page.evaluate(() => (window as unknown as { __cardReads: number }).__cardReads)
}
