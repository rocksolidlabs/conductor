import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import { markHidden, markWhole } from '../utils/hiddenMarks'
import { messageBytes, plainOfTool, plainWords, SESSION_GRANT, SKILL_GRANT } from '../utils/permissionInput'
import { MAX_PERMISSION_MESSAGE, permissionAnswerValid } from '../utils/protocol'
import { permissionEnd } from '../utils/transcript'

// A chat's permission question (docs/plans/chat-or-terminal.md, designs 7 and 11). The app's vitest mounts no component: the rules
// are the functions PermissionQuestion.vue draws from (utils/cardTree.ts, its own test; utils/permissionInput.ts), and its source is
// checked for the bindings that draw them; what a browser shows is chat-permission.spec.ts's and chat-card-text.spec.ts's.

const src = readFileSync(new URL('./PermissionQuestion.vue', import.meta.url), 'utf8')
/** The card's leaves and boxes (utils/cardNodes.ts). */
const nodesSrc = readFileSync(new URL('../utils/cardNodes.ts', import.meta.url), 'utf8')
/** The stretch of the template that holds the card's text. */
const stretch = src.slice(src.indexOf('<div class="contents" data-card-text>'), src.indexOf('data-permission-input-end />'))

describe('the permission question', () => {
  it('plainWordsByTool: the page\'s own words for a question whose head did not come: a shell tool "Run a command?", an edit "Change a file?", a read "Read a file?", any other "Use a tool?"', () => {
    expect(plainWords(plainOfTool('Bash'))).toBe('Run a command?')
    expect(plainWords(plainOfTool('Edit'))).toBe('Change a file?')
    expect(plainWords(plainOfTool('Write'))).toBe('Change a file?')
    expect(plainWords(plainOfTool('Read'))).toBe('Read a file?')
    expect(plainWords(plainOfTool('mcp__github__create_issue'))).toBe('Use a tool?')
    expect(plainWords(undefined)).toBe('Use a tool?')
    // Drawn outside the card's stretch, only where the entry carries no head and the card is not read yet.
    expect(src).toContain('<div v-if="!headShown && entry.cardSha256"')
    expect(src).toContain("{{ serverKind ? 'A tool server asks' : plainWords(entry.plain) }}")
    expect(src.indexOf('plainWords(entry.plain)')).toBeLessThan(src.indexOf('<div class="contents" data-card-text>'))
  })

  it("drawsTheSessionsText: the card's stretch holds the session's leaves and boxes alone: the head, the line, \"It says:\" and the whole input, every text of it a piece", () => {
    // No interpolation in the stretch: every word in it is a leaf's.
    expect(stretch).not.toMatch(/\{\{/)
    expect(stretch).toMatch(/<CardLeafView v-if="serverLeaf" :leaf="serverLeaf" tag="h3"[^>]*data-permission-words data-permission-server \/>/)
    expect(stretch).toMatch(/<CardLeafView v-if="askLeaf" :leaf="askLeaf" tag="h3"[^>]*data-permission-words \/>/)
    expect(stretch).toMatch(/<CardLeafView v-if="toolLeaf" :leaf="toolLeaf" tag="code" class="[^"]*\[overflow-wrap:anywhere\][^"]*" data-mono="id" data-permission-tool \/>/)
    expect(stretch).toMatch(/<CardLeafView :leaf="lineLeaf"[^>]*data-permission-line-text \/>/)
    expect(stretch).toMatch(/<CardLeafView v-if="claimsLeaf && drawn" :leaf="claimsLeaf" tag="p"[^>]*data-permission-claims \/>/)
    expect(stretch).toContain('<CardWhole v-if="drawn && whole" :whole="whole" :short="short" />')
    // Drawn from the card once it is read, from the entry's head until then.
    expect(src).toContain('const top = computed<CardNode[]>(() => card.value?.nodes ?? entryHead.value?.leaves ?? [])')
    // Each leaf one element marked with its kind; a line break its own element; the line's end mark generated content.
    expect(nodesSrc).toContain("return h(tag, { ...props, 'data-card-leaf': leaf.leaf }, atoms(leaf.atoms))")
    expect(nodesSrc).toContain("return h('br', { 'data-card-br': '' })")
    expect(nodesSrc).toContain(`return h('span', { class: "select-none text-muted before:content-['↵']", 'data-line-end': '', 'aria-hidden': 'true' })`)
    // The boxes the card has always drawn, with their marks.
    for (const mark of ['data-permission-whole', 'data-permission-row', 'data-permission-cwd', 'data-permission-nested', 'data-permission-object', 'data-permission-member', 'data-permission-array', 'data-permission-item', 'data-permission-place', 'data-permission-json', 'data-permission-text']) {
      expect(nodesSrc).toContain(`'${mark}'`)
    }
  })

  it('allowWaitsForTheWholeCard: Allow once is offered only for the card read under this welcome and judged the entry\'s, drawn whole, its first row and its end seen', () => {
    expect(src).toContain('const drawn = computed(() => !!whole.value && (closedServer.value ? opened.value : short.value || opened.value))')
    expect(src).toContain('const wholeDrawn = computed(() => drawn.value && startSeen.value && endSeen.value)')
    expect(src).toContain('const allowable = computed(() => open.value && props.canAnswer && !!props.entry.tool && cardMatches.value && fresh.value && wholeDrawn.value && !sending.value)')
    expect(src).toMatch(/:disabled="!allowable"[^>]*data-permission-allow/)
    // The card's digest, its input digest and the head its header names, each the entry's now.
    expect(src).toContain('if (!c || c.sha256 !== e.cardSha256 || c.inputSha256 !== e.inputSha256) return false')
    expect(src).toContain('return e.head === undefined || (!!entryHead.value && headJSON(e.head) === c.headJSON)')
    // Read under this welcome: a new one reads it again; a completion for an older read is dropped.
    expect(src).toContain('const fresh = computed(() => !!cardAt.value && sameAt(cardAt.value, now()))')
    expect(src).toMatch(/watch\(\s*\(\) => props\.epoch,\s*\(\) => \{\s*if \(open\.value\) void load\(\)/)
    expect(src).toContain('if (!reads.takes(ticket, at, now())) return')
    // A short input has no line to open: it is drawn at once.
    expect(src).toContain('v-if="!short && lineLeaf"')
  })

  it('answersNameBothDigests: a grant names the input digest the card names and the card digest computed here; a deny names the card where the page holds the entry\'s', () => {
    expect(src).toContain('const shown = cardMatches.value ? card.value : null')
    expect(src).toContain('if (grants && (!allowable.value || !shown)) return')
    expect(src).toContain("sha256: shown ? shown.inputSha256 : (props.entry.inputSha256 ?? ''),")
    expect(src).toContain('...(shown ? { cardSha256: shown.sha256 } : {}),')
  })

  it('asksASkillByName: a skill says once what an Allow grants, Allow once and Deny alone', () => {
    expect(plainWords(plainOfTool('Skill'))).toBe('Run a skill?')
    expect(SKILL_GRANT).toBe('A skill can run the tools its own file allows without asking again.')
    expect(src).toMatch(/<p v-if="entry\.plain === 'skill' && open"[^>]*data-permission-skill-grant>\{\{ SKILL_GRANT \}\}<\/p>/)
    // Allow once and Deny; a third only where the request offers an answer for the session (a file change's), never "always".
    expect(src.match(/<UButton /g)).toHaveLength(3)
    expect(src).toMatch(/<div v-if="offersSession"[^>]*data-permission-session-row>\s*<UButton label="Allow for this chat"/)
    expect(src).not.toMatch(/allow_always/)
  })

  it("waitsVisibly: while Allow once waits it has a disabled control's neutral look, and one line says what it waits for", () => {
    expect(src).toMatch(/<UButton :label="serverKind \? 'Allow' : 'Allow once'" size="sm" :color="allowable \? 'warning' : 'neutral'" :variant="allowable \? 'solid' : 'outline'" :disabled="!allowable"/)
    expect(src).toContain("if (!drawn.value) return 'Open the call above and read it whole to allow it.'")
    expect(src).toContain("if (!startSeen.value || !endSeen.value) return serverKind.value ? 'Read the request from its start to its end to allow it.' : 'Read the call from its start to its end to allow it.'")
    expect(src).toMatch(/<p v-if="waiting"[^>]*data-permission-waiting-line>\{\{ waiting \}\}<\/p>/)
  })

  it("aPathIsNeverCut: a file's path in the line wraps whole; a command's line is one line until opened", () => {
    expect(src).toContain("const pathLine = computed(() => props.entry.plain === 'file' || props.entry.plain === 'read')")
    expect(src).toContain(":class=\"pathLine ? 'break-all whitespace-break-spaces [overflow-wrap:anywhere]' : 'truncate whitespace-pre'\"")
  })

  it('noButtonsForALink: anyone but the operator sees the question and who answers it, never a button', () => {
    expect(src).toMatch(/<template v-if="canAnswer">[\s\S]*data-permission-allow[\s\S]*data-permission-deny[\s\S]*<\/template>[\s\S]*?<p v-else-if="!answersElsewhere"[^>]*data-permission-operator-only>Only the person who runs this server can answer\.<\/p>/)
    const view = readFileSync(new URL('./ChatView.vue', import.meta.url), 'utf8')
    expect(view).toContain('const answerer = computed(() => (chatWelcome.value ? !!conn.welcome.value?.permissionAnswer : props.operator))')
    expect(view).toContain('const foot = computed(() => permissionFoot({ tile: props.tile, readOnly: props.readOnly, answerer: answerer.value }))')
    expect(view).toContain(':can-answer="canAnswer"')
    // The card is read strictly, over the connection's reads.
    expect(view).toContain('const cardOf = (seq: number) => readCard(get, seq)')
    expect(view).toContain(':read-card="cardOf"')
  })

  it("saysWhatCannotBeShown: hidden characters are said in one line; a request with no card, or a card that is not the entry's, says it cannot be shown exactly, and nothing of the card read is drawn", () => {
    expect(src).toContain("'This call holds characters that are not shown as typed.'")
    expect(src).toContain("'This request holds characters that are not shown as typed.'")
    expect(src).toContain("'Conductor cannot show this request exactly.' : 'Conductor cannot show this call exactly.'")
    expect(src).toContain('const inexact = computed(() => !props.entry.cardSha256 || refused.value || (!!card.value && !cardMatches.value))')
    expect(src).toMatch(/<p v-else-if="inexact && open"[^>]*data-permission-inexact>\{\{ inexactWords \}\}<\/p>/)
    expect(src).toMatch(/const got = parseCard\(bytes, props\.entry\)\s*if \(!got\) \{\s*card\.value = null/)
    // An answered question reads its card only when opened; the "cannot show" line belongs to an open question, or an opened one.
    expect(src).toContain('if (isOpen && !card.value) void load()')
    expect(src).toMatch(/<p v-if="readError && \(open \|\| opened\)"/)
  })

  it("endInViewBeforeAllow: the opened input has no scroll of its own, the buttons follow its end, and Allow once waits for that end to have been seen", () => {
    expect(nodesSrc).not.toMatch(/max-h|overflow-(auto|scroll|y)/)
    expect(src.indexOf('data-permission-input-start')).toBeLessThan(src.indexOf('<CardWhole'))
    expect(src.indexOf('<CardWhole')).toBeLessThan(src.indexOf('data-permission-input-end'))
    expect(src.indexOf('data-permission-input-end')).toBeLessThan(src.indexOf('data-permission-allow'))
    expect(src).toContain('observer = new IntersectionObserver((seen) => {')
    expect(src).toContain('if (s.target === start) startSeen.value = true')
    expect(src).toContain('if (s.target === end) endSeen.value = true')
    // Seen again after every open or close, and after another card: the end it saw before is not the end drawn now.
    expect(src).toContain("watch([opened, card, inputStart, inputEnd], () => void nextTick(watchEnd), { flush: 'post' })")
    expect(src).toMatch(/function watchEnd\(\) \{\s*startSeen\.value = false\s*endSeen\.value = false/)
    // The same card read again keeps what was seen of it.
    expect(src).toContain('if (card.value?.sha256 !== got.sha256) card.value = got')
  })

  it('denyMessageCountsBytes: the message is bounded in bytes as the wire bounds it, whatever its script, and said so plainly', () => {
    const cjk = String.fromCodePoint(0x65e5).repeat(200)
    expect(cjk.length).toBe(200)
    expect(messageBytes(cjk)).toBe(600)
    expect(permissionAnswerValid({ question: 'q1', call: 'c', sha256: '0'.repeat(64), choice: 'deny', message: cjk })).toBe(false)
    const fits = String.fromCodePoint(0x65e5).repeat(166)
    expect(messageBytes(fits)).toBeLessThanOrEqual(MAX_PERMISSION_MESSAGE)
    expect(permissionAnswerValid({ question: 'q1', call: 'c', sha256: '0'.repeat(64), choice: 'deny', message: fits })).toBe(true)
    expect(src).toContain('const tooLong = computed(() => messageBytes(message.value.trim()) > MAX_PERMISSION_MESSAGE)')
    expect(src).not.toContain(':maxlength=')
    expect(src).toMatch(/<p v-if="asksMessage && tooLong"[^>]*>The message to the agent is too long: it takes at most 500 bytes\.<\/p>/)
    expect(src).toMatch(/:disabled="sending \|\| \(asksMessage && tooLong\)" data-permission-deny/)
    expect(src).toContain("invalid: 'The message to the agent is too long.'")
    expect(src).not.toContain('(e as Error).message')
  })

  it('wrapsAnywhere: the tool, a field\'s name and its value wrap anywhere, so no run of no-break spaces spills past the chat\'s edge', () => {
    expect(nodesSrc).toContain("const WRAPS = 'break-all whitespace-break-spaces [overflow-wrap:anywhere]'")
    expect(nodesSrc).toContain("leafNode(first, 'dt', { class: `${WRAPS} text-muted` })")
    expect(nodesSrc).toContain("leafNode(value, 'dd', { class: WRAPS })")
    expect(nodesSrc).toContain("leafNode(second, 'dd', { class: WRAPS })")
  })

  it('saysTheReasonGoesWithADeny: the field for the agent names a deny, the old words gone', () => {
    expect(src).toContain('placeholder="Why you deny, for the agent (optional)"')
    expect(src).not.toContain('Why, for the agent')
  })
})

describe('what a line draws of a captured string', () => {
  // The fixture internal/session's TestTheSessionDrawsTextAsTheCardDoes reads too: the tool step's row draws a captured string in
  // one line as MarkedText.vue draws hiddenMarks.ts's pieces.
  const fixture = JSON.parse(readFileSync(new URL('../utils/hiddenMarks.drawn.json', import.meta.url), 'utf8')) as Array<{ in: string; whole: string; hidden: string; line: string }>
  const marked = readFileSync(new URL('./MarkedText.vue', import.meta.url), 'utf8')
  /** Pieces as MarkedText draws them and a copy takes them: a line's end mark cannot be selected; a break kept, or "⏎ " in one line. */
  const copied = (pieces: ReturnType<typeof markWhole>['pieces'], breaks: boolean) =>
    pieces.map((p) => ('text' in p ? p.text : 'mark' in p ? p.mark : 'br' in p ? (breaks ? '\n' : '⏎ ') : 'eol' in p ? '' : '·'.repeat(p.spaces))).join('')

  it('drawsTheFixtureAsTheSessionKeepsIt: every input of the shared fixture is drawn as a value, as a name and in one line as the fixture says', () => {
    expect(fixture.length).toBeGreaterThan(20)
    for (const c of fixture) {
      expect(copied(markWhole(c.in).pieces, true), JSON.stringify(c.in)).toBe(c.whole)
      expect(copied(markHidden(c.in).pieces, true), JSON.stringify(c.in)).toBe(c.hidden)
      expect(copied(markHidden(c.in).pieces, false), JSON.stringify(c.in)).toBe(c.line)
    }
    const kinds = new Set(fixture.flatMap((c) => markWhole(c.in).pieces.map((p) => Object.keys(p)[0])))
    expect([...kinds].sort()).toEqual(['br', 'eol', 'mark', 'spaces', 'text'])
    expect(marked).toContain(`<span v-else-if="'br' in p" class="text-muted" data-line-break>⏎ </span`)
    expect(marked).toContain(`<span v-else-if="'eol' in p" class="select-none text-muted" data-line-end>↵</span`)
    expect(marked).toContain(`data-trailing-spaces>{{ '·'.repeat(p.spaces) }}</span`)
  })
})

describe("a request a tool server passes on, and an answer for the session", () => {
  it('saysWhoTheProgramRegisteredAndMarksTheRestAsClaims: its head is the session\'s server leaf; "It says:" only above the rows it marks; its end lines', () => {
    expect(plainWords('server')).toBe("Allow a tool server's request?")
    expect(src).toContain("const serverKind = computed(() => props.entry.permissionKind === 'server')")
    expect(src).toContain("const serverNamed = computed(() => !!serverLeaf.value?.atoms.some((a) => a.t === 'code'))")
    expect(nodesSrc).toContain("return h('code', { class: 'break-all [overflow-wrap:anywhere] font-mono font-medium' }, atoms(a.atoms))")
    expect(src).toMatch(/<UInput v-if="asksMessage"/)
    expect(permissionEnd({ state: 'allowed', byName: 'Nate', permissionKind: 'server' })).toBe('Allowed by Nate.')
    expect(permissionEnd({ state: 'denied', byName: 'Nate', permissionKind: 'server' })).toBe('Denied by Nate.')
    expect(permissionEnd({ state: 'withdrawn', why: 'The turn ended before this request was answered.', permissionKind: 'server' })).toBe('The turn ended before this request was answered.')
  })

  it('anAnsweredRequestOpensWhatWasShown: once answered, its head is the fold that reads its card and draws the tool, the message and the arguments under "It says:"; one with no name or no card has no fold', () => {
    expect(src).toContain('const closedServer = computed(() => serverKind.value && !open.value)')
    expect(src).toContain('const foldHead = computed(() => closedServer.value && serverNamed.value && !!props.entry.cardSha256)')
    expect(src).toMatch(
      /<component\s+:is="foldHead \? 'button' : 'div'"\s+v-if="headShown"\s+:type="foldHead \? 'button' : undefined"[^>]*:aria-expanded="foldHead \? opened : undefined"\s+:data-permission-claims-opens="foldHead \|\| undefined"\s+@click="foldHead && toggleClaims\(\)"\s*>\s*<span v-if="open"[^>]*\/>\s*<UIcon v-if="foldHead" :name="opened \? 'i-lucide-chevron-down' : 'i-lucide-chevron-right'"/,
    )
    expect(src).toMatch(/async function toggleClaims\(\) \{\s*if \(!card\.value\) await load\(\)\s*opened\.value = !opened\.value\s*\}/)
  })

  it('saysWhatADenyDoes: a deny that also stops the turn says so on its button; where a deny carries no message the field is not drawn, and nothing typed is sent', () => {
    expect(src).toContain("const denyStops = computed(() => !serverKind.value && props.entry.denyStopsTurn === true)")
    expect(src).toContain("const asksMessage = computed(() => !serverKind.value && props.entry.denyNoMessage !== true)")
    expect(src.match(/<UInput /g)).toHaveLength(1)
    expect(src).toMatch(/<UInput v-if="asksMessage" v-model="message"[^>]*data-permission-message \/>/)
    expect(src).toMatch(/<p v-if="asksMessage && tooLong"[^>]*data-permission-message-long>/)
    expect(src).toContain(":disabled=\"sending || (asksMessage && tooLong)\"")
    expect(src).toContain("const words = asksMessage.value ? message.value.trim() : ''")
    expect(src).toContain("...(choice === 'deny' && words ? { message: words } : {}),")
    expect(src).toContain(":label=\"denyStops ? 'Deny and stop turn' : 'Deny'\"")
  })

  it('heldToAllowsChecks: Allow for this chat is drawn only where the request offers it, and is offered exactly when Allow once is', () => {
    expect(src).toContain("const offersSession = computed(() => !!props.entry.offersSession && (props.entry.choices ?? []).includes('allow_session'))")
    expect(src).toMatch(/<UButton label="Allow for this chat" size="sm" color="neutral" variant="outline" :disabled="!allowable"[^>]*data-permission-allow-session @click="send\('allow_session'\)"/)
    expect(src).toMatch(/<div class="flex flex-wrap items-center gap-2" data-permission-buttons>\s*<!--[^]*?-->\s*<UButton [^>]*data-permission-allow @click="send\('allow_once'\)" \/>\s*<UButton :label="denyStops \? 'Deny and stop turn' : 'Deny'"[^>]*data-permission-deny[^>]*\/>\s*<\/div>\s*<!--[^]*?-->\s*<div v-if="offersSession"[^>]*data-permission-session-row>\s*<UButton label="Allow for this chat"/)
    expect(src).toContain("if (choice === 'allow_session' && !offersSession.value) return")
    expect(SESSION_GRANT).toBe('Allows any later change to these files, in this chat only.')
    expect(src).toMatch(/data-permission-allow-session @click="send\('allow_session'\)" \/>\s*<p class="[^"]*basis-60[^"]*" data-permission-session-grant>\{\{ SESSION_GRANT \}\}<\/p>/)
    expect(permissionAnswerValid({ question: 'q1', call: 'c', sha256: '0'.repeat(64), choice: 'allow_session' })).toBe(true)
    expect(permissionEnd({ state: 'allowedSession', byName: 'Nate' })).toBe('Allowed for this chat by Nate.')
    expect(permissionEnd({ state: 'somethingNew' })).toBe('')
  })
})
