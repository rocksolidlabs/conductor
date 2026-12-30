<script lang="ts">
const HEX = /^#[0-9a-fA-F]{3,8}$/
</script>

<script setup lang="ts">
import { renderMarkdown } from '~/utils/markdown'
import { chatFences, codeHead, CODE_COLOURS, CODE_THEMES, CodeColours, highlightable, type ChatFence, type Painted } from '~/utils/chatCode'

/**
 * One block of an agent's words in a chat (docs/plans/chat-or-terminal.md, design 11): Markdown without HTML (renderMarkdown never
 * renders raw HTML), a link only to https with its address as its title, no image. Rendered again only when its text changes, so a
 * long chat streams without rendering every block at each change.
 *
 * In a conversation's rows (`framed`; a tile's small form keeps the plain block) each fenced block renderMarkdown drew is then framed
 * by elements made with the DOM's own calls, never markup: a head whose text is the block's language and line count (chatFences,
 * from the same Markdown parsed again: the order renderMarkdown draws the blocks in) and, where the block's lines stand in the words
 * as written but for white space at their start, a Copy that writes them as drawn through useCopy; any other block (a quote's) has
 * no Copy. The plain block is drawn first; its colours come after from shiki's tokens, each set as a text node in a span
 * whose colour is a hex value, and only where the block is within its bounds and shiki knows its language (highlightable). `seq`
 * names the text block, so that each frame carries an id (`data-chat-code="<seq>:<place>"`) the Session panel can bring into view.
 */
const props = withDefaults(defineProps<{ text: string; framed?: boolean; seq?: number }>(), { framed: false, seq: 0 })
const html = computed(() => renderMarkdown(props.text, { dir: '', relativeLinks: false, agentWords: true }).html)

const host = ref<HTMLElement | null>(null)
const copy = useCopy()
const colorMode = useColorMode()
const dark = computed(() => colorMode.value === 'dark')
/** The chat's colours already made (ChatView's): a block drawn again is coloured from them at once; outside a chat, this block's own. */
const colours = inject(CODE_COLOURS, null) ?? new CodeColours()
/** The blocks framed by the last pass, for the colours to be drawn again in the other theme. */
let framed: Array<{ pre: HTMLElement; fence: ChatFence; place: number }> = []
let pass = 0

const SVG = 'http://www.w3.org/2000/svg'
/** Lucide's copy icon, drawn with the DOM's own calls. */
function copyIcon(): SVGSVGElement {
  const svg = document.createElementNS(SVG, 'svg')
  for (const [k, v] of Object.entries({ viewBox: '0 0 24 24', width: '14', height: '14', fill: 'none', stroke: 'currentColor', 'stroke-width': '2', 'stroke-linecap': 'round', 'stroke-linejoin': 'round', 'aria-hidden': 'true' })) svg.setAttribute(k, v)
  const rect = document.createElementNS(SVG, 'rect')
  for (const [k, v] of Object.entries({ x: '8', y: '8', width: '14', height: '14', rx: '2', ry: '2' })) rect.setAttribute(k, v)
  const path = document.createElementNS(SVG, 'path')
  path.setAttribute('d', 'M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2')
  svg.append(rect, path)
  return svg
}

function frame(pre: HTMLElement, fence: ChatFence, place: number) {
  const figure = document.createElement('figure')
  figure.className = 'chat-code'
  figure.setAttribute('data-chat-code', `${props.seq}:${place}`)
  const head = document.createElement('figcaption')
  head.className = 'chat-code-head'
  const label = document.createElement('span')
  label.className = 'chat-code-label'
  label.setAttribute('data-chat-code-head', '')
  label.textContent = codeHead(fence)
  head.append(label)
  // Copy only where the block's lines stand in the words as written but for white space at their start; it writes them as drawn.
  const lines = fence.copy
  if (lines !== null) {
    const button = document.createElement('button')
    button.type = 'button'
    button.className = 'chat-code-copy'
    button.setAttribute('data-chat-code-copy', '')
    button.append(copyIcon(), document.createTextNode('Copy'))
    button.addEventListener('click', () => void copy(lines))
    head.append(button)
  }
  const scroll = document.createElement('div')
  scroll.className = 'chat-code-scroll'
  pre.replaceWith(figure)
  scroll.append(pre)
  figure.append(head, scroll)
}

/** Frames each fenced block of the words as drawn now; a count that does not match the fences parsed leaves them all plain. */
function enhance() {
  const el = host.value
  pass++
  framed = []
  if (!el || !props.framed) return
  const pres = Array.from(el.querySelectorAll<HTMLElement>('pre.md-code, pre.md-mermaid'))
  const fences = chatFences(props.text)
  if (!pres.length || pres.length !== fences.length) return
  pres.forEach((pre, i) => frame(pre, fences[i]!, i))
  framed = pres.map((pre, i) => ({ pre, fence: fences[i]!, place: i }))
  void colour(pass)
}

async function colour(n: number) {
  const todo = framed.filter((b) => highlightable(b.fence))
  if (!todo.length) return
  const theme = CODE_THEMES[dark.value ? 'dark' : 'light']
  let shiki: typeof import('shiki')
  try {
    shiki = await import('shiki')
  } catch {
    return
  }
  for (const { pre, fence, place } of todo) {
    if (n !== pass) return
    let lines: Painted
    try {
      // Tokenized from a copy of the code of its own, never from a slice of the reply's text.
      lines = await colours.colour(`${props.seq}:${place}`, theme, fence.lang, fence.code, async (code) => {
        const tokens = await shiki.codeToTokensBase(code, { lang: fence.lang as never, theme })
        return tokens.map((line) => line.map((t) => ({ text: t.content, color: t.color ?? '', style: t.fontStyle ?? 0 })))
      })
    } catch {
      // A language shiki does not have, or a highlighter that throws: the block stays plain.
      continue
    }
    if (n !== pass || !pre.isConnected) return
    paint(pre, lines, fence.code)
  }
}

/** The block's code as coloured spans, each token a text node; drawn only when the tokens hold the code exactly. */
function paint(pre: HTMLElement, lines: Painted, code: string) {
  if (lines.map((l) => l.map((t) => t.text).join('')).join('\n') !== code) return
  const into = pre.querySelector('code') ?? pre
  const out = document.createDocumentFragment()
  lines.forEach((line, i) => {
    if (i > 0) out.append(document.createTextNode('\n'))
    for (const t of line) {
      const span = document.createElement('span')
      if (HEX.test(t.color)) span.style.color = t.color
      if (t.style & 1) span.style.fontStyle = 'italic'
      if (t.style & 2) span.style.fontWeight = '600'
      span.textContent = t.text
      out.append(span)
    }
  })
  into.replaceChildren(out)
  pre.setAttribute('data-chat-code-coloured', '')
}

onMounted(enhance)
onBeforeUnmount(() => pass++)
// Vue sets the HTML again only when it changed: then the blocks are framed again, plain first.
watch(html, enhance, { flush: 'post' })
watch(dark, () => {
  pass++
  void colour(pass)
})
</script>

<template>
  <!-- eslint-disable-next-line vue/no-v-html -->
  <div ref="host" class="chat-words min-w-0 text-sm text-default" :class="framed && 'rows'" data-chat-words v-html="html" />
</template>

<style scoped>
/* A run longer than the row (a path, an address) breaks. Not `anywhere`: that narrows a table's columns, which scroll. */
.chat-words {
  overflow-wrap: break-word;
}
.chat-words :deep(p) {
  margin: 0.4rem 0;
}
.chat-words :deep(pre) {
  margin: 0.5rem 0;
  overflow-x: auto;
  border-radius: 0.375rem;
  background: var(--color-forest-950);
  color: var(--color-forest-100);
  padding: 0.6rem 0.75rem;
  font-family: var(--font-mono);
  font-size: 0.75rem;
}
.chat-words :deep(code) {
  font-family: var(--font-mono);
  font-size: 0.8em;
}
.chat-words :deep(:not(pre) > code) {
  border-radius: 0.25rem;
  background: var(--ui-bg-elevated);
  padding: 0.05rem 0.3rem;
}
.chat-words :deep(ul),
.chat-words :deep(ol) {
  margin: 0.4rem 0;
  padding-left: 1.25rem;
}
.chat-words :deep(ul) {
  list-style: disc;
}
.chat-words :deep(ol) {
  list-style: decimal;
}
.chat-words :deep(a) {
  color: var(--ui-primary);
  text-decoration: underline;
  text-underline-offset: 2px;
}
.chat-words :deep(h1),
.chat-words :deep(h2),
.chat-words :deep(h3) {
  margin: 0.6rem 0 0.3rem;
  font-weight: 600;
}
.chat-words :deep(li.task) {
  list-style: none;
  margin-left: -1.25em;
}
.chat-words :deep(li.task input) {
  margin-right: 0.4em;
  vertical-align: -0.1em;
}
.chat-words :deep(table) {
  border-collapse: collapse;
  display: block;
  overflow-x: auto;
}
.chat-words :deep(th),
.chat-words :deep(td) {
  border: 1px solid var(--ui-border);
  padding: 0.3em 0.75em;
  text-align: left;
}
.chat-words :deep(th) {
  background: var(--ui-bg-elevated);
  font-weight: 600;
}

/* A conversation's rows: blocks 12 px apart, prose at most 76 characters wide, code as wide as the row. */
.chat-words.rows {
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
  line-height: 1.25rem;
}
.chat-words.rows :deep(p),
.chat-words.rows :deep(h1),
.chat-words.rows :deep(h2),
.chat-words.rows :deep(h3),
.chat-words.rows :deep(blockquote),
.chat-words.rows :deep(li:not(:has(pre))) {
  max-width: 76ch;
}
.chat-words.rows :deep(p),
.chat-words.rows :deep(ul),
.chat-words.rows :deep(ol),
.chat-words.rows :deep(h1),
.chat-words.rows :deep(h2),
.chat-words.rows :deep(h3) {
  margin: 0;
}
.chat-words.rows :deep(:not(pre) > code) {
  font-size: 12.5px;
  border-radius: 4px;
  padding: 1px 5px;
}
.chat-words.rows :deep(.chat-code) {
  margin: 0;
  /* Clipped, not hidden: a box that hides its overflow would hold its head in place, and the head stays in view while the code is. */
  overflow: clip;
  border: 1px solid var(--ui-border);
  border-radius: 8px;
}
.chat-words.rows :deep(.chat-code-head) {
  position: sticky;
  top: 0;
  z-index: 1;
  display: flex;
  align-items: center;
  min-height: 33px;
  gap: 8px;
  padding: 4px 6px 4px 12px;
  border-bottom: 1px solid var(--ui-border);
  background: color-mix(in oklab, var(--ui-bg-elevated) 50%, var(--ui-bg));
}
.chat-words.rows :deep(.chat-code-label) {
  flex: 1;
  min-width: 0;
  font-family: var(--font-mono);
  font-size: 11px;
  line-height: 16.5px;
  color: var(--ui-text-muted);
}
.chat-words.rows :deep(.chat-code-copy) {
  display: inline-flex;
  flex: none;
  align-items: center;
  gap: 6px;
  border-radius: 6px;
  padding: 4px 8px;
  font-size: 12px;
  font-weight: 500;
  line-height: 16px;
  color: var(--ui-text);
  cursor: pointer;
}
.chat-words.rows :deep(.chat-code-copy:hover) {
  background: var(--ui-bg-elevated);
}
/* Under a finger, the app's 44 px. */
@media (pointer: coarse) {
  .chat-words.rows :deep(.chat-code-copy) {
    min-height: 44px;
  }
}
.chat-words.rows :deep(.chat-code-copy:focus-visible) {
  outline: 2px solid var(--ui-primary);
  outline-offset: 1px;
}
.chat-words.rows :deep(.chat-code-scroll) {
  overflow-x: auto;
  padding: 12px 14px;
}
.chat-words.rows :deep(.chat-code pre) {
  margin: 0;
  overflow: visible;
  border-radius: 0;
  background: none;
  padding: 0;
  color: var(--ui-text);
  font-size: 13px;
  line-height: 20px;
  white-space: pre;
}
.chat-words.rows :deep(.chat-code pre code) {
  font-size: inherit;
}
</style>
