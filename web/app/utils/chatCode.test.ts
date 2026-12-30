import { readFileSync } from 'node:fs'
import { setFlagsFromString } from 'node:v8'
import { runInNewContext } from 'node:vm'
import { bundledThemes, codeToTokensBase } from 'shiki'
import { describe, expect, it } from 'vitest'
import { renderMarkdown } from './markdown'
import type { TranscriptEntry } from './protocol'
import { chatBlocks, MAX_ENTRY_TEXT, type ChatTurn } from './transcript'
import { approvalsWords, askAgainText, chatCodes, CODE_THEMES, CodeColours, COLOURS_BUDGET, COLOURS_ENTRY_MAX, COLOURS_MAX_ENTRIES, ownCopy, paintedSize, type Painted, cutAtEntryBound, chatFences, chatMessages, codeFirstLine, codeHead, codeLines, highlightable, HIGHLIGHT_MAX_BYTES, HIGHLIGHT_MAX_LINES, PARSED_BUDGET, PARSED_TEXT_MAX, ParsedTexts, replyText, replyTurn, viewWords } from './chatCode'

// The chat's code blocks, a reply's actions and the Session panel's rows (docs/plans/chat-or-terminal.md, design 11): what each block's
// head says and what its Copy writes, what Copy reply writes, which turn carries the actions and what Ask again sends, and the panel's
// rows. What a browser draws is chat-rows.spec.ts's.

const at = '2026-12-06T12:00:00.000Z'
const FIB = [
  'Here is the classic recursive version in Python:',
  '',
  '```python',
  'def fib(n):',
  '    if n < 2:',
  '        return n',
  '    return fib(n - 1) + fib(n - 2)',
  '',
  'print([fib(i) for i in range(10)])  # [0, 1, 1, 2, 3, 5, 8, 13, 21, 34]',
  '```',
  '',
  'Caching fixes that:',
  '',
  '```python',
  'from functools import lru_cache',
  '',
  '@lru_cache(maxsize=None)',
  'def fib(n):',
  '    if n < 2:',
  '        return n',
  '    return fib(n - 1) + fib(n - 2)',
  '```',
].join('\n')

const words = readFileSync(new URL('../components/ChatWords.vue', import.meta.url), 'utf8')
const mainCss = readFileSync(new URL('../assets/css/main.css', import.meta.url), 'utf8')
/** The themes a block is drawn in, loaded as the file is (never inside a test). */
const themes = { dark: (await bundledThemes[CODE_THEMES.dark]()).default, light: (await bundledThemes[CODE_THEMES.light]()).default }
/** What shiki makes of an empty block that names a language, as the chat asks it. */
const emptyTokens = await codeToTokensBase('', { lang: 'js', theme: CODE_THEMES.light })
/** The engine's collector, for the heap measure (Node's own flag, set as the file loads). */
setFlagsFromString('--expose-gc')
const collect = runInNewContext('gc') as () => void

/** WCAG's contrast of two #rrggbb colours. */
function contrast(a: string, b: string): number {
  const lum = (h: string) => {
    const [r, g, bl] = [1, 3, 5].map((i) => parseInt(h.slice(i, i + 2), 16) / 255).map((c) => (c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4))
    return 0.2126 * r! + 0.7152 * g! + 0.0722 * bl!
  }
  const [lo, hi] = [lum(a), lum(b)].sort((x, y) => x - y)
  return (hi! + 0.05) / (lo! + 0.05)
}

describe("the chat's code", () => {
  it('headsEachBlock: its language and its line count, one line said so, the count alone for no language', () => {
    expect(codeHead({ lang: 'python', lines: 6 })).toBe('python · 6 lines')
    expect(codeHead({ lang: 'go', lines: 1 })).toBe('go · 1 line')
    expect(codeHead({ lang: '', lines: 3 })).toBe('3 lines')
    expect(codeHead({ lang: '', lines: 1 })).toBe('1 line')
    expect(codeLines('')).toBe(0)
    expect(codeLines('one')).toBe(1)
    expect(codeLines('one\n\nthree')).toBe(3)
  })

  it('readsTheFencesAsWritten: each block in order, its code exactly the fence content without the break before the closing fence', () => {
    const f = chatFences(FIB)
    expect(f).toHaveLength(2)
    const first = 'def fib(n):\n    if n < 2:\n        return n\n    return fib(n - 1) + fib(n - 2)\n\nprint([fib(i) for i in range(10)])  # [0, 1, 1, 2, 3, 5, 8, 13, 21, 34]'
    expect(f[0]).toEqual({ lang: 'python', lines: 6, code: first, copy: first })
    expect(f[1]!.lines).toBe(7)
    expect(f[1]!.code.startsWith('from functools import lru_cache\n\n@lru_cache')).toBe(true)
    expect(f[1]!.code.endsWith('fib(n - 2)')).toBe(true)
    // A trailing blank line the agent wrote inside the fence is its own, and stays.
    expect(chatFences('```\na\n\n```')[0]!.code).toBe('a\n')
    // Tildes, a fence inside a list item (its indent the list's) and a quote's are blocks too; an indented block is no fence.
    const nested = chatFences('~~~sh\nls\n~~~\n\n1. Run:\n\n   ```bash\n   npm ci\n   ```\n\n> ```\n> quoted\n> ```\n\n    indented code\n')
    expect(nested.map((x) => [x.lang, x.code])).toEqual([['sh', 'ls'], ['bash', 'npm ci'], ['', 'quoted']])
  })

  it('offersCopyWhereItsLinesStandInTheReplyAsWritten: but for white space at their start; a quote\'s block offers none', () => {
    // At the top level: Copy writes the run of the words' own lines the block stands as, byte for byte.
    const top = chatFences(FIB)
    for (const x of top) {
      expect(x.copy).toBe(x.code)
      expect(FIB.split('\n').some((_, i, all) => all.slice(i, i + x.lines).join('\n') === x.copy)).toBe(true)
    }
    expect(chatFences('a\n\n~~~\n  kept indent\n\n~~~\n')[0]!.copy).toBe('  kept indent\n')
    // An unclosed fence, as a streaming reply has it, copies the lines it has so far.
    expect(chatFences('```sh\nls\nwc -l').map((x) => x.copy)).toEqual(['ls\nwc -l'])
    // In a numbered step, a nested list, with tabs, indented: Copy writes the lines as drawn, without the step's indentation.
    expect(chatFences('1. Run:\n\n   ```bash\n   npm ci\n   npm test\n   ```\n')[0]!.copy).toBe('npm ci\nnpm test')
    expect(chatFences('- a\n  - b\n\n    ```\n    npm ci\n      deep\n    ```\n')[0]!.copy).toBe('npm ci\n  deep')
    expect(chatFences('1. Run:\n\n\t```sh\n\tls -la\n\t\techo in\n\t```\n')[0]!.copy).toBe('ls -la\n\techo in')
    expect(chatFences('- ```\n  a\n  ```\n')[0]!.copy).toBe('a')
    expect(chatFences('  ```\n  two in\n  ```\n')[0]!.copy).toBe('two in')
    // A quote's lines differ from the words' by its marks: the block draws, and offers no Copy.
    const quoted = chatFences('> ```text\n> Shelf label amber 4417\n> Shelf label birch 9921\n> ```')
    expect(quoted.map((x) => [x.code, x.copy])).toEqual([['Shelf label amber 4417\nShelf label birch 9921', null]])
    expect(chatFences('1. Step:\n\n   > ```\n   > in a quote\n   > ```\n')[0]!.copy).toBeNull()
    // A line that differs in any byte but white space at its start offers none either.
    expect(chatFences('```\r\nx\r\n```')[0]!.copy).toBeNull()
  })

  it('namesALanguageOnlyByItsLetters: an info string that is no language name gives no head language, and is never asked for colours', () => {
    expect(chatFences('```c++\nx\n```')[0]!.lang).toBe('c++')
    expect(chatFences('```C#\nx\n```')[0]!.lang).toBe('C#')
    expect(chatFences('```python title="a.py"\nx\n```')[0]!.lang).toBe('python')
    for (const info of ['<img src=x onerror=alert(1)>', '"quoted"', 'a'.repeat(25), 'py/thon', '{.python}']) {
      const [x] = chatFences('```' + info + '\nx\n```')
      expect(x!.lang, info).toBe('')
      expect(codeHead(x!), info).toBe('1 line')
      expect(highlightable(x!), info).toBe(false)
    }
  })

  it('drawsTheFencesInRendersOrder: renderMarkdown draws one pre for each fence, in the same order, holding the same code', () => {
    const src = 'a\n\n```js\nlet a = "<b>"\n```\n\n- item\n\n  ```mermaid\n  graph TD\n  ```\n\n```\nplain & simple\n```\n\n> ```text\n> quoted\n> ```\n'
    const html = renderMarkdown(src, { dir: '', relativeLinks: false, agentWords: true }).html
    const pres = [...html.matchAll(/<pre class="md-(code|mermaid)"[^>]*>(?:<code>)?([\s\S]*?)(?:<\/code>)?<\/pre>/g)]
    const fences = chatFences(src)
    expect(pres).toHaveLength(fences.length)
    const unescape = (s: string) => s.replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&quot;/g, '"').replace(/&amp;/g, '&')
    pres.forEach((m, i) => expect(unescape(m[2]!)).toBe(fences[i]!.code + '\n'))
  })

  it('boundsTheColours: past 400 lines or 64 KiB, or with no language, a block is drawn plain', () => {
    const lines = (n: number) => Array.from({ length: n }, (_, i) => `x${i}`).join('\n')
    expect(highlightable({ lang: 'js', code: lines(HIGHLIGHT_MAX_LINES), lines: HIGHLIGHT_MAX_LINES })).toBe(true)
    expect(highlightable({ lang: 'js', code: lines(HIGHLIGHT_MAX_LINES + 1), lines: HIGHLIGHT_MAX_LINES + 1 })).toBe(false)
    expect(highlightable({ lang: 'js', code: 'é'.repeat(HIGHLIGHT_MAX_BYTES / 2), lines: 1 })).toBe(true)
    expect(highlightable({ lang: 'js', code: 'é'.repeat(HIGHLIGHT_MAX_BYTES / 2 + 1), lines: 1 })).toBe(false)
    expect(highlightable({ lang: '', code: 'x', lines: 1 })).toBe(false)
  })

  it("drawsCommentsAtTheContrastFloor: each theme's comment colour at least 4.5:1 on the block's ground, the page's own in that theme", () => {
    // The block has no fill of its own: it sits on the page, white in light and the neutral's 900 in dark (Nuxt UI's --ui-bg).
    const ink900 = /--color-ink-900:\s*(#[0-9a-f]{6});/.exec(mainCss)![1]!
    const grounds = { dark: ink900, light: '#ffffff' }
    for (const k of ['dark', 'light'] as const) {
      const comment = (themes[k].tokenColors ?? []).find((t) => ([] as string[]).concat(t.scope ?? []).includes('comment'))?.settings.foreground
      expect(comment, k).toMatch(/^#[0-9a-fA-F]{6}$/)
      expect(contrast(comment!, grounds[k]), `${k}: ${comment} on ${grounds[k]}`).toBeGreaterThanOrEqual(4.5)
    }
    expect(words).toContain("const theme = CODE_THEMES[dark.value ? 'dark' : 'light']")
  })

  // Much work and no waiting: on a busy machine it runs past vitest's own five seconds. The clock only stops a hang.
  it('keepsOneColouringABlockWithinItsBudget: a coloured block that grows keeps only its newest colours; many blocks stay under the budget', { timeout: 60_000 }, async () => {
    const colours = new CodeColours()
    const paint = async (code: string): Promise<Painted> => code.split('\n').map((l) => l.split(/(?<= )/).map((text) => ({ text, color: '#79c0ff', style: 0 })))
    // Five hundred revisions of one block as it streams: one set of colours kept, its newest, found again only for that code.
    const line = 'const value = compute(input, options) // a line of the block as it streams in.'
    let code = Array.from({ length: 200 }, () => line).join('\n')
    for (let i = 0; i < 500; i++) {
      code += '\n' + line
      const lines = await colours.colour('3:0', 'github-dark-default', 'js', code, paint)
      expect(colours.size).toBe(1)
      expect(colours.bytes).toBe(paintedSize(code, lines))
      expect(colours.bytes).toBeLessThanOrEqual(COLOURS_BUDGET)
    }
    expect(colours.get('3:0', 'github-dark-default', 'js', code)).toBeDefined()
    expect(colours.get('3:0', 'github-dark-default', 'js', code.slice(0, -1))).toBeUndefined()
    expect(colours.get('3:0', 'github-light', 'js', code)).toBeUndefined()
    // Many distinct blocks: the least recently drawn go first, the whole held under the budget.
    const big = Array.from({ length: 3000 }, (_, i) => `let v${i} = ${i} + offset * scale;`).join('\n')
    for (let n = 0; n < 60; n++) {
      await colours.colour(`${10 + n}:0`, 'github-light', 'ts', `// ${n}\n${big}`, paint)
      expect(colours.bytes).toBeLessThanOrEqual(COLOURS_BUDGET)
    }
    expect(colours.size).toBeLessThan(60)
    expect(colours.size).toBeGreaterThan(1)
    // A block whose colours are past their share is coloured and not kept.
    const before = [colours.size, colours.bytes]
    const huge = 'x '.repeat(COLOURS_ENTRY_MAX / 8)
    expect((await colours.colour('999:0', 'github-light', 'txt', huge, paint)).length).toBe(1)
    expect([colours.size, colours.bytes]).toEqual(before)
    // The chat provides one; each block is coloured through it by its own id, never through a cache of the module's.
    expect(words).toContain('const colours = inject(CODE_COLOURS, null) ?? new CodeColours()')
    expect(words).toContain('lines = await colours.colour(`${props.seq}:${place}`, theme, fence.lang, fence.code, async (code) => {')
    expect(words).toContain('const tokens = await shiki.codeToTokensBase(code, {')
    expect(words).not.toContain('new Map')
  })

  it('tokenizesAndKeepsACopyOfItsOwn: the code is copied (ownCopy) before it is tokenized, and the copy is what is kept', async () => {
    const calls: string[] = []
    const colours = new CodeColours((s) => {
      calls.push(`copy ${s}`)
      return ownCopy(s)
    })
    const reply = 'Here:\n\n```js\nconsole.log("the reply\'s own words")\n```\nand more of the reply.'
    const [fence] = chatFences(reply)
    await colours.colour('3:0', 'github-light', 'js', fence!.code, async (code) => {
      calls.push(`make ${code}`)
      return [[{ text: code, color: '#000000', style: 0 }]]
    })
    expect(calls).toEqual([`copy ${fence!.code}`, `make ${fence!.code}`])
    // The copy holds the same text, a string of its own; found again, it is not copied or made again.
    expect(ownCopy(fence!.code)).toBe(fence!.code)
    await colours.colour('3:0', 'github-light', 'js', fence!.code, async () => [])
    expect(calls).toHaveLength(2)
  })

  it('holdsNoEarlierReply: colours kept across a reply\'s growing revisions hold what they count, not the revisions their code came from', async () => {
    // A reply that grows by a block at each revision, between long prose: each block's colours are made once, from the revision it
    // first came in, and found again in every later one. A slice of that revision would keep the whole revision alive.
    const prose = 'This paragraph stands between the blocks so that each revision of the reply is long. '.repeat(12)
    const paint = async (code: string): Promise<Painted> => code.split('\n').map((l) => [{ text: l, color: '#79c0ff', style: 0 }])
    const colours = new CodeColours()
    collect()
    const before = process.memoryUsage().heapUsed
    let reply = ''
    for (let i = 0; i < 200; i++) {
      reply += `${prose}\n\n\`\`\`js\nconsole.log("block number ${i} of the reply")\n\`\`\`\n\n`
      const fences = chatFences(reply)
      for (const [k, f] of fences.entries()) await colours.colour(`3:${k}`, 'github-light', 'js', f.code, paint)
    }
    reply = ''
    collect()
    const kept = process.memoryUsage().heapUsed - before
    expect(colours.size).toBe(200)
    // Two hundred revisions of up to some 230 KB each: held, they would be some 23 MB; the colours count some 90 KB.
    expect(kept).toBeLessThan(4 * 1024 * 1024)
  })

  it('keepsNoEmptyColouringAndHasACeiling: an empty block is not kept; a hundred thousand tiny blocks stay under the ceiling and the budget', async () => {
    const colours = new CodeColours()
    const shikis = async (): Promise<Painted> => emptyTokens.map((line) => line.map((t) => ({ text: t.content, color: t.color ?? '', style: t.fontStyle ?? 0 })))
    expect(emptyTokens).toEqual([[]])
    await colours.colour('3:0', 'github-light', 'js', '', shikis)
    expect([colours.size, colours.bytes]).toEqual([0, 0])
    // Every kept block costs its entry and its lines beside its texts.
    expect(paintedSize('x', [[{ text: 'x', color: '#000000', style: 0 }]])).toBeGreaterThan(256)
    const tiny = async (code: string): Promise<Painted> => [[{ text: code, color: '#000000', style: 0 }]]
    for (let n = 0; n < 100_000; n++) await colours.colour(`${n}:0`, 'github-light', 'js', 'x', tiny)
    expect(colours.size).toBeLessThanOrEqual(COLOURS_MAX_ENTRIES)
    expect(colours.size).toBeGreaterThan(1)
    expect(colours.bytes).toBeLessThanOrEqual(COLOURS_BUDGET)
  })

  it('framesWithTheDomsOwnCalls: the head and Copy are text set on elements made by the DOM, the copy the fence content, no markup made', () => {
    const script = words.slice(0, words.indexOf('<template>'))
    expect(script).not.toMatch(/innerHTML|outerHTML|insertAdjacentHTML|createContextualFragment|DOMParser|v-html/)
    expect(script).toContain('label.textContent = codeHead(fence)')
    expect(script).toContain("button.addEventListener('click', () => void copy(lines))")
    expect(script).toContain('const lines = fence.copy\n  if (lines !== null) {')
    expect(script).toContain("button.append(copyIcon(), document.createTextNode('Copy'))")
    // A colour is set only as a hex value, and a token's text only as text; tokens that do not hold the code exactly draw nothing.
    expect(script).toContain('if (HEX.test(t.color)) span.style.color = t.color')
    expect(script).toContain('span.textContent = t.text')
    expect(script).toContain("if (lines.map((l) => l.map((t) => t.text).join('')).join('\\n') !== code) return")
    // The head, with Copy, stays at the pane's top while its block is in view: sticky, in a box that clips rather than hides.
    const style = words.slice(words.indexOf('<style'))
    expect(style).toMatch(/:deep\(\.chat-code\) \{[^}]*overflow: clip;/)
    expect(style).toMatch(/:deep\(\.chat-code-head\) \{\s*position: sticky;\s*top: 0;/)
    // A count of blocks that does not match the fences leaves every block plain.
    expect(script).toContain('if (!pres.length || pres.length !== fences.length) return')
  })

  it('namesARowByItsFirstLine: the first line with any characters, trimmed', () => {
    expect(codeFirstLine('\n\n   @lru_cache(maxsize=None)\ndef fib(n):')).toBe('@lru_cache(maxsize=None)')
    expect(codeFirstLine('  \n\t\n')).toBe('')
  })
})

const turn = (over: Partial<ChatTurn>): ChatTurn => ({ kind: 'turn', key: '0:1', turn: 1, prompts: [], items: [], steps: [], running: false, outcome: 'done', ...over })
const prompt = (seq: number, over: Partial<TranscriptEntry> = {}): TranscriptEntry => ({ seq, mark: seq, rev: 0, at, kind: 'prompt', turn: 1, text: `message ${seq}`, by: 'person', byName: 'Ada', ...over })

describe("a reply's actions", () => {
  it("copiesTheReplysWords: each text block's own source in order, a blank line between; a file change or a question writes nothing", () => {
    const file: TranscriptEntry = { seq: 4, mark: 4, rev: 0, at, kind: 'file', turn: 1, path: 'a.go' }
    expect(replyText(turn({ items: [{ kind: 'text', seq: 2, ref: 'm1', text: 'First, **bold**.', final: true }, { kind: 'file', entry: file }, { kind: 'text', seq: 5, ref: 'm2', text: '```go\nx\n```', final: true }] }))).toBe('First, **bold**.\n\n```go\nx\n```')
    expect(replyText(turn({ items: [{ kind: 'file', entry: file }] }))).toBe('')
  })

  it('carriesTheActionsOnTheLatestTurnOnceEnded: none while it runs, none on an earlier turn, a notice after it changes nothing', () => {
    const entries: TranscriptEntry[] = [
      { seq: 1, mark: 1, rev: 0, at, kind: 'turn', turn: 1, phase: 'start' },
      { seq: 2, mark: 2, rev: 0, at, kind: 'turn', turn: 1, phase: 'end', outcome: 'done' },
      { seq: 3, mark: 3, rev: 0, at, kind: 'turn', turn: 2, phase: 'start' },
    ]
    expect(replyTurn(chatBlocks(entries))).toBeNull()
    const ended = [...entries, { seq: 4, mark: 4, rev: 0, at, kind: 'turn', turn: 2, phase: 'end', outcome: 'interrupted' } as TranscriptEntry, { seq: 5, mark: 5, rev: 0, at, kind: 'notice', turn: 2, code: 'moved', words: 'Moved to Chat.' } as TranscriptEntry]
    expect(replyTurn(chatBlocks(ended))?.turn).toBe(2)
    expect(replyTurn([])).toBeNull()
  })

  it("asksAgainWithTheMessageAsWritten: the turn's last message that is no answer and of which nothing was expanded, none without text", () => {
    expect(askAgainText(turn({ prompts: [prompt(1), prompt(2, { text: 'say it\nagain' })] }))).toBe('say it\nagain')
    expect(askAgainText(turn({ prompts: [prompt(1), prompt(2, { answers: 'q1', text: undefined })] }))).toBe('message 1')
    // Sent to be expanded with nothing to expand: plain words, an address, a slash inside the line.
    expect(askAgainText(turn({ prompts: [prompt(1, { expanded: true, text: 'plain words, mail a@b.example, and/or this' })] }))).toBe('plain words, mail a@b.example, and/or this')
    // A command or a file in it: none.
    expect(askAgainText(turn({ prompts: [prompt(1, { expanded: true, text: '/fix-issue 12' })] }))).toBe('')
    expect(askAgainText(turn({ prompts: [prompt(1, { expanded: true, text: 'look at @notes.txt please' })] }))).toBe('')
    expect(askAgainText(turn({ prompts: [prompt(1, { expanded: true, text: '  /compact' })] }))).toBe('')
    expect(askAgainText(turn({ prompts: [prompt(1, { expanded: true, text: '/ not a command' })] }))).toBe('')
    expect(askAgainText(turn({ prompts: [prompt(1, { text: '' })] }))).toBe('')
    expect(askAgainText(turn({ prompts: [] }))).toBe('')
  })

  it("asksAgainOnlyForAMessageHeldWhole: none for a text at the entry's bound or past it, whose end the session may have cut", () => {
    const of = (text: string) => askAgainText(turn({ prompts: [prompt(1, { by: 'conductor', byName: undefined, text })] }))
    const under = 'w'.repeat(MAX_ENTRY_TEXT - 4)
    expect(of(under)).toBe(under)
    expect(of('w'.repeat(MAX_ENTRY_TEXT))).toBe('')
    expect(of('w'.repeat(MAX_ENTRY_TEXT + 1345))).toBe('')
    // Cut on a character's boundary: a four-byte character that would pass the bound leaves the text three bytes short of it.
    const cut = 'w'.repeat(MAX_ENTRY_TEXT - 3)
    expect(new TextEncoder().encode(cut + '\u{1F600}').length).toBeGreaterThan(MAX_ENTRY_TEXT)
    expect(of(cut)).toBe('')
    expect(cutAtEntryBound(under)).toBe(false)
    expect(cutAtEntryBound('é'.repeat(MAX_ENTRY_TEXT / 2))).toBe(true)
  })
})

describe('the Session panel', () => {
  const whole: TranscriptEntry[] = [
    { seq: 1, mark: 1, rev: 0, at, kind: 'notice', turn: 0, code: 'moved', words: 'Moved to Chat.' },
    prompt(2),
    { seq: 3, mark: 3, rev: 0, at, kind: 'text', turn: 1, ref: 'm', text: FIB },
    prompt(4, { by: 'conductor', byName: undefined }),
    prompt(5, { by: 'conductor', byName: 'Ada', byPerson: true }),
    prompt(6, { answers: 'q', text: undefined }),
  ]

  it('countsThePeoplesMessagesOfAWholeConversation: none counted where the page lacks its start, a seq, or a gap is open', () => {
    // Conductor's own line is no person's; a line it carried for a person, and an answer, are.
    expect(chatMessages(whole, null)).toBe(3)
    expect(chatMessages(whole, 3)).toBeNull()
    expect(chatMessages(whole.slice(1), null)).toBeNull()
    expect(chatMessages(whole.filter((e) => e.seq !== 3), null)).toBeNull()
    expect(chatMessages([], null)).toBeNull()
    expect(viewWords('protocol', 1)).toBe('Chat, 1 message')
    expect(viewWords('protocol', 3)).toBe('Chat, 3 messages')
    expect(viewWords('protocol', 0)).toBe('Chat, 0 messages')
    expect(viewWords('protocol', null)).toBe('Chat')
    expect(viewWords('terminal', 3)).toBe('Terminal')
  })

  it("listsEveryBlockOldestFirstByTheIdItIsDrawnUnder: the text block's seq and its place", () => {
    const codes = chatCodes(whole)
    expect(codes.map((c) => [c.id, c.lang, c.lines, codeFirstLine(c.code)])).toEqual([
      ['3:0', 'python', 6, 'def fib(n):'],
      ['3:1', 'python', 7, 'from functools import lru_cache'],
    ])
    // A row's Copy is its block's: none for a block whose lines do not stand in the reply as written.
    expect(codes.map((c) => c.copy)).toEqual(codes.map((c) => c.code))
    const quoted = chatCodes([...whole, { seq: 7, mark: 7, rev: 0, at, kind: 'text', turn: 1, ref: 'n', text: 'See:\n\n> ```\n> quoted line\n> ```' }])
    expect(quoted.map((c) => [c.id, c.code, c.copy])).toEqual([['3:0', codes[0]!.code, codes[0]!.code], ['3:1', codes[1]!.code, codes[1]!.code], ['7:0', 'quoted line', null]])
    // The chat draws each frame under that id.
    expect(words).toContain("figure.setAttribute('data-chat-code', `${props.seq}:${place}`)")
  })

  // As much work (above): the clock only stops a hang.
  it('keepsOneParseABlockWithinItsBudget: a block that grows keeps only its latest text; many large blocks stay under the budget', { timeout: 60_000 }, () => {
    const memo = new ParsedTexts()
    // Five hundred revisions of one large block as it streams: one parse kept, its latest, read again only when the text changed.
    const line = 'const value = compute(input, options) // a line of the block as it streams in.\n'
    let text = 'Here:\n\n```js\n' + line.repeat(800)
    for (let i = 0; i < 500; i++) {
      text += line.repeat(2)
      const f = memo.fences(3, text)
      expect(f).toHaveLength(1)
      expect(memo.size).toBeLessThanOrEqual(1)
      expect(memo.bytes).toBeLessThanOrEqual(PARSED_BUDGET)
    }
    expect(memo.size).toBe(1)
    expect(memo.bytes).toBe(2 * text.length)
    expect(memo.fences(3, text)).toBe(memo.fences(3, text))
    // Many distinct large blocks: the oldest read go first, the whole held under the budget.
    const big = (n: number) => '```\n' + `${n} `.padEnd(PARSED_TEXT_MAX / 2 - 16, 'y') + '\n```'
    for (let n = 0; n < 40; n++) {
      expect(memo.fences(100 + n, big(n))[0]!.code.startsWith(`${n} `)).toBe(true)
      expect(memo.bytes).toBeLessThanOrEqual(PARSED_BUDGET)
    }
    expect(memo.size).toBeLessThan(40)
    expect(memo.size).toBeGreaterThan(1)
    // A text past its share of the budget is read and not kept.
    const before = [memo.size, memo.bytes]
    const huge = '```\n' + 'z'.repeat(PARSED_TEXT_MAX) + '\n```'
    expect(memo.fences(999, huge)[0]!.lines).toBe(1)
    expect([memo.size, memo.bytes]).toEqual(before)
    // The Session panel's rows read through it, and say the same as a fresh read.
    expect(chatCodes(whole, memo)).toEqual(chatCodes(whole))
  })

  it('saysTheApprovals: Yolo on or off, in its words', () => {
    expect(approvalsWords(true)).toBe('Yolo on. The agent acts without asking.')
    expect(approvalsWords(false)).toBe('Yolo off. The agent asks first.')
  })
})
