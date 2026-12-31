import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join } from 'node:path'
import { describe, expect, it } from 'vitest'

// The box to write in, a chat's agent's (docs/plans/chat-or-terminal.md, design 11; UX3 R4). The app's vitest mounts no component:
// its source is checked for the bindings that draw the box; what a page shows is chat-box.spec.ts's and chat-view.spec.ts's.

const src = readFileSync(new URL('./ChatComposer.vue', import.meta.url), 'utf8')
const view = readFileSync(new URL('./ChatView.vue', import.meta.url), 'utf8')
const agentForm = src.slice(src.indexOf('<form v-if="agent"'), src.indexOf('<form v-else'))

describe("the agent's box", () => {
  it('draws no standing line: what the session does with a command is said only while the line begins with /', () => {
    // Where the server lets this box send a line to expand, the line is no plain text and says nothing (UX3 R10).
    expect(src).toContain("const slash = computed(() => !!props.agent && !props.agent.expand && draft.value.trimStart().startsWith('/'))")
    expect(agentForm).toMatch(/<p v-if="slash && agent\.verbatim === true"[^>]*data-chat-help="verbatim">Sent as plain text\. To run a command, switch to Terminal\.<\/p>/)
    expect(agentForm).toMatch(/<p v-else-if="slash && agent\.verbatim === false"[^>]*data-chat-help="commands">Messages starting with <code[^>]*>\/<\/code> may run as the agent's commands\.<\/p>/)
    expect(src.match(/data-chat-help=/g)).toHaveLength(3)
    // Where the box may expand, a / line that is not the person's own goes as plain text, and says so (UX3 R10).
    expect(agentForm).toMatch(/<p v-else-if="plainSlash"[^>]*data-chat-help="plain">Sent as plain text\. Type it yourself to run it as a command\.<\/p>/)
    // The old standing lines are gone; the keys are the line under the box, each a chip, and Send has no tooltip that says them again.
    expect(src).not.toContain('are not expanded here')
    expect(agentForm).not.toContain('Enter sends · Shift+Enter')
    expect(agentForm).toContain('<span v-if="!isPhone" class="flex items-center gap-1" data-chat-key="enter"><UKbd size="sm" variant="soft" color="neutral" class="normal-case">Enter</UKbd> sends · <UKbd size="sm" variant="soft" color="neutral" class="normal-case">Shift Enter</UKbd> new line</span>')
    expect(agentForm).toContain('<span v-if="files" class="flex items-center gap-1" data-chat-key="file"><UKbd size="sm" variant="soft" color="neutral" class="normal-case">@</UKbd> a file</span>')
    expect(agentForm).toContain('<span v-if="offersCommands" class="flex items-center gap-1" data-chat-key="command"><UKbd size="sm" variant="soft" color="neutral" class="normal-case">/</UKbd> a command</span>')
    expect(src).toContain('const offersCommands = computed(() => !!props.agent?.expand && !!props.commands)')
    // The people's chat keeps its own keys line.
    expect(src.slice(src.indexOf('<form v-else'))).toContain('<span v-if="!phone">Enter sends · Shift+Enter new line</span>')
    // The chat gives the box the session's verbatim: its own welcome's, else the page's word from the listing.
    expect(view).toContain("const verbatim = computed<boolean | undefined>(() => (chatWelcome.value ? !!conn.welcome.value?.verbatim : props.verbatim))")
    expect(view).toContain(':agent="{ verbatim, running,')
  })

  it("is one framed box: the field, then Stop turn with its word while a turn runs, then Send at its foot; the placeholder names the agent", () => {
    const row = agentForm.slice(agentForm.indexOf('data-chat-box-frame>'))
    // Its frame draws the app's focus ring while the field (or a button in it) holds the keyboard.
    expect(agentForm).toContain('<div class="flex items-end gap-2 rounded-lg bg-elevated py-2 pr-2 pl-3 ring ring-inset ring-accented focus-within:ring-2 focus-within:ring-primary" :class="stopShown && \'max-sm:flex-wrap max-sm:justify-end\'" data-chat-box-frame>')
    // One row to start, six at most, as it grows.
    expect(row).toMatch(/<UTextarea[^>]*:rows="1"\s+autoresize\s+:maxrows="6"/)
    expect(row).not.toContain(':rows="2"')
    const field = row.indexOf('<UTextarea')
    const stop = row.indexOf('data-chat-stop')
    const send = row.indexOf('data-chat-send')
    expect(field).toBeGreaterThan(-1)
    expect(stop).toBeGreaterThan(field)
    expect(send).toBeGreaterThan(stop)
    expect(row).toMatch(/<UTooltip v-if="stopShown" :text="`Stops what \$\{who\} is doing now\. The conversation stays\.`">\s*<UButton label="Stop turn" icon="i-lucide-square" color="neutral" variant="outline"/)
    expect(src).not.toContain('Stop this turn')
    // Where the line of keys is drawn the placeholder names the agent alone; the longer one is for a box that may expand without it.
    expect(src).toContain('if (!a?.reply) return props.agent?.expand && !keysShown.value ? `Message ${who.value} · @ for a file, / for a command` : `Message ${who.value}`')
    expect(src).toContain('const keysShown = computed(() => !!props.agent && !props.agent.noMessage && (!!props.files || offersCommands.value || !isPhone.value))')
    expect(agentForm).toContain('<div v-if="keysShown"')
    expect(view).not.toContain('Write to the agent')
  })

  it("keepsAPhonesSendBesideTheFieldUntilStopShows: below sm the field and Send share a line while nothing runs; only with Stop turn drawn do the field take the frame's width and the buttons wrap under it", () => {
    const row = agentForm.slice(agentForm.indexOf('data-chat-box-frame>'))
    // What decides both: Stop turn drawn, the very condition its tooltip is drawn by.
    expect(src).toContain('const stopShown = computed(() => !!props.agent?.running && !!props.agent?.canStop)')
    expect(row).toContain('<UTooltip v-if="stopShown"')
    // The frame wraps, and the field takes a line of its own, only while Stop turn is drawn; otherwise neither class is given.
    expect(agentForm).toContain(':class="stopShown && \'max-sm:flex-wrap max-sm:justify-end\'" data-chat-box-frame>')
    expect(row).toMatch(/<UTextarea[^>]*class="min-w-0 flex-1"\s+:class="stopShown && 'max-sm:basis-full'"/)
    // No class that wraps or widens is given unconditionally.
    expect(agentForm.match(/max-sm:flex-wrap/g) ?? []).toHaveLength(1)
    expect(agentForm.match(/max-sm:basis-full/g) ?? []).toHaveLength(1)
    expect(agentForm).not.toMatch(/(?<!:)class="[^"]*max-sm:(flex-wrap|basis-full)/)
  })

  it("saysWhoCanMessageBeforeTheyType:where the server says this connection's lines cannot reach the chat, no field and no Send, the sentence in their place; Stop turn and the owner's words stay", () => {
    const row = agentForm.slice(agentForm.indexOf('data-chat-box-frame>'), agentForm.indexOf('</div>'))
    expect(row).toMatch(/<p v-if="agent\.noMessage" class="[^"]*" data-chat-no-message>\{\{ OPERATOR_ONLY_LINE \}\}<\/p>\s*<UTextarea\s+v-else\s/)
    expect(row).toMatch(/<UButton v-if="!agent\.noMessage" type="submit"[^>]*data-chat-send \/>/)
    // No line of keys for a box with no field.
    expect(src).toContain('!props.agent.noMessage && (')
    // Stop turn is drawn as it is for every viewer that may stop the turn.
    expect(row).toContain('<UTooltip v-if="stopShown"')
    // What speaks of the line in the box goes with the box; the owner's words stay.
    expect(agentForm).toMatch(/<template v-if="!agent\.noMessage">\s*<p v-if="slash && agent\.verbatim === true"[\s\S]*data-chat-box-note>[^\n]*\n\s*<\/template>\s*<p v-if="agent\.said"/)
    expect(agentForm).toContain('<p v-if="waitingBack && !agent.noMessage"')
    expect(agentForm).toContain('<span v-if="counter && !agent.noMessage"')
    // Nothing goes from a box that is not drawn; the chat hands the box the connection's word.
    expect(src).toContain('if (props.disabled || props.agent?.noMessage || empty.value || tooLong.value) return')
    expect(view).toContain('noMessage: conn.noMessage.value, holdsOne: !!pending?.holds(pendingKey) }"')
  })

  it('Escape leaves the field, so that the page\'s keys work again', () => {
    expect(src).toMatch(/\} else if \(e\.key === 'Escape' && props\.agent\) \{[^}]*?;\(e\.target as HTMLElement \| null\)\?\.blur\(\)/)
  })

  it('keeps its line by session in the app\'s store, and takes the cursor only when nothing else holds it', () => {
    expect(src).toContain('const lines: RowDrafts = props.agent?.draftKey ? useBoxDrafts() : (viewLines?.drafts ?? (reactive(new RowDrafts()) as RowDrafts))')
    // Without a session's key, a link's page: its terminal view's own lines, where the view hands back a session's first line.
    expect(src).toContain('const viewLines = props.agent && !props.agent.draftKey ? inject(BOX_LINES, null) : null')
    expect(view).toContain('name: agentName, draftKey, asked: boxAsked, expand: canExpand, folder: conn.welcome.value?.cwd, noMessage: conn.noMessage.value, holdsOne: !!pending?.holds(pendingKey) }"')
    expect(view).toMatch(/function takeCursor\(\) \{\s*if \(!controls\.value \|\| keysAnswer\.value/)
    expect(view).toContain('const keysAnswer = computed(() => !!boxAsked.value && (boxAsked.value.choices || !boxAsked.value.reply))')
    expect(view).toContain('if (!el || el === document.body) composer.value?.focus()')
  })

  it('answers the question the page shows: a line begun as it shows is bound to it and goes as its answer, Send reading Answer', () => {
    // Bound as the sidebar's rows bind theirs (RowDrafts.edit, bindDraft): to the question shown at the line's first character.
    expect(src).toContain('const now = asking()')
    expect(src).toMatch(/if \(!a\?\.reply\) return undefined\s*const id = a\.id \?\? ASKED/)
    expect(src).toContain("const answering = computed(() => !!props.agent && lines.get(lineKey.value)?.question !== undefined)")
    expect(src).toContain('if (answering.value) return answer()')
    // The answer leaves the box as it goes; a refused one comes back bound as it was (RowDrafts.settle).
    expect(src).toMatch(/emit\('answer', raw\.trim\(\), bound === ASKED \? undefined : bound, \(outcome\) => \{[\s\S]*?lines\.settle\(key, raw, outcome\)/)
    expect(agentForm).toContain(`:label="!answering ? 'Send' : agent.asked?.plan ? 'Send back' : 'Answer'"`)
    // The placeholder says what the box does now.
    expect(src).toContain("return a.choices ? 'Pick an answer above, or type your own' : `Answer ${who.value}…`")
    // The chat hands the answer to its page, which answers through answerQuestion, save a plan's, which it sends itself; the card in Chat draws no field of its own.
    expect(view).toContain('@answer="boxAnswer"')
    expect(view).toContain("if (!plan) return emit('reply', text, question, taken)")
    const page = readFileSync(new URL('./SessionBoard.vue', import.meta.url), 'utf8') // the session's whole view (UX3 R72)
    expect(page).toMatch(/:asked="chatAsked"\s*@reply="reply"/)
    expect(page).toContain('answers pastes :field="false"')
    const bar = readFileSync(new URL('./QuickReplyBar.vue', import.meta.url), 'utf8')
    expect(bar).toContain('<form v-else-if="field"')
  })

  it("bounds the agent's message by the submit's bound", () => {
    expect(src).toContain('const tooLong = computed(() => (props.agent ? bytes.value > MAX_SUBMIT : chatTooLong(bytes.value)))')
  })
  it("listsFilesForAnAtWord (UX3 R6): the agent's box alone, where the connection may read files; a pick writes the path as text", () => {
    // The agent's box draws the list; the people's chat has none.
    expect(agentForm).toContain('<ChatBoxMenu v-if="menuOpen"')
    expect(src.slice(src.indexOf('<form v-else'))).not.toContain('ChatBoxMenu')
    // Only where this box may expand a line: a picked file there is attached; elsewhere no list reads like it would be (UX3 R10).
    expect(view).toContain(':files="canExpand && conn.fileView.value ? files : undefined"')
    // The box's keys are boxKey's (chatBoxMenu.test.ts proves them): the box acts on its answer alone.
    expect(src).toContain('const act = boxKey(')
    expect(src).toContain('{ key: e.key, shift: e.shiftKey, repeat: e.repeat, trusted: e.isTrusted, composing: e.isComposing, phone: props.phone }')
    expect(src).toMatch(/\} else if \(act === 'complete'\) \{\s*e\.preventDefault\(\)\s*pick\(active\.value, true\)/)
    expect(src).toMatch(/\} else if \(act === 'send'\) \{\s*e\.preventDefault\(\)\s*send\(scope\.value\)/)
    expect(src.match(/send\(scope\.value\)/g)).toHaveLength(1)
    // Closed with Escape, it opens again for the next @ word, even one typed the same.
    expect(src).toMatch(/if \(!m\) \{[\s\S]*?dismissed\.value = ''/)
    // One read on its way at a time, and a late answer dropped.
    expect(src).toContain('if (n !== asked || mention.value?.words !== words) return')
    expect(src).toMatch(/if \(inFlight\) \{\s*pending = words\s*return/)
    // A pick: only a row that may be picked, the @ word replaced by the path and a space.
    expect(src).toContain('if ((!c && !m) || !row?.pickable) return')
    expect(src).toContain('const put = c ? pickCommand(draft.value, c, row.value) : pickMention(draft.value, m!, row.value)')
  })
  it("marksForExpandOnlyThePersonsOwnLine (UX3 R10): the box keeps by utils/boxLine.ts, whose tests prove the rules", () => {
    // The box hands every input to markInput with the text it left, and asks expandsLine at a send: the rules are boxLine.test.ts's.
    expect(src).toMatch(/function onInput\(e: Event\) \{\s*markInput\(own, lineKey\.value, e as InputEvent, \(e\.target as HTMLTextAreaElement \| null\)\?\.value \?\? ''\)/)
    expect(src).toContain('const mine = expandsLine(true, own, key, draft.value)')
    expect(src).toContain('afterPick(own, lineKey.value, put.text, { trusted, wasMine })')
    expect(src).toContain('const mention = computed<Mention | null>(() => (props.agent && props.files && listsOn.value ? mentionAt(draft.value, caret.value) : null))')
    // An answer that leaves the box ends its record; a refused one is the page's only while the box still holds it.
    expect(src).toMatch(/answeredHere\.add\(bound\)\s*\/\/[^\n]*\n\s*own\.sent\(key\)/)
    expect(src).toContain("if (outcome === 'refused' && lines.text(key) === raw) own.set(key)")
    // The Send button sends only for the person's own submit; refused lines that wait are said.
    expect(src).toContain('@submit.prevent="(e: Event) => e.isTrusted && send(\'\')"')
    expect(src).toContain('const waitingBack = computed(() => (props.agent ? lines.waiting(lineKey.value) : 0))')
    expect(src).toContain("if (v === '') own.set(lineKey.value)")
    expect(src).toContain('if (freeHeld(lines, own, key, raw))')
    expect(src).toContain('const back = (text: string) => lines.putBack(key, text)')
    // The chat asks for expand only for that line, only on the server's word for this connection; a not_sent puts the line back (sendChatLine).
    expect(view).toContain('const canExpand = computed(() => controls.value && conn.expand.value)')
    expect(view).toContain('const expand = canExpand.value && how?.own === true')
    expect(view).toContain('back: () => how?.back(text),')
    // No other place of the app passes an `expand` to a submit, with any value: each submitAcked call read whole, to its paren.
    const root = new URL('..', import.meta.url).pathname
    const asking: string[] = []
    const calls = (text: string) => {
      const out: string[] = []
      for (let i = text.indexOf('submitAcked('); i >= 0; i = text.indexOf('submitAcked(', i + 1)) {
        let depth = 0
        let j = i + 'submitAcked'.length
        for (; j < text.length; j++) {
          if (text[j] === '(') depth++
          else if (text[j] === ')' && --depth === 0) break
        }
        out.push(text.slice(i, j + 1))
      }
      return out
    }
    const walk = (dir: string) => {
      for (const f of readdirSync(dir)) {
        const p = join(dir, f)
        if (statSync(p).isDirectory()) walk(p)
        else if (/\.(vue|ts)$/.test(f) && !/\.test\.ts$/.test(f) && calls(readFileSync(p, 'utf8')).some((c) => /\bexpand\b|\.\.\./.test(c))) asking.push(p.slice(root.length))
      }
    }
    walk(root)
    // The chat, a session's first line (the opening in Chat: sent so only on the server's word, for the person's own line, at the chat's
    // ready way: pendingStep, whose tests prove it), the connection that passes its word on, and the transport's own signatures.
    expect(asking.sort()).toEqual(['components/ChatView.vue', 'composables/usePendingLine.ts', 'composables/useSessionConnection.ts', 'utils/transport/base.ts', 'utils/transport/types.ts'])
    const pending = readFileSync(new URL('../composables/usePendingLine.ts', import.meta.url), 'utf8')
    expect(pending).toContain('mayExpand: d.mayWrite() && conn.expand.value,')
    expect(pending).toContain("if (step !== 'send') return")
  })

  it("keepsAnAnswerAnAnswer (UX3 R5's read): what was typed for one purpose is never sent for another", () => {
    // B1: a line begun while this box's answer to the question is on its way is a message, never a second answer; one the page had
    // already answered goes free, said.
    expect(src).toMatch(/return answeredHere\.has\(id\) \? undefined : id/)
    expect(src).toContain('if (bound && bound !== ASKED) answeredHere.add(bound)')
    expect(src).toMatch(/if \(outcome === 'held'\) \{\s*if \(freeHeld\(lines, own, key, raw\)\)/)
    // B2: a kept line rebinds only to a question that takes a typed reply; with none it stays bound, and says how to go on.
    expect(src).toContain('lines.edit(lineKey.value, v, d?.kept && now === undefined ? d.question : now)')
    expect(src).toContain("'Its question was answered. Empty the box to write a message instead.'")
    // B3: a line begun before its question had an id takes the id as it comes.
    expect(src).toMatch(/if \(now && !was\) lines\.rebind\(lineKey\.value, ASKED, now\)/)
  })
  it("offersTheAgentsCommands (UX3 R11): the server's list for this connection, by offeredCommands, and only while the box has the cursor", () => {
    expect(view).toContain(':commands="canExpand && conn.commands.value ? conn.commands.value : null"')
    expect(src).toContain('offeredCommands({ canExpand: !!props.agent?.expand && !!props.commands, answering: answering.value || !!props.agent?.asked?.reply, list: props.commands?.list })')
    // The list shows, and takes a press, only while the box is focused.
    expect(src).toMatch(/const menuOpen = computed\(\s*\(\) =>\s*focused\.value &&/)
    expect(src).not.toContain('wholeCommand')
    expect(src).not.toContain('It is sent as you typed it')
    expect(src).not.toContain('Type a name to see the rest')
  })
  it("saysWhatIsNeededInPlainWords: the box's sentences, each a fact and the way on", () => {
    expect(src).toContain("return mention.value?.words ? 'No file matches.' : 'Type a name to find a file.'")
    expect(src).toContain("'Type this path yourself: its name has a space, a quote or a hidden character.'")
    expect(src).toContain("'A message was not sent: it comes back here once you send or clear this one.'")
    expect(src).toContain('messages were not sent: each comes back here once you send or clear the one before.')
    expect(src).not.toContain('use the Terminal')
  })
})

describe('To agent', () => {
  // The People panel's To agent, a message's own send to the agent and the editor's Ask the agent follow the fact the chat's box
  // follows (the server's noMessage): a window whose lines cannot reach the chat is offered none of them.
  it("follows the server's word that this window's lines cannot reach the chat", () => {
    const panel = readFileSync(new URL('./ChatPanel.vue', import.meta.url), 'utf8')
    const sheet = readFileSync(new URL('./ChatSheet.vue', import.meta.url), 'utf8')
    const inspector = readFileSync(new URL('./SessionInspector.vue', import.meta.url), 'utf8')
    const session = readFileSync(new URL('./SessionBoard.vue', import.meta.url), 'utf8')
    const join = readFileSync(new URL('../pages/join/[token].vue', import.meta.url), 'utf8')
    expect(panel).toContain('const agentOk = computed(() => canSendToAgent(props.role, props.ended, props.noMessage))')
    expect(panel).toContain(':can-send-to-agent="agentOk"')
    expect(panel).toContain('<ChatComposer :can-send-to-agent="agentOk"')
    expect(sheet.match(/:no-message="noMessage"/g)).toHaveLength(2)
    expect(inspector).toContain(':no-message="chatNoMessage"')
    expect(session).toContain('const chatNoMessage = computed(() => unref(terminal.value?.connection?.noMessage) === true)')
    expect(session).toContain(':chat-no-message="chatNoMessage"')
    expect(session).toMatch(/<ChatSheet [^>]*:no-message="chatNoMessage"/)
    expect(session).toContain(`:can-ask="canSendToAgent('control', ended, chatNoMessage)"`)
    expect(join).toContain('const chatNoMessage = computed(() => unref(terminal.value?.connection?.noMessage) === true)')
    expect(join).toMatch(/<ChatPanel [^>]*:no-message="chatNoMessage"/)
    expect(join).toMatch(/<ChatSheet [^>]*:no-message="chatNoMessage"/)
    expect(join).toContain(':can-ask="canSendToAgent(info.role, ended, chatNoMessage)"')
  })
})

describe("the agent's box while a session's first line waits (the opening in Chat)", () => {
  it('takes no second line: Send is held and the text stays in the box, which a send would clear', () => {
    const send = src.slice(src.indexOf('function send(to: string)'), src.indexOf('/** The line as the question'))
    // The hold comes before the line is emitted and before the box is emptied.
    expect(send.indexOf('if (props.agent?.holdsOne) return')).toBeGreaterThan(-1)
    expect(send.indexOf('if (props.agent?.holdsOne) return')).toBeLessThan(send.indexOf("emit('send'"))
    expect(send.indexOf('if (props.agent?.holdsOne) return')).toBeLessThan(send.indexOf("draft.value = ''"))
    expect(agentForm).toContain(':disabled="disabled || empty || tooLong || (!answering && !!agent.holdsOne)"')
    // The chat tells it so from the window's own store.
    expect(view).toContain('holdsOne: !!pending?.holds(pendingKey)')
  })
  it('a line that comes back into an emptied box is the person\'s own again when they wrote it', () => {
    expect(src).toContain('const back = lines.edit(lineKey.value, v, d?.kept && now === undefined ? d.question : now)')
    expect(src).toContain('if (back?.own) own.typed(lineKey.value, back.text)')
  })
})
