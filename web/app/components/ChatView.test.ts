import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import { renderMarkdown } from '../utils/markdown'
import type { TranscriptEntry, TranscriptReply, TranscriptRequest } from '../utils/protocol'
import { atChatEnd, CHAT_END_SLACK, chatBlocks, permissionFoot, readPart, stepsLine } from '../utils/transcript'

// A session run as a chat (docs/plans/chat-or-terminal.md, design 11). The app's vitest mounts no component: the rules are the
// functions ChatView.vue and ToolStepRow.vue draw from, and their source is checked for the bindings that draw them; what a browser
// shows is chat-view.spec.ts's.

const view = readFileSync(new URL('./ChatView.vue', import.meta.url), 'utf8')
const row = readFileSync(new URL('./ToolStepRow.vue', import.meta.url), 'utf8')
const diff = readFileSync(new URL('./InlineDiff.vue', import.meta.url), 'utf8')
const words = readFileSync(new URL('./ChatWords.vue', import.meta.url), 'utf8')
const question = readFileSync(new URL('./PermissionQuestion.vue', import.meta.url), 'utf8')
const terminal = readFileSync(new URL('./TerminalView.vue', import.meta.url), 'utf8')
const own = readFileSync(new URL('./OwnLineRow.vue', import.meta.url), 'utf8')
const tile = readFileSync(new URL('./SessionTile.vue', import.meta.url), 'utf8')
const wall = readFileSync(new URL('./RunWall.vue', import.meta.url), 'utf8')
const template = (src: string) => src.slice(src.indexOf('<template>'))
const at = '2026-11-25T12:00:00.000Z'
const tool = (seq: number): TranscriptEntry => ({ seq, mark: seq, rev: 1, at, kind: 'tool', turn: 1, tool: 'Bash', summary: `step ${seq}`, status: 'ok', durationMs: 1234, outputBytes: 9, ref: `toolu_${seq}`, inputSha256: 'a'.repeat(64) })

describe('the chat', () => {
  it("drawsMarkdownWithoutHtml: an agent's raw HTML is text, a link only to https, no image loaded", () => {
    const html = renderMarkdown('**bold** <img src=x onerror="alert(1)"> [plain](http://example.invalid/) [safe](https://example.invalid/) ![pic](https://example.invalid/p.png) [here](notes.md)', { dir: '', relativeLinks: false, agentWords: true }).html
    expect(html).toContain('<strong>bold</strong>')
    expect(html).not.toMatch(/<img/)
    expect(html).toContain('&lt;img src=x onerror=&quot;alert(1)&quot;&gt;')
    expect(html).toContain('<a href="https://example.invalid/"')
    // A link's address is its title: words that name another address do not hide where it goes.
    expect(renderMarkdown('[https://bank.example/](https://evil.example/x)', { dir: '', relativeLinks: false, agentWords: true }).html).toContain('title="https://evil.example/x"')
    expect(html).not.toContain('href="http://example.invalid/"')
    expect(html).not.toContain('href="notes.md"')
    expect(html).not.toContain('data-md-link')
    // The words are set through that renderer alone, with those options, by ChatWords; nothing else of an entry is set as HTML.
    expect(words).toContain("const html = computed(() => renderMarkdown(props.text, { dir: '', relativeLinks: false, agentWords: true }).html)")
    expect((words.match(/v-html=/g) ?? []).length).toBe(1)
    expect(words).toContain('v-html="html"')
    expect(template(view) + template(row) + template(diff)).not.toContain('v-html')
    expect(view).toContain('<ChatWords v-if="it.kind === \'text\'" :text="it.text" />')
  })

  it('foldsStepsIntoOneLine: a turn\'s steps are one line until opened, and no count of tokens, timing or id is on the surface', () => {
    const entries: TranscriptEntry[] = [
      { seq: 1, mark: 1, rev: 0, at, kind: 'turn', turn: 1, phase: 'start' },
      ...Array.from({ length: 12 }, (_, i) => tool(i + 2)),
      { seq: 14, mark: 14, rev: 0, at, kind: 'turn', turn: 1, phase: 'end', outcome: 'done', durationMs: 9000, usage: { inputTokens: 10, outputTokens: 20, costUsd: 0.01 } },
    ]
    const [t] = chatBlocks(entries)
    if (t?.kind !== 'turn') throw new Error('a turn')
    expect(t.steps).toHaveLength(12)
    expect(t.items).toHaveLength(0)
    expect(stepsLine(t)).toBe('12 steps')
    expect(stepsLine({ ...t, running: true })).toBe('Working.')
    // The rows are drawn only once the line is opened.
    expect(view).toMatch(/<ul v-if="opened\.has\(b\.key\)"[^>]*data-chat-step-rows>\s*<ToolStepRow/)
    // Nothing of the timings, the usage or an agent's or the session's ids is drawn by the chat's components.
    for (const src of [view, row, diff, words]) {
      const t = template(src)
      expect(t).not.toMatch(/durationMs|usage|inputTokens|outputTokens|costUsd|outputBytes|inputBytes|inputSha256/)
      expect(t).not.toMatch(/\{\{[^}]*\.(ref|call|question|parent|seq|mark|rev)\b[^}]*\}\}/)
    }
  })

  it('stepOpensItsParts: opening a row sends one transcript_get part, for its output', async () => {
    const asked: TranscriptRequest[] = []
    const get = async (req: TranscriptRequest): Promise<TranscriptReply> => {
      asked.push(req)
      return { t: 'part', reqId: 'r', seq: 7, name: 'output', offset: 0, total: 9, kept: 9, bytes: new TextEncoder().encode('notes.txt') }
    }
    const part = await readPart(get, 7, 'output')
    expect(new TextDecoder().decode(part.bytes)).toBe('notes.txt')
    expect(asked).toEqual([{ part: { seq: 7, name: 'output', offset: 0 } }])
    // The row reads its output as it opens, once: a row opened again draws what it read.
    expect(row).toContain("if (!opened.value || output.value !== null || props.entry.status === 'running') return")
    expect(row).toContain("const part = await props.read(props.entry.seq, 'output')")
    expect(row).toMatch(/data-tool-step-row @click="toggle"/)
    expect(view).toContain('const get = (req: TranscriptRequest) => conn.transcriptGet(req)')
    expect(view).toContain('const read = (seq: number, name: TranscriptPartName) => readPart(get, seq, name)')
  })

  it("rendersEachBlockOnce: an agent's block of words is rendered again only when its own text changes, not at every change of the chat", () => {
    // Its own component, whose rendering is computed from its text alone (`framed` and `seq` say how its code blocks are framed).
    expect(words).toContain('defineProps<{ text: string; framed?: boolean; seq?: number }>()')
    expect(words).toContain("const html = computed(() => renderMarkdown(props.text, { dir: '', relativeLinks: false, agentWords: true }).html)")
    // Its frames are made again only where Vue set the HTML again: when the text changed.
    expect(words).toContain("watch(html, enhance, { flush: 'post' })")
    expect(view).not.toContain('renderMarkdown(')
  })

  it("opensChangesOnlyWhereTheEditorIs: a file change's link is drawn only where the page opens the editor's diff tab", () => {
    expect(view).toContain(':can-open="!readOnly && opensChanges"')
    expect(view).toContain('opensChanges: false')
    const terminal = readFileSync(new URL('./TerminalView.vue', import.meta.url), 'utf8')
    expect(terminal).toContain(':opens-changes="opensChanges"')
    expect(terminal).toContain('opensChanges: false')
    const pages = (p: string) => readFileSync(new URL(`../pages/${p}`, import.meta.url), 'utf8')
    // The session's whole view is SessionBoard, which its page and a crew's page draw through SessionView (UX3 R72).
    const sessionView = readFileSync(new URL('./SessionBoard.vue', import.meta.url), 'utf8')
    expect(sessionView).toMatch(/operator\s+opens-changes/)
    for (const p of ['yard.vue', 'roundhouse.vue', 'join/[token].vue']) expect(pages(p), p).not.toContain('opens-changes')
  })

  it("noBarBesideTheQuestion: where the chat shows a permission question, no reply bar repeats it", () => {
    const pages = (p: string) => readFileSync(new URL(`../pages/${p}`, import.meta.url), 'utf8')
    // The session's whole view is SessionBoard, which its page and a crew's page draw through SessionView (UX3 R72).
    const sessionView = readFileSync(new URL('./SessionBoard.vue', import.meta.url), 'utf8')
    expect(sessionView).toContain(`<QuickReplyBar v-else-if="!askInChat && !(way === 'protocol' && answersInChat(attention))"`)
    expect(sessionView).toContain(`<QuickReplyBar v-if="!answersInChat(attention)"`)
    expect(pages('join/[token].vue')).toContain(`<QuickReplyBar v-if="!(joinWay === 'protocol' && answersInChat(attention))"`)
    expect(pages('yard.vue')).toContain(`<QuickReplyBar v-if="!(focused.way === 'protocol' && answersInChat(focused.attention))"`)
  })

  it('drawsTheAskAboveTheBox: the card for a question sits between the conversation and the box, in the chat\'s column', () => {
    const t = template(view)
    const scroll = t.indexOf('data-chat-scroll')
    const ask = t.indexOf('<slot name="ask" />')
    const box = t.indexOf('<ChatComposer')
    expect(scroll).toBeGreaterThan(-1)
    expect(ask).toBeGreaterThan(scroll)
    expect(box).toBeGreaterThan(ask)
    // The conversation fills its column, the box with it: nothing is centred in a narrower one.
    expect(t).toMatch(/<div v-if="\$slots\.ask \|\| controls" class="w-full[^"]*" data-chat-foot>/)
    expect(t).not.toContain('max-w-3xl')
    // The terminal hands the page's card to its chat, and the session page fills it in Chat alone.
    const terminal = readFileSync(new URL('./TerminalView.vue', import.meta.url), 'utf8')
    expect(terminal).toContain('<template v-if="$slots.ask" #ask><slot name="ask" /></template>')
    const page = readFileSync(new URL('./SessionBoard.vue', import.meta.url), 'utf8') // the session's whole view (UX3 R72)
    expect(page).toContain('<template v-if="askInChat" #ask>')
  })

  it("drawsATileReadOnly: a chat's tile is the end of the conversation, with no box, no Stop and no answer, always at its end", () => {
    expect(view).toContain("const controls = computed(() => !props.tile && !props.readOnly && (conn.role.value === 'control' || (props.starting && !conn.welcome.value)))")
    // A tile never answers (permissionFoot: a tile's foot is never buttons).
    expect(view).toContain("const canAnswer = computed(() => foot.value === 'buttons')")
    expect(permissionFoot({ tile: true, readOnly: false, answerer: true })).not.toBe('buttons')
    expect(view).toContain('draw = { first: !readIn, stood: !readIn || !el || props.tile || ')
    expect(view).toContain('const card = !props.tile && from.find(isTall)')
    expect(view).toContain(':inert="tile || undefined"')
    expect(view).toContain(':data-chat-tile="tile ? \'\' : undefined"')
    // The box is the controls' alone, and the Stop is the box's.
    expect(template(view)).toMatch(/<ChatComposer\s+v-if="controls"/)
    expect(terminal).toContain('<ChatView v-else-if="chatShown" tile :connection="conn" read-only :operator="operator" class="absolute inset-0 z-10" />')
    expect(terminal).not.toContain('Runs as a chat.')
  })

  it('leavesALineForARequestOutOfView: an open permission card scrolled away is said above the box, with Show it', () => {
    expect(view).toContain("if (it.kind === 'permission' && it.entry.state === 'open') return it.entry")
    expect(view).toContain('const away = r.bottom <= s.top || r.top >= s.bottom')
    // The line takes its height from the conversation: a person at the end is kept at it.
    expect(view).toMatch(/const stay = away && !askAway\.value && atChatEnd\(el\)\s+askAway\.value = away\s+if \(stay\) void nextTick/)
    expect(view).toContain('@scroll.passive="measureAway"')
    expect(template(view)).toMatch(/<div v-if="askAway && openAsk"[^>]*data-chat-permission-away>[\s\S]*asks:<\/span> <span v-if="openAskWords"[^>]*>[^{]*<\/span><template v-else>\{\{ asksPlan\(openAsk\) \? PLAN_ASK : plainWords\(openAsk\.plain\) \}\}<\/template>[\s\S]*label="Show it"[^>]*@click="showQuestion"/)
  })

  it("followsOnlyAtTheEnd: where the person is, is measured as a change arrives, before it is drawn; one reading above the end stays", () => {
    expect(atChatEnd({ scrollHeight: 2000, scrollTop: 1500, clientHeight: 500 })).toBe(true)
    expect(atChatEnd({ scrollHeight: 2000, scrollTop: 1500 - CHAT_END_SLACK + 1, clientHeight: 500 })).toBe(true)
    // An input opened at the end grew below: the same place is no longer the end.
    expect(atChatEnd({ scrollHeight: 2800, scrollTop: 1500, clientHeight: 500 })).toBe(false)
    expect(view).toContain('(paneSize(el) === pane ? atChatEnd(el) : stood)')
    expect(view).toContain("watch([() => conn.transcriptVersion.value, () => props.starting], () => drawing(), { flush: 'pre' })")
    expect(view).not.toContain('atBottom')
    // The browser spec that judges the follow measures the end by the same slack (it cannot import this module).
    expect(readFileSync(new URL('../../e2e/chat-permission.spec.ts', import.meta.url), 'utf8')).toContain(`const CHAT_END_SLACK = ${CHAT_END_SLACK}\n`)
  })

  it("readsTheSendersAnswerFromTheTab: an answer's own words come from the tab's store of answers (useTypedAnswers), as the People chat's do", () => {
    expect(view).toContain('const typedAnswers = useTypedAnswers()')
    expect(view).toContain('const answered = (p: TranscriptEntry) => answerOf(p, typedAnswers.of)')
    expect(view).not.toContain('ownAnswer')
  })

  it("leavesTheOperatorsTileWithoutTheCannotAnswerLine: a tile of the operator's page is answered where it opens; a link's viewer is told", () => {
    // The two viewers of a member's request on a tile: the operator's own page (the run's, the Yard: its connection the operator's), and a link's.
    expect(permissionFoot({ tile: true, readOnly: true, answerer: true })).toBe('elsewhere')
    expect(permissionFoot({ tile: true, readOnly: true, answerer: false })).toBe('operator-only')
    // On a session's page: the operator answers with the buttons; a link's viewer, or a read-only view, is told who answers.
    expect(permissionFoot({ tile: false, readOnly: false, answerer: true })).toBe('buttons')
    expect(permissionFoot({ tile: false, readOnly: false, answerer: false })).toBe('operator-only')
    expect(permissionFoot({ tile: false, readOnly: true, answerer: true })).toBe('operator-only')
    // The fact is the connection's own (its chat welcome's `permissionAnswer`), else the page's word (`operator`, the workbench's token).
    expect(view).toContain('const answerer = computed(() => (chatWelcome.value ? !!conn.welcome.value?.permissionAnswer : props.operator))')
    expect(view).toContain(':answers-elsewhere="answersElsewhere"')
    expect(question).toContain('<p v-else-if="!answersElsewhere" class="text-xs text-muted" data-permission-operator-only>Only the person who runs this server can answer.</p>')
    // The tiles of the workbench's pages carry the word; a link's page draws none of them.
    expect(terminal).toContain('<ChatView v-else-if="chatShown" tile :connection="conn" read-only :operator="operator" class="absolute inset-0 z-10" />')
    expect(tile).toContain(':operator="!!props.operator"')
    expect(wall).toContain(':operator="props.operator"')
  })

  it("signsEveryMessageAsText: each message's line says who wrote it (promptSigner), in the chat and on its tile, interpolated, never markup", () => {
    // A name is text inside a direction isolate of its own; Conductor's word is the app's badge, which no name is drawn as.
    expect(view).toContain('<bdi v-if="promptSigner(p)!.name" data-chat-prompt-name>{{ promptSigner(p)!.name }}</bdi>')
    expect(view).toContain('<UBadge v-if="promptSigner(p)!.label" :label="promptSigner(p)!.label" size="xs" color="neutral" variant="subtle" data-chat-prompt-label />')
    expect(view).toContain('<bdi v-if="promptSigner(p)!.name" class="min-w-0 truncate" data-chat-prompt-name>{{ promptSigner(p)!.name }}</bdi>')
    // The tile's line (its test and its text), the row's (the same two) and the row's picture (the name's tone and initials).
    expect(template(view).match(/promptSigner\(p\)!\.name/g) ?? []).toHaveLength(6)
    expect(view).toContain(':class="avatarTone(promptSigner(p)!.name!)"')
    expect(view).toContain('{{ initials(promptSigner(p)!.name!) }}')
    // The old rule signed a person's line alone; nothing else draws a sender's name.
    expect(view).not.toContain("p.by === 'person'")
    expect(template(view).match(/byName/g) ?? []).toHaveLength(0)
  })

  it('givesAPhonesBodyTheRowsWidth: below sm a row\'s picture sits on its name\'s line and the body starts at the row\'s left', () => {
    const t = template(view)
    // Both rows place their picture over the name's line, which leaves it room, so the body takes the row's whole width.
    // (One more for the agent's row while it starts, drawn alike; the first line's row is the person's own row, OwnLineRow.)
    expect(t.match(/max-sm:absolute max-sm:top-3 max-sm:left-2\.5/g) ?? []).toHaveLength(4)
    expect(template(own).match(/max-sm:absolute max-sm:top-3 max-sm:left-2\.5/g) ?? []).toHaveLength(2)
    expect(template(own)).toMatch(/max-sm:min-h-6 max-sm:pl-8"><bdi/)
    expect(t).toContain('class="relative flex gap-3 rounded-lg bg-elevated/50 px-2.5 py-3" data-chat-prompt')
    expect(t).toContain('class="relative flex gap-3 px-2.5 pt-3" :class="b.key === lastKey ? \'pb-0\' : \'pb-3\'" data-chat-reply>')
    expect(t).toContain('data-chat-prompt-by>')
    expect(t).toMatch(/max-sm:min-h-6 max-sm:pl-8" data-chat-prompt-by>/)
    expect(t).toMatch(/max-sm:min-h-6 max-sm:items-center max-sm:pl-8" data-chat-reply-name>/)
    // The column's sides are 12 px below sm, the conversation's and the foot's alike.
    expect(t).toContain("'overflow-y-auto px-5 pt-3 pb-3 max-sm:px-3'")
    expect(t).toContain('class="px-5 pt-2.5 max-sm:px-3" data-chat-permission-away')
    expect(t).toContain('class="px-5 max-sm:px-3 [&_[data-quick-reply]]:mt-2.5" data-chat-ask')
    // A message no name signs keeps the picture's line all the same.
    expect(t).toContain('<span v-else class="min-h-6 sm:hidden" aria-hidden="true" />')
  })

  it('endsTwelvePixelsUnderTheLastReply: the scroller\'s foot is 12 px and the last block\'s reply row gives up its own; every other reply keeps 12 px under it', () => {
    const t = template(view)
    // The scroller's own foot: 12 px (it was 24, and the last reply's 12 px under it made 36).
    expect(t).toContain("'overflow-y-auto px-5 pt-3 pb-3 max-sm:px-3'")
    expect(t).not.toContain('pb-6')
    // The reply row: 12 px over it always, 12 px under it unless it is the conversation's last.
    expect(t).toMatch(/<article v-if="stepsLine\(b\)[^>]*class="relative flex gap-3 px-2\.5 pt-3" :class="b\.key === lastKey \? 'pb-0' : 'pb-3'" data-chat-reply>/)
    expect(view).toContain('const lastKey = computed(() => blocks.value.at(-1)?.key)')
  })

  it('givesAFingerTheAppsMeasure:Copy reply, Ask again and Open the terminal at least 44 px high under a coarse pointer; so is a block\'s Copy', () => {
    const t = template(view)
    for (const mark of ['data-chat-copy-reply', 'data-chat-ask-again', 'data-chat-open-terminal']) expect(t).toMatch(new RegExp(`pointer-coarse:min-h-11"[^>]*${mark}`))
    expect(words).toMatch(/@media \(pointer: coarse\) \{\s*\.chat-words\.rows :deep\(\.chat-code-copy\) \{\s*min-height: 44px;/)
  })

  it('namesTheAgentWhereverItsPictureIs: every page that hands the chat an agent\'s id hands it the agent\'s name too', () => {
    const pages = ['../components/SessionBoard.vue', '../pages/join/[token].vue', '../pages/yard.vue', '../pages/roundhouse.vue']
    for (const page of pages) {
      const src = readFileSync(new URL(page, import.meta.url), 'utf8')
      const views = src.match(/<TerminalView\b[^>]*?\/?>/g) ?? []
      const withId = views.filter((v) => v.includes(':agent-id='))
      expect(withId.length, page).toBeGreaterThan(0)
      for (const v of withId) expect(v, page).toContain(':agent-name=')
    }
  })

  it("keepsItsCodesColoursForItself: each chat provides its own CodeColours, which go with it", () => {
    expect(view).toContain('provide(CODE_COLOURS, new CodeColours())')
  })

  it("actsOnTheLatestReplyAlone: Copy reply and Ask again under the latest ended turn's reply; Ask again sends as written, on a person's press", () => {
    const t = template(view)
    expect(t).toContain('<div v-if="actionTurn?.key === b.key && (replyText(b) || (controls && askAgainText(b)))" class="-ml-2 flex gap-1" data-chat-reply-actions>')
    expect(t).toContain('data-chat-copy-reply @click="copyText(replyText(b))"')
    // Ask again only where the box is, disabled while its message is on its way.
    expect(t).toMatch(/<UButton v-if="controls && askAgainText\(b\)" label="Ask again"[^>]*:disabled="askingAgain"/)
    expect(view).toContain('const actionTurn = computed(() => replyTurn(blocks.value))')
    // A trusted press alone, and the message goes through the box's own send with no word that it is the person's typing: as written.
    expect(view).toContain("if (!e.isTrusted || askingAgain.value || !controls.value || !text) return")
    expect(view).toContain('await send(text)\n')
    // A tile draws neither.
    const tileSection = t.slice(t.indexOf('<section v-else-if="tile"'), t.indexOf('<section v-else class="flex flex-col"'))
    expect(tileSection).not.toContain('data-chat-reply-actions')
  })

  it("drawsANoticeAsOneLine: every code alike, its words as made; Open the terminal on the newest move's notice, where the page gives one", () => {
    const t = template(view)
    expect(t).toContain('<p v-else-if="b.kind === \'notice\'" class="mb-2 flex items-start gap-2 rounded-md bg-elevated px-2.5 py-2 text-xs text-muted" data-chat-notice :data-notice-code="b.entry.code">')
    expect(t).toContain('<span class="min-w-0 flex-1" data-chat-notice-words>{{ b.entry.words }}</span>')
    expect(t).toMatch(/<UButton v-if="openTerminal && b\.key === moveNotice" label="Open the terminal"[^>]*@click="openTerminal\(\)" \/>/)
    expect(view).toContain("const moveNotice = computed(() => [...blocks.value].reverse().find((b) => b.kind === 'notice' && b.entry.code === 'moved')?.key ?? '')")
    // Handed to the session page's chat alone: never a tile's, never a link's page.
    expect(terminal).toContain(':open-terminal="openTerminal"')
    expect(terminal).toContain('<ChatView v-else-if="chatShown" tile :connection="conn" read-only :operator="operator" class="absolute inset-0 z-10" />')
    const pages = (p: string) => readFileSync(new URL(`../pages/${p}`, import.meta.url), 'utf8')
    for (const p of ['yard.vue', 'roundhouse.vue', 'join/[token].vue']) expect(pages(p), p).not.toContain('open-terminal')
    const sessionView = readFileSync(new URL('./SessionBoard.vue', import.meta.url), 'utf8')
    expect(sessionView).toContain(':open-terminal="terminalSide ? openTerminal : null"')
    // The same press as the switch's Terminal side: its held words or its move, through the page's own handlers.
    expect(sessionView).toContain("const p = sidePress(switched.value, 'terminal')")
    const sw = readFileSync(new URL('./WaySwitch.vue', import.meta.url), 'utf8')
    expect(sw).toContain('const p = sidePress(state.value, way)')
    // The first-time note is drawn in the conversation no more.
    expect(view).not.toMatch(/ChatNote|dismissNote|noteAfter/)
  })
})

describe('a session that opens in Chat: the chat drawn starting (boards 1 and 2)', () => {
  it('is drawn over the attached terminal while the session opens and its terminal is not shown; the terminal stays mounted, inert under it', () => {
    // Carried through the move to the chat where this window knows the session opens in Chat (launched so here, or told so), and drawn
    // before the connection's welcome in that window: no terminal and no connecting card first.
    expect(terminal).toContain("const starting = computed(() => !props.compact && !ended.value && ((conn.opens.value && !conn.opensShown.value) || (pendingLines.opening(pendingKey.value) && (!conn.welcome.value || (conn.way.value === 'protocol' && conn.moving.value)))))")
    expect(terminal).toContain('<div v-else-if="overlay || (connecting && !welcomed && !starting)"')
    expect(terminal).toContain("const chatShown = computed(() => conn.way.value === 'protocol' || starting.value)")
    expect(terminal).toContain('invisible: chatShown }" :inert="chatShown || undefined"')
    expect(terminal).toContain(':starting="starting" :pending="pendingLines" :pending-key="pendingKey"')
    // The full view sends the first line; a tile never does.
    expect(terminal).toMatch(/if \(!props\.compact\)\n\s+usePendingLine\(conn, \{/)
  })
  it('reads no transcript while it starts, and draws the agent starting, through the move that began from there', () => {
    expect(view).toContain('if (props.starting) return []')
    expect(view).toContain('const opening = computed(() => props.starting)')
    // Always the last row: no space of its own under it, so the conversation ends 12 px above the box, as under a last reply.
    expect(template(view)).toContain('<article v-if="opening" class="relative flex gap-3 px-2.5 pt-3" data-chat-starting>')
    expect(template(view)).toContain("<span data-chat-starting-words>Starting {{ agentName || 'the agent' }}…</span>")
  })
  it("draws this window's first line as the person's row, signed with the name its lines are signed with, unconfirmed in the existing words", () => {
    // The row is the person's own row (OwnLineRow), its text whole in the chat.
    expect(template(view)).toContain('<OwnLineRow v-if="firstLine" :text="firstLine.text" :state="firstLine.state" mark="chat-pending" :data-pending-state="firstLine.state" />')
    expect(own).toContain('<article class="relative flex gap-3 rounded-lg bg-elevated/50 px-2.5 py-3" v-bind="marks.row">')
    expect(own).toContain('const you = useIdentity().name')
    // Drawn while its record lasts and until the entry the owner named is among the drawn entries (shownLine): no text, no name.
    expect(view).toContain('const firstLine = computed(() => (props.pending && !props.tile ? shownLine(props.pending, props.pendingKey, entries.value) : undefined))')
    expect(template(own)).toContain(`<span v-if="state === 'uncertain'" class="text-[11px] text-muted" data-chat-prompt-line>{{ UNCONFIRMED_LINE }}</span>`)
  })
  it('a line sent while it starts is the session\'s first, kept to go once the chat is ready; the box keeps the cursor only with no first line', () => {
    const send = view.slice(view.indexOf('async function send('), view.indexOf('async function stop()'))
    expect(send).toContain('if (opening.value) {\n    props.pending?.put(props.pendingKey, text, how?.own === true)\n    return\n  }')
    expect(send.indexOf('if (opening.value)')).toBeLessThan(send.indexOf('conn.submitAcked'))
    expect(view).toContain("|| props.pending?.holds(props.pendingKey)) return")
    // The server's words on a refused first line are the box's.
    expect(view).toContain("said: said || pending?.said(pendingKey) || ''")
  })
})

describe('a held message (issue 1382)', () => {
  it('has Send it now and Take it back on the page\'s own lines, and on every one for the operator, by their own press', () => {
    expect(template(view)).toContain('<div v-if="heldPrompt(p) && mayActHeld(p)"')
    // Its own are known by the entry the owner named for its submit, on this connection alone; the operator, by the welcome's word.
    expect(view).toContain('const mayActHeld = ({ seq, rev }: TranscriptEntry) => controls.value && !conn.noMessage.value && (answerer.value || ownSeqs.value.has(seq)) && notHeld.value.get(seq) !== rev')
    expect(view).toContain('entered: (seq) => (ownSeqs.value = new Set(ownSeqs.value).add(seq)),')
    expect(view).toContain('watch(() => conn.welcome.value, () => (ownSeqs.value = new Set()))')
    expect(template(view)).toMatch(/label="Send it now"[^>]*data-chat-held-send @click="\(e: MouseEvent\) => actHeld\(p, 'send', e\)"/)
    expect(template(view)).toMatch(/label="Take it back"[^>]*data-chat-held-back @click="\(e: MouseEvent\) => actHeld\(p, 'take_back', e\)"/)
    expect(view).toContain('if (!e.isTrusted || actingOn.value.has(seq)) return')
    expect(view).toContain('conn.heldLine(seq, rev, act)')
  })
})

describe("the page's More, a phone's switch", () => {
  const session = readFileSync(new URL('./SessionBoard.vue', import.meta.url), 'utf8')
  it("presses a side as the switch does: the selected Terminal of a session that opens in Chat ends the opening", () => {
    expect(session).toContain('onSelect: () => pressSide(w),')
    expect(session).toMatch(/function pressSide\(side: SessionWay\) \{\n\s+const p = sidePress\(switched\.value, side\)/)
    expect(session).not.toContain('onSelect: () => w !== switched.value.selected && void moveTo(w),')
  })
})

describe('a session that ends while it opens', () => {
  const session = readFileSync(new URL('./SessionBoard.vue', import.meta.url), 'utf8')
  it('is not starting and opens nothing: the terminal is drawn, and no line says a move to come', () => {
    expect(terminal).toContain("const starting = computed(() => !props.compact && !ended.value && ")
    expect(terminal).toContain(":data-opening=\"starting ? 'starting' : conn.opens.value && !ended ? 'shown' : undefined\"")
    expect(terminal).toContain('ended: () => ended.value,')
    expect(session).toContain('opens: !ended.value && (unref(conn.value?.opens) ?? false),')
  })
})
