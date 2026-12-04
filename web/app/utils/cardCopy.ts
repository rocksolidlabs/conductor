// A copy or a cut of a selection that meets a permission card's stretch (`[data-card-text]`, PermissionQuestion.vue) a person can
// select (in no inert subtree, a leaf of it drawn), and a drag of one: the page writes the card's text as the session made it, from its own markup (utils/cardNodes.ts), never the engine's reading
// of it. A selection of one range writes, in document order, the text of each stretch it meets (the range clipped to the stretch, a
// boundary that splits a surrogate pair moved outward, cloned and serialized by cloneText) and the text outside every stretch (the
// engine's innerText of that part cloned and attached off screen), joined by one line feed; `text/plain` alone. A selection of more
// than one range that meets a stretch writes nothing: the copy is cancelled and the clipboard keeps what it held. A drag whose target
// lies in a selection that meets a stretch does not begin. Any other copy, cut or drag is the engine's.

/** A node as cloneText reads it: a DOM node, or a test's stand-in. */
export interface CopyNode {
  nodeType: number
  childNodes: ArrayLike<CopyNode>
  data?: string
  hasAttribute?: (name: string) => boolean
}

const ELEMENT = 1
const TEXT = 3

/** A slot's text: each text node its data, each line-break element (`data-card-br`) a line feed, in order; anything else nothing. */
export function slotText(n: CopyNode): string {
  let out = ''
  for (const c of Array.from(n.childNodes)) {
    if (c.nodeType === TEXT) out += c.data ?? ''
    else if (c.nodeType === ELEMENT) out += c.hasAttribute?.('data-card-br') ? '\n' : slotText(c)
  }
  return out
}

/** The leaf elements (`data-card-leaf`) under n, in document order. */
function leavesIn(n: CopyNode, out: CopyNode[]): CopyNode[] {
  for (const c of Array.from(n.childNodes)) {
    if (c.nodeType !== ELEMENT) continue
    if (c.hasAttribute?.('data-card-leaf')) out.push(c)
    else leavesIn(c, out)
  }
  return out
}

/**
 * The text of a clone of part of a card's stretch. `inLeaf`: the clipped range's common ancestor lies in a leaf, and the clone is that
 * leaf's selected text, one slot. Otherwise the slots are the cloned leaf elements in order, an empty one counted, one line feed
 * between consecutive slots and none at a container's boundary.
 */
export function cloneText(clone: CopyNode, inLeaf: boolean): string {
  return inLeaf ? slotText(clone) : leavesIn(clone, []).map(slotText).join('\n')
}

/** A range as the plan reads it: whether it meets a node. */
export interface PlanRange {
  intersectsNode: (n: never) => boolean
}

/** A selection as the plan reads it. */
export interface PlanSelection<R extends PlanRange> {
  rangeCount: number
  getRangeAt: (i: number) => R
}

/**
 * What a copy or a cut of sel writes, given the card stretches in document order: `null` where no range meets a stretch (the engine
 * copies); `{ text: null }` where the selection has more than one range and one meets a stretch (nothing is written); otherwise the
 * text of its one range, as `text` makes it from the stretches it meets.
 */
export function copyPlan<R extends PlanRange, S>(sel: PlanSelection<R>, stretches: readonly S[], text: (r: R, met: S[]) => string): { text: string | null } | null {
  const ranges = Array.from({ length: sel.rangeCount }, (_, i) => sel.getRangeAt(i))
  const meets = (r: R) => stretches.filter((s) => r.intersectsNode(s as never))
  if (!ranges.some((r) => meets(r).length > 0)) return null
  if (ranges.length > 1) return { text: null }
  return { text: text(ranges[0]!, meets(ranges[0]!)) }
}

const isHigh = (c: number) => c >= 0xd800 && c <= 0xdbff
const isLow = (c: number) => c >= 0xdc00 && c <= 0xdfff
/** Whether offset splits a surrogate pair of the text node n. */
const splits = (n: Node, offset: number) => {
  if (n.nodeType !== TEXT) return false
  const d = (n as Text).data
  return offset > 0 && offset < d.length && isHigh(d.charCodeAt(offset - 1)) && isLow(d.charCodeAt(offset))
}

/** The text of range where it meets stretch: clipped to it, its boundaries moved outward off a surrogate pair, cloned, serialized. */
export function stretchText(range: Range, stretch: Element): string {
  const r = stretch.ownerDocument.createRange()
  r.selectNodeContents(stretch)
  if (range.compareBoundaryPoints(Range.START_TO_START, r) > 0) r.setStart(range.startContainer, range.startOffset)
  if (range.compareBoundaryPoints(Range.END_TO_END, r) < 0) r.setEnd(range.endContainer, range.endOffset)
  if (splits(r.startContainer, r.startOffset)) r.setStart(r.startContainer, r.startOffset - 1)
  if (splits(r.endContainer, r.endOffset)) r.setEnd(r.endContainer, r.endOffset + 1)
  const at = r.commonAncestorContainer
  const el = at.nodeType === ELEMENT ? (at as Element) : at.parentElement
  const leaf = el?.closest('[data-card-leaf]')
  return cloneText(r.cloneContents(), !!leaf && stretch.contains(leaf))
}

/** The engine's text of r, a part outside every stretch: its clone attached off screen, read, removed. */
function outsideText(r: Range): string {
  const doc = r.startContainer.ownerDocument ?? document
  const box = doc.createElement('div')
  box.setAttribute('aria-hidden', 'true')
  box.style.cssText = 'position:fixed;left:-100000px;top:0;width:1000px;pointer-events:none'
  box.append(r.cloneContents())
  // A card no one can select there (a tile's preview, a hidden pane) gives nothing of its text.
  for (const s of Array.from(box.querySelectorAll('[data-card-text]'))) s.remove()
  doc.body.append(box)
  try {
    return box.innerText
  } finally {
    box.remove()
  }
}

/** The text a copy of range writes, given the stretches it meets in document order: each part's text, one line feed between. */
export function rangeText(range: Range, met: readonly Element[]): string {
  const doc = range.startContainer.ownerDocument ?? document
  const parts: string[] = []
  const outside = (r: Range) => {
    if (!r.collapsed) parts.push(outsideText(r))
  }
  let from: [Node, number] = [range.startContainer, range.startOffset]
  for (const s of met) {
    const before = doc.createRange()
    before.setStart(...from)
    before.setEndBefore(s)
    outside(before)
    parts.push(stretchText(range, s))
    const after = doc.createRange()
    after.setStartAfter(s)
    from = [after.startContainer, after.startOffset]
  }
  const last = doc.createRange()
  last.setStart(...from)
  last.setEnd(range.endContainer, range.endOffset)
  outside(last)
  return parts.filter((p) => p !== '').join('\n')
}

/**
 * Whether the leaf l is drawn and visible: the engine's own answer where it gives one (`checkVisibility`), else a layout box of its
 * own and a computed visibility of `visible` (an element hidden by `visibility` keeps its box).
 */
function drawn(l: HTMLElement): boolean {
  if (typeof l.checkVisibility === 'function') return l.checkVisibility({ visibilityProperty: true })
  return l.getClientRects().length > 0 && l.ownerDocument.defaultView?.getComputedStyle(l).visibility === 'visible'
}

/**
 * Whether a person can select the stretch s: it lies in no inert subtree (a tile's preview), and a leaf of it is drawn and visible
 * (the stretch itself draws no box of its own). A stretch that is not is no card for the copy or the drag.
 */
function selectable(s: Element): boolean {
  if (s.closest('[inert]')) return false
  return Array.from(s.querySelectorAll<HTMLElement>('[data-card-leaf]')).some(drawn)
}

/** The card stretches of doc a person can select, in document order. */
const stretchesOf = (doc: Document) => Array.from(doc.querySelectorAll('[data-card-text]')).filter(selectable)

function onCopy(ev: ClipboardEvent) {
  const sel = document.getSelection()
  if (!sel || sel.rangeCount === 0 || sel.isCollapsed) return
  const plan = copyPlan(sel, stretchesOf(document), rangeText)
  if (!plan) return
  ev.preventDefault()
  if (plan.text !== null) ev.clipboardData?.setData('text/plain', plan.text)
}

function onDrag(ev: DragEvent) {
  const sel = document.getSelection()
  const target = ev.target as Node | null
  if (!sel || !target || sel.rangeCount === 0 || sel.isCollapsed || !sel.containsNode(target, true)) return
  const stretches = stretchesOf(document)
  for (let i = 0; i < sel.rangeCount; i++) {
    const r = sel.getRangeAt(i)
    if (stretches.some((s) => r.intersectsNode(s))) {
      ev.preventDefault()
      return
    }
  }
}

let installed = 0

/** Installs the document's one listener for copy, cut and dragstart while any chat holds it; returns its release. */
export function holdCardCopy(): () => void {
  if (installed++ === 0) {
    document.addEventListener('copy', onCopy)
    document.addEventListener('cut', onCopy)
    document.addEventListener('dragstart', onDrag)
  }
  let held = true
  return () => {
    if (!held) return
    held = false
    if (--installed === 0) {
      document.removeEventListener('copy', onCopy)
      document.removeEventListener('cut', onCopy)
      document.removeEventListener('dragstart', onDrag)
    }
  }
}
