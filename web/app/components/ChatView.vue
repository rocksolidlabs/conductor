<script setup lang="ts">
import type { SessionConnection } from '~/composables/useSessionConnection'
import type { HeldAct, PermissionAnswer, TranscriptEntry, TranscriptPartName, TranscriptRequest } from '~/utils/protocol'
import { ReplyError, type ReplyTaken } from '~/utils/reply'
import { answerOf, asksPlan, asksQuestion, atChatEnd, chatBlocks, heldPrompt, OWN_ANSWER_LINE, permissionFoot, promptLine, promptSigner, promptText, readPart, stepsLine, type ChatTurn } from '~/utils/transcript'
import { ERR_NOT_HELD } from '~/utils/protocol'
import { PERMISSION_FAILED, PLAN_ASK, plainWords, reviseWords } from '~/utils/permissionInput'
import { CardLeafView } from '~/utils/cardNodes'
import { parseAsk, readCard } from '~/utils/cardTree'
import { holdCardCopy } from '~/utils/cardCopy'
import { fromFolder } from '~/utils/chatBoxMenu'
import { avatarTone } from '~/utils/avatar'
import { initials } from '~/utils/sessions'
import { askAgainText, CODE_COLOURS, CodeColours, replyText, replyTurn } from '~/utils/chatCode'
import { chatWidthClasses } from '~/utils/chatWidth'
import { MESSAGE_FAILED, sendChatLine, shownLine, type PendingLines } from '~/utils/pendingLine'

/**
 * A session run as a chat (docs/plans/chat-or-terminal.md, design 11), where its terminal is drawn otherwise: quiet by design. What
 * the person wrote and what the agent wrote (its words through renderMarkdown with no HTML, a link only to https); each turn's tool
 * steps folded into one line ("12 steps", "Working." while it runs) that opens to its rows; a file change as one line that opens to
 * its diff; a permission question where it was asked; a notice as one line; the box to write in, with Stop while a turn runs. No
 * count of tokens, timing or id is drawn. It reads the session's one connection (useSessionConnection): its transcript, its reads,
 * its Stop and its messages.
 */
const props = withDefaults(
  defineProps<{
    connection: SessionConnection
    readOnly?: boolean
    /**
     * The page's own word, for a connection whose welcome was the session's terminal's (the session moved to its chat on it, and a
     * `way` message carries neither): `operator` this page holds the workbench token, whose connection answers a permission request;
     * `verbatim` the session's, from its listing (undefined: not known, and no help line is drawn).
     */
    operator?: boolean
    verbatim?: boolean
    /** A file change's link opens the editor's diff tab: only where the page has the editor to open it in (the session page). */
    opensChanges?: boolean
    /**
     * The switch's Terminal side, where this page could press it (the session page's, on the newest notice of a move to Chat): the
     * notice's Open the terminal does what that side does. None on a tile and on a link's page.
     */
    openTerminal?: (() => void) | null
    /**
     * The agent's name, for its rows, the box's placeholder and Stop's tooltip; `agentId` its catalog id, whose monogram its rows'
     * picture draws (SessionAvatar, as the sidebar's rail draws it); `draftKey` the session whose line the app keeps (useBoxDrafts).
     */
    agentName?: string
    agentId?: string
    draftKey?: string
    /**
     * The question the session's page shows for this chat, while one waits (the session page alone). One that takes a typed reply
     * (`reply`) is answered from the box (UX3 R5). With choices, or one the box does not answer, the box leaves the cursor where it is,
     * so that 1 to 9 still answer; otherwise it takes the cursor as the chat is drawn, when nothing else holds it.
     */
    asked?: { id?: string; choices: boolean; reply: boolean } | null
    /**
     * A tile's form (UX3 R8a: the Yard's tiles, a run's): the end of the conversation, read-only (no box, no Stop, no answer), each
     * turn's steps one line ("Working." while it runs), always following the end. A tile's question is answered on the tile.
     */
    tile?: boolean
    /**
     * The session opens in Chat and its terminal is not shown, or the move to its chat that began from there runs (TerminalView's
     * `starting`): the chat is drawn starting, over the attached terminal: no transcript is read, the agent's row says it starts, and a
     * line sent from the box is the session's first line, sent once the chat is ready.
     */
    starting?: boolean
    /** The session's first line as this window keeps it (utils/pendingLine.ts), by `pendingKey`: drawn as the person's row. */
    pending?: PendingLines | null
    pendingKey?: string
  }>(),
  { readOnly: false, operator: false, verbatim: undefined, opensChanges: false, openTerminal: null, agentName: undefined, agentId: undefined, draftKey: undefined, asked: null, tile: false, starting: false, pending: null, pendingKey: '' },
)
/** `reply`: a line typed in the box as the answer to the question the page shows (`asked`), for the page's answer. */
const emit = defineEmits<{ openDiff: [entry: TranscriptEntry]; reply: [text: string, question: string | undefined, taken: ReplyTaken] }>()
/** The colours of this chat's code blocks, kept for this chat alone (they go with it), within their budget of bytes. */
provide(CODE_COLOURS, new CodeColours())

const conn = props.connection
/** A message that answers a question as the chat draws it: this browser's own answer, from the tab's store of them, or the words for one. */
const typedAnswers = useTypedAnswers()
const answered = (p: TranscriptEntry) => answerOf(p, typedAnswers.of)
const entries = computed(() => {
  // A chat still starting reads nothing: its session runs in its terminal, which keeps no transcript.
  if (props.starting) return []
  void conn.transcriptVersion.value
  return conn.transcript.list()
})
/** The session opens in Chat: its chat drawn starting (TerminalView's word, through the move to the chat that began from there). */
const opening = computed(() => props.starting)
/**
 * The session's first line, as this window keeps it, drawn as the person's row while its record lasts (until its connection's word)
 * and until the entry the owner named for it is drawn (shownLine: the same redraw draws that entry and drops the row).
 */
const firstLine = computed(() => (props.pending && !props.tile ? shownLine(props.pending, props.pendingKey, entries.value) : undefined))
const blocks = computed(() => chatBlocks(entries.value))
/** How wide the conversation's rows and its foot run, as the person chose in Settings: the same choice for every chat. */
const chatWidth = useChatWidth()
const widthClasses = computed(() => chatWidthClasses(chatWidth.value))
/** The conversation's last block: its reply row gives up the space under it, so the conversation ends 12 px under it. */
const lastKey = computed(() => blocks.value.at(-1)?.key)
const running = computed(() => blocks.value.some((b) => b.kind === 'turn' && b.running))
// A chat drawn starting before its connection's welcome (the window that launched it so) has its box from the first paint: a line
// written there is the session's first, kept by this window (send), whatever the connection's role turns out to be.
const controls = computed(() => !props.tile && !props.readOnly && (conn.role.value === 'control' || (props.starting && !conn.welcome.value)))
/** The chat's own welcome says both; after a move on this connection the page's word stands in for it. */
const chatWelcome = computed(() => conn.welcome.value?.way === 'protocol')
/** This page's connection is the operator's own: the chat's welcome says so, or, after a move on it, the page's word. */
const answerer = computed(() => (chatWelcome.value ? !!conn.welcome.value?.permissionAnswer : props.operator))
const foot = computed(() => permissionFoot({ tile: props.tile, readOnly: props.readOnly, answerer: answerer.value }))
const canAnswer = computed(() => foot.value === 'buttons')
/** Whether it answers a question of the agent's: on a chat that takes one connection's lines alone (Codex's), only from that one. */
const canReply = computed(() => canAnswer.value && !conn.noMessage.value)
/** A tile of the operator's own page: its request is answered where the tile opens, and the card says nothing of who cannot answer. */
const answersElsewhere = computed(() => foot.value === 'elsewhere')
const verbatim = computed<boolean | undefined>(() => (chatWelcome.value ? !!conn.welcome.value?.verbatim : props.verbatim))
const opened = ref(new Set<string>())
const said = ref('')

function toggleSteps(t: ChatTurn) {
  const next = new Set(opened.value)
  if (next.has(t.key)) next.delete(t.key)
  else next.add(t.key)
  opened.value = next
}

const get = (req: TranscriptRequest) => conn.transcriptGet(req)
const read = (seq: number, name: TranscriptPartName) => readPart(get, seq, name)
/** A permission request's card part, read whole and strictly (utils/cardTree.ts). */
const cardOf = (seq: number) => readCard(get, seq)
/** Rises with each welcome: a question whose read failed while the connection was away reads again. */
const epoch = ref(0)
watch(() => conn.welcome.value, () => epoch.value++)
/** The newest notice of a move (while the chat shows, the move to Chat): it carries Open the terminal where the page gives one. */
const moveNotice = computed(() => [...blocks.value].reverse().find((b) => b.kind === 'notice' && b.entry.code === 'moved')?.key ?? '')

/**
 * The chat's requests on their way (a message, Stop, an answer). A refusal that names no request (a relay refuses a control it does not
 * pass with no request id) is drawn in its own words while any is on its way, and a request is never waited on for an id it will not get.
 */
let inFlight = 0
async function going<T>(p: () => Promise<T>): Promise<T> {
  inFlight++
  try {
    return await p()
  } finally {
    inFlight--
  }
}
const stopListening = conn.onControl((msg) => {
  if (msg.t === 'error' && !msg.requestId && inFlight > 0 && msg.code !== 'bad_frame') said.value = msg.message
})
onBeforeUnmount(stopListening)

/**
 * Whether this box may send a line for the agent to expand (I19, UX3 R10): the server's word on this connection alone (the welcome's
 * `expand`, then each `way` message's), never the page's, never a link's.
 */
const canExpand = computed(() => controls.value && conn.expand.value)

async function send(text: string, how?: { own: boolean; back: (text: string) => void }) {
  said.value = ''
  void nextTick(toEnd)
  props.pending?.unsay(props.pendingKey)
  // While the chat starts, a line is the session's first: kept to go once the chat is ready (a second is held in the box).
  if (opening.value) {
    props.pending?.put(props.pendingKey, text, how?.own === true)
    return
  }
  // Only the person's own line, and only where the server said so: anything else goes as written.
  const expand = canExpand.value && how?.own === true
  await going(() =>
    sendChatLine((entry) => conn.submitAcked(text, { ...(expand ? { expand: true } : {}), untilClosed: true, entry }), {
      entered: (seq) => (ownSeqs.value = new Set(ownSeqs.value).add(seq)),
      back: () => how?.back(text),
      say: (words) => (said.value = words),
    }),
  )
}

async function stop() {
  said.value = ''
  try {
    await going(() => conn.interrupt())
  } catch (e) {
    // A Stop the relay refused is already said in the owner's words.
    if (e instanceof ReplyError && e.code === 'no_word' && said.value) return
    said.value = (e instanceof ReplyError && MESSAGE_FAILED[e.code]) || 'The session did not say whether it stopped the turn.'
  }
}

/** The entries of the lines this page sent on this connection, as the owner named them: another connection's are another writer's. */
const ownSeqs = ref(new Set<number>())
watch(() => conn.welcome.value, () => (ownSeqs.value = new Set()))
/** Where a held message's buttons show, as the owner takes them: on the page's own lines, and on every one for the operator. */
const mayActHeld = ({ seq, rev }: TranscriptEntry) => controls.value && !conn.noMessage.value && (answerer.value || ownSeqs.value.has(seq)) && notHeld.value.get(seq) !== rev
/** The revision of each entry the owner said is held no more (`not_held`): that row has no buttons, whatever the page still shows. */
const notHeld = ref(new Map<number, number>())
const actingOn = ref(new Set<number>())
async function actHeld({ seq, rev }: TranscriptEntry, act: HeldAct, e: MouseEvent) {
  if (!e.isTrusted || actingOn.value.has(seq)) return
  said.value = ''
  actingOn.value = new Set(actingOn.value).add(seq)
  try {
    await going(() => conn.heldLine(seq, rev, act))
  } catch (err) {
    if (err instanceof ReplyError && err.code === ERR_NOT_HELD) notHeld.value = new Map(notHeld.value).set(seq, rev)
    said.value = (err instanceof ReplyError && (MESSAGE_FAILED[err.code] || (err.code === 'not_sent' && err.message))) || 'The session did not say what became of the message.'
  } finally {
    actingOn.value = new Set([...actingOn.value].filter((n) => n !== seq))
    // The pressed button goes with its row: the box has the cursor again, when nothing else holds it.
    void nextTick(takeCursor)
  }
}
const answer = (a: Omit<PermissionAnswer, 't' | 'reqId'>) => going(() => conn.permissionAnswer(a))

/**
 * A plan that waits for approval, where this page may answer it: a line begun in the box meanwhile is what the plan should do
 * differently (ChatComposer's rule for a question that takes a typed reply), sent as a deny that carries it.
 */
const openPlan = computed(() => {
  if (!canAnswer.value) return undefined
  for (const b of blocks.value) {
    if (b.kind !== 'turn') continue
    for (const it of b.items) if (it.kind === 'permission' && it.entry.state === 'open' && asksPlan(it.entry)) return it.entry
  }
  return undefined
})
const boxAsked = computed(() => (openPlan.value ? { id: openPlan.value.question, choices: false, reply: true, plan: true } : props.asked))
/** A line the box sends as an answer: a plan's goes back with it, any other is the page's to answer (`reply`). */
async function boxAnswer(text: string, question: string | undefined, told: ReplyTaken) {
  const taken: ReplyTaken = (outcome) => {
    told(outcome)
    // Taken, it is a message sent: the conversation's end, under the words it is drawn with.
    if (outcome === 'sent') void nextTick(toEnd)
  }
  const plan = question ? entries.value.find((e) => e.kind === 'permission' && e.question === question && asksPlan(e)) : undefined
  if (!plan) return emit('reply', text, question, taken)
  said.value = ''
  if (plan.state !== 'open') {
    said.value = PERMISSION_FAILED.question_answered!
    return taken('refused')
  }
  const words = reviseWords(text)
  taken('left')
  try {
    await answer({ question: plan.question ?? '', call: plan.call ?? '', sha256: plan.inputSha256 ?? '', ...(plan.cardSha256 ? { cardSha256: plan.cardSha256 } : {}), choice: 'deny', revise: words })
    typedAnswers.remember(question, words)
    taken('sent')
  } catch (e) {
    said.value = (e instanceof ReplyError && PERMISSION_FAILED[e.code]) || 'The answer was not sent.'
    // Whatever kept it from being taken, a word that never came too: the words are the box's again, bound to the plan. Sent twice
    // they are never taken twice, since the answer names the plan's question, call and digest.
    taken('refused')
  }
}

/**
 * Under the reply of the latest turn, once it has ended (replyTurn): Copy reply, which writes the turn's words, and, where the box is
 * shown, Ask again, which sends the turn's message again as written (askAgainText: never as a line for the agent to expand, since the
 * page did not see the person type it), on a person's own press alone, disabled while it is on its way; a refusal is said where the
 * box says its refusals.
 */
const actionTurn = computed(() => replyTurn(blocks.value))
const copyText = useCopy()
const askingAgain = ref(false)
async function askAgain(t: ChatTurn, e: MouseEvent) {
  const text = askAgainText(t)
  if (!e.isTrusted || askingAgain.value || !controls.value || !text) return
  askingAgain.value = true
  try {
    await send(text)
  } finally {
    askingAgain.value = false
  }
}

/**
 * The box's files for `@` (UX3 R6), read over this connection where it may read files: the files the agent touched, inside the
 * folder and not deleted, for nothing typed; else the folder's files whose name holds the words (the `find` op). A refused read
 * rejects, and the box says nothing of it.
 */
async function files(words: string): Promise<{ paths: string[]; more: boolean }> {
  if (words === '') {
    const r = await conn.requestFile('', false, { op: 'touched' })
    if (r.header.kind !== 'touched') throw new Error('refused')
    const folder = conn.welcome.value?.cwd || r.header.path
    const paths = (r.header.touched ?? []).filter((t) => t.op !== 'delete').map((t) => fromFolder(folder, t.path)).filter((p): p is string => !!p)
    return { paths, more: false }
  }
  const r = await conn.requestFile(words, false, { op: 'find' })
  if (r.header.kind !== 'find') throw new Error('refused')
  return { paths: r.header.matches ?? [], more: !!r.header.truncated }
}

// The newest entry in view while the person is at the bottom: a turn's words follow as they come; one who scrolled up stays. Where the
// person is, is measured as each change arrives, before it is drawn (`flush: 'pre'`): an input opened at the chat's end grows below it
// with no scroll, and a person reading it is not at the bottom, so the next change never carries the page past what they read.
const scroller = ref<HTMLElement | null>(null)
/** The conversation's end: a message sent from here goes to it, wherever its writer stood. */
function toEnd() {
  parked = undefined
  const el = scroller.value
  if (el) el.scrollTop = el.scrollHeight
}
/**
 * The open card, taller than the pane, that the page brought a reader at the end to, by its question: they still follow the chat, and
 * its first line is what is kept in view, not the end. Their own scroll away from it lets it go.
 */
let parked: string | undefined
const cards = (el: HTMLElement) => Array.from(el.querySelectorAll<HTMLElement>('[data-permission-question]'))
const isTall = (el: HTMLElement, c: HTMLElement) => c.dataset.permissionState === 'open' && c.offsetHeight > el.clientHeight
/** How far a card stands from where its first line is read, 12 px under the pane's top. */
const off = (el: HTMLElement, c: HTMLElement) => c.getBoundingClientRect().top - el.getBoundingClientRect().top - 12
/** Whether the reader follows the chat: at its end, or at the parked card. */
function follows(el: HTMLElement): boolean {
  const card = parked && cards(el).find((c) => c.dataset.question === parked)
  if (card && isTall(el, card) && Math.abs(off(el, card)) >= 2) parked = undefined
  return props.tile || !!parked || atChatEnd(el)
}
/** Keeps in view what a follower is shown: the parked card, once it is over the next tall one under it, else the end. */
function keep() {
  const el = scroller.value
  if (!el?.offsetHeight) return
  const all = parked ? cards(el) : []
  const card = all.slice(Math.max(0, all.findIndex((c) => c.dataset.question === parked))).find((c) => isTall(el, c))
  if (!card) return toEnd()
  parked = card.dataset.question
  if (Math.abs(off(el, card)) >= 2) el.scrollTop += off(el, card)
}
/**
 * Whether the person followed at the last look, and the pane's size then. The page looks at every scroll and as the pane or the talk
 * changes size: a pane of another size (a taller box, a file opened, the window), which no entry says and no scroll follows, keeps a
 * follower where they were. Then it measures anew. A pane hidden in place has no size and measures as at its end: it is not looked at,
 * and shown again it is a pane of another size.
 */
let stood = true
let pane = ''
/** What the talk's watcher measured before the draw under way: whether a card that comes with it is drawn for one who followed. */
let before = true
const paneSize = (el: HTMLElement) => `${el.offsetWidth}x${el.offsetHeight}`
/** Whether they follow now; while the observer has not yet seen a pane of another size, what the last look found stands. */
const followsNow = (el: HTMLElement) => (paneSize(el) === pane ? follows(el) : stood)
function look(e?: Event) {
  const el = scroller.value
  if (!el) return
  if (!el.offsetHeight) {
    pane = ''
    return
  }
  // A scroll that leaves the parked card is the person's; a size that changed moved it under them.
  if (e && parked) stood = follows(el)
  if (parked || (stood && paneSize(el) !== pane)) keep()
  pane = paneSize(el)
  stood = follows(el)
}
watch(
  () => conn.transcriptVersion.value,
  () => {
    const el = scroller.value
    before = el ? followsNow(el) : stood
    // A tile has no scroll of its own to leave the end by: it always shows the end.
    if (before) void nextTick(keep)
  },
  { flush: 'pre' },
)

/**
 * An open card drawn with its entry (a question), or about to grow with no entry coming (its `drawing`; a plan's text): one taller
 * than the pane is read from its first line by a person who follows the chat, unless they read one above it so (a chat opened anew can
 * be sent the later question first). One reading elsewhere stays where they are.
 */
function cardDraws({ question }: TranscriptEntry, followed?: boolean) {
  const el = scroller.value
  if (!el?.offsetHeight || !(followed ?? followsNow(el))) return
  void nextTick(() => {
    if (!parked) toEnd()
    const all = cards(el)
    const i = all.findIndex((c) => c.dataset.question === question)
    const first = parked ? i < all.findIndex((c) => c.dataset.question === parked) : i >= 0 && off(el, all[i]!) + 12 + all[i]!.offsetHeight > 0
    if (i >= 0 && first && !props.tile && isTall(el, all[i]!)) parked = question
    keep()
    stood = follows(el)
  })
}
/** A question's card is drawn whole with its entry: whether the person followed was measured before it was. */
const questionCame = (e: TranscriptEntry) => cardDraws(e, before)

/** The oldest open permission question, brought into view (the reply bar's "Answer it in the chat."): a plan from its first line. */
function showQuestion() {
  const q = scroller.value?.querySelector<HTMLElement>('[data-permission-question][data-permission-state="open"]')
  q?.scrollIntoView({ block: q.hasAttribute('data-agent-plan') ? 'start' : 'center', behavior: 'smooth' })
  q?.querySelector<HTMLElement>('button:not([disabled])')?.focus({ preventScroll: true })
}
/** A code block of the agent's words brought into view, by the id it is drawn under (the Session panel's row). */
function showCode(id: string) {
  const el = Array.from(scroller.value?.querySelectorAll<HTMLElement>('[data-chat-code]') ?? []).find((f) => f.getAttribute('data-chat-code') === id)
  el?.scrollIntoView({ block: 'center', behavior: 'smooth' })
}
defineExpose({ showQuestion, showCode })

/**
 * The oldest open permission request, and whether its card is out of the conversation's view (UX3 R71): then one amber line above the
 * box says what it asks, with `Show it`, which brings the card back with the focus on its first button. Measured as the person
 * scrolls, as the chat changes and as the pane is sized; gone once the card is in view or answered.
 */
const openAsk = computed(() => {
  for (const b of blocks.value) {
    if (b.kind !== 'turn') continue
    for (const it of b.items) if (it.kind === 'permission' && it.entry.state === 'open') return it.entry
  }
  return undefined
})
/** Its question, where the agent asks one with its own question tool: its words as the session made them. */
const openAskWords = computed(() => parseAsk(openAsk.value?.ask)?.words)
const askAway = ref(false)
function measureAway() {
  const el = scroller.value
  const card = el?.querySelector<HTMLElement>('[data-permission-question][data-permission-state="open"]')
  if (!el || !card || props.tile) {
    askAway.value = false
    return
  }
  const r = card.getBoundingClientRect()
  const s = el.getBoundingClientRect()
  const away = r.bottom <= s.top || r.top >= s.bottom
  // The line that comes above the box takes its height from the conversation: a person at the end is kept there.
  const stay = away && !askAway.value && atChatEnd(el)
  askAway.value = away
  if (stay) void nextTick(keep)
}
watch(
  () => conn.transcriptVersion.value,
  () => void nextTick(measureAway),
  { flush: 'post' },
)
let sized: ResizeObserver | undefined
onMounted(() => {
  if (typeof ResizeObserver === 'undefined' || !scroller.value) return
  pane = paneSize(scroller.value)
  // Before measureAway on the same scroll (`capture`): the line it shows makes the pane lower, and one who just left the end would be
  // taken back to it.
  scroller.value.addEventListener('scroll', look, { passive: true, capture: true })
  sized = new ResizeObserver(() => {
    look()
    measureAway()
  })
  // The pane by its border box: a scroll bar that comes is no change of the pane.
  sized.observe(scroller.value, { box: 'border-box' })
  sized.observe(scroller.value.firstElementChild!)
})
onBeforeUnmount(() => sized?.disconnect())
// A copy, a cut or a drag of a selection that meets a permission card writes the card's text as the session made it (utils/cardCopy.ts).
let letCopyGo: (() => void) | undefined
onMounted(() => (letCopyGo = holdCardCopy()))
onBeforeUnmount(() => letCopyGo?.())

/**
 * The box takes the cursor as the chat is drawn and once a question is answered, when nothing else holds it (UX3 R4), unless choices
 * show (their number keys answer) or the question is one the box does not answer (a permission request's own buttons do).
 */
const composer = useTemplateRef<{ focus: () => void }>('composer')
const keysAnswer = computed(() => !!boxAsked.value && (boxAsked.value.choices || !boxAsked.value.reply))
// A first line already written (the launch's task) leaves the cursor where it is.
function takeCursor() {
  if (!controls.value || keysAnswer.value || typeof document === 'undefined' || props.pending?.holds(props.pendingKey)) return
  const el = document.activeElement
  if (!el || el === document.body) composer.value?.focus()
}
onMounted(() =>
  void nextTick(() => {
    keep()
    takeCursor()
    launchedCursor()
  }),
)
/** A chat this window launched with no task (board 2): its box takes the cursor once, as it is drawn, wherever the launch left it. */
function launchedCursor() {
  if (controls.value && props.pending?.takeCursor(props.pendingKey)) composer.value?.focus()
}
watch(
  keysAnswer,
  (now, was) => {
    if (was && !now) void nextTick(takeCursor)
  },
)
// A plan answered: its button is gone, and the box has the cursor again.
watch(openPlan, (now, was) => {
  if (was && !now) void nextTick(takeCursor)
})
</script>

<template>
  <!-- A tile's form is the same conversation, smaller, behind `inert`: nothing in it takes a press, a key or the focus. -->
  <div
    class="flex h-full min-h-0 flex-col bg-default"
    :data-chat-view="tile ? undefined : ''"
    :data-chat-tile="tile ? '' : undefined"
    :data-chat-entries="entries.length"
    :data-turn-running="running || undefined"
    :inert="tile || undefined"
  >
    <!-- The conversation ends 12 px under its last row: the scroller's foot, the last reply giving up its own (lastKey). -->
    <div ref="scroller" class="min-h-0 flex-1 overflow-x-hidden" @scroll.passive="measureAway" :class="tile ? 'overflow-y-hidden px-2.5 py-2 text-xs' : 'overflow-y-auto px-5 pt-3 pb-3 max-sm:px-3'" data-chat-scroll>
      <!-- The rows run as wide as the person chose in Settings (utils/chatWidth.ts); a tile's are never bounded. -->
      <div class="flex flex-col" :class="tile ? 'gap-2' : widthClasses.rows" data-chat-rows>
        <template v-for="b in blocks" :key="b.key">
          <p v-if="b.kind === 'notice' && tile" class="text-center text-xs text-muted" data-chat-notice :data-notice-code="b.entry.code">{{ b.entry.words }}</p>
          <!-- A notice, every code alike: one quiet line at the left, its words as the session made them. -->
          <p v-else-if="b.kind === 'notice'" class="mb-2 flex items-start gap-2 rounded-md bg-elevated px-2.5 py-2 text-xs text-muted" data-chat-notice :data-notice-code="b.entry.code">
            <UIcon name="i-lucide-info" class="mt-px size-3.5 flex-none" aria-hidden="true" />
            <span class="min-w-0 flex-1" data-chat-notice-words>{{ b.entry.words }}</span>
            <UButton v-if="openTerminal && b.key === moveNotice" label="Open the terminal" variant="link" color="primary" size="xs" class="-my-1 -mr-2 flex-none whitespace-nowrap pointer-coarse:min-h-11" data-chat-open-terminal @click="openTerminal()" />
          </p>
          <!-- A tile's form keeps its small layout: each message at the right, the steps' one line, what the agent wrote. -->
          <section v-else-if="tile" class="flex flex-col gap-2.5" data-chat-turn :data-turn="b.turn" :data-turn-outcome="b.outcome || undefined">
            <div v-for="p in b.prompts" :key="`e${p.seq}`" class="flex flex-col items-end gap-1" data-chat-prompt :data-prompt-state="p.state">
              <p v-if="promptText(p)" class="max-w-[85%] rounded-lg bg-elevated px-3 py-2 text-sm whitespace-pre-wrap break-words text-highlighted" :data-chat-prompt-expanded="p.expanded || undefined" data-chat-prompt-text><ChatPrompt :entry="p" /></p>
              <template v-else-if="answered(p)">
                <p
                  class="max-w-[85%] rounded-lg bg-elevated px-3 py-2 text-sm whitespace-pre-wrap break-words"
                  :class="answered(p)!.own ? 'text-highlighted' : 'text-muted'"
                  data-chat-prompt-answer
                  :data-answer-own="answered(p)!.own || undefined"
                >{{ answered(p)!.text }}</p>
                <span v-if="answered(p)!.own" class="text-[11px] text-muted" data-chat-answer-line>{{ OWN_ANSWER_LINE }}</span>
              </template>
              <span v-if="promptSigner(p)" class="flex items-center gap-1 text-[11px] text-muted" data-chat-prompt-by>
                <bdi v-if="promptSigner(p)!.name" data-chat-prompt-name>{{ promptSigner(p)!.name }}</bdi>
                <UBadge v-if="promptSigner(p)!.label" :label="promptSigner(p)!.label" size="xs" color="neutral" variant="subtle" data-chat-prompt-label />
              </span>
              <span v-if="promptLine(p)" class="text-[11px] text-muted" data-chat-prompt-line>{{ promptLine(p) }}</span>
            </div>
            <p v-if="stepsLine(b)" class="flex items-center gap-1.5 text-muted" data-chat-steps data-chat-steps-line>
              <UIcon v-if="!b.steps.length" name="i-lucide-loader-circle" class="size-3 animate-spin" aria-hidden="true" />
              <span>{{ stepsLine(b) }}</span>
            </p>
            <template v-for="it in b.items" :key="it.kind === 'text' ? `t${it.seq}` : `e${it.entry.seq}`">
              <ChatWords v-if="it.kind === 'text'" :text="it.text" />
              <InlineDiff v-else-if="it.kind === 'file'" :entry="it.entry" :read="read" :can-open="false" />
              <AgentPlan v-else-if="asksPlan(it.entry)" :entry="it.entry" :can-answer="canAnswer" :answers-elsewhere="answersElsewhere" :tile="tile" :agent-name="agentName" :read="read" :answer="answer" :epoch="epoch" @drawing="cardDraws(it.entry)" />
              <AgentQuestion v-else-if="asksQuestion(it.entry)" :entry="it.entry" :can-answer="canReply" :answers-elsewhere="answersElsewhere" :answer="answer" @drawing="cardDraws(it.entry)" />
              <PermissionQuestion v-else :entry="it.entry" :can-answer="canAnswer" :answers-elsewhere="answersElsewhere" :read-card="cardOf" :answer="answer" :epoch="epoch" @drawing="cardDraws(it.entry)" />
            </template>
            <p v-if="b.outcome === 'interrupted'" class="text-xs text-muted" data-chat-turn-stopped>The turn was stopped.</p>
          </section>
          <!-- A turn as rows (design 11, the conversation's rows): each message a shaded row with its sender's picture and name, then
               one row of the agent's: its steps folded into one line until opened ("Working." while the turn runs), then what it wrote,
               changed and asked, in the order its stream gave them. -->
          <section v-else class="flex flex-col" data-chat-turn :data-turn="b.turn" :data-turn-outcome="b.outcome || undefined">
            <!-- Below sm the picture shares the name's line and the body starts at the row's left, so the text has the column's width. -->
            <article v-for="p in b.prompts" :key="`e${p.seq}`" class="relative flex gap-3 rounded-lg bg-elevated/50 px-2.5 py-3" data-chat-prompt :data-prompt-state="p.state">
              <!-- The sender's picture: their initials in their tone, as the side panel draws them; a person icon where no name is signed. -->
              <span v-if="promptSigner(p)?.name" class="grid size-6 flex-none place-items-center rounded-full text-[10px] font-semibold select-none max-sm:absolute max-sm:top-3 max-sm:left-2.5" :class="avatarTone(promptSigner(p)!.name!)" aria-hidden="true" data-chat-prompt-picture>{{ initials(promptSigner(p)!.name!) }}</span>
              <span v-else class="grid size-6 flex-none place-items-center rounded-full bg-accented text-muted max-sm:absolute max-sm:top-3 max-sm:left-2.5" aria-hidden="true" data-chat-prompt-picture><UIcon name="i-lucide-user" class="size-3.5" /></span>
              <div class="flex min-w-0 flex-1 flex-col gap-0.5" data-chat-prompt-body>
                <!-- Who wrote it (UX3 R7): a person's own line by their name, Conductor's as Conductor's, drawn as text. -->
                <span v-if="promptSigner(p)" class="flex items-center gap-1 text-xs font-semibold text-muted max-sm:min-h-6 max-sm:pl-8" data-chat-prompt-by>
                  <bdi v-if="promptSigner(p)!.name" class="min-w-0 truncate" data-chat-prompt-name>{{ promptSigner(p)!.name }}</bdi>
                  <UBadge v-if="promptSigner(p)!.label" :label="promptSigner(p)!.label" size="xs" color="neutral" variant="subtle" data-chat-prompt-label />
                </span>
                <span v-else class="min-h-6 sm:hidden" aria-hidden="true" />
                <!-- A message's text; an answer to a question: its text is never kept (#364); its sender's own browser shows what it sent, anyone
                     else the words that say a question was answered. -->
                <p v-if="promptText(p)" class="max-w-[76ch] text-sm whitespace-pre-wrap break-words text-highlighted" :data-chat-prompt-expanded="p.expanded || undefined" data-chat-prompt-text><ChatPrompt :entry="p" /></p>
                <template v-else-if="answered(p)">
                  <p
                    class="max-w-[76ch] text-sm whitespace-pre-wrap break-words"
                    :class="answered(p)!.own ? 'text-highlighted' : 'text-muted'"
                    data-chat-prompt-answer
                    :data-answer-own="answered(p)!.own || undefined"
                  >{{ answered(p)!.text }}</p>
                  <span v-if="answered(p)!.own" class="text-[11px] text-muted" data-chat-answer-line>{{ OWN_ANSWER_LINE }}</span>
                </template>
                <span v-if="promptLine(p)" class="text-[11px] text-muted" data-chat-prompt-line>{{ promptLine(p) }}</span>
                <!-- A held message: its writer or the operator sends it or takes it back. -->
                <div v-if="heldPrompt(p) && mayActHeld(p)" class="mt-1 flex flex-wrap gap-1.5" data-chat-held>
                  <UButton label="Send it now" size="xs" color="neutral" variant="outline" class="pointer-coarse:min-h-11" :disabled="actingOn.has(p.seq)" data-chat-held-send @click="(e: MouseEvent) => actHeld(p, 'send', e)" />
                  <UButton label="Take it back" size="xs" color="neutral" variant="ghost" class="text-muted pointer-coarse:min-h-11" :disabled="actingOn.has(p.seq)" data-chat-held-back @click="(e: MouseEvent) => actHeld(p, 'take_back', e)" />
                </div>
              </div>
            </article>
            <article v-if="stepsLine(b) || b.items.length || b.outcome === 'interrupted' || actionTurn?.key === b.key" class="relative flex gap-3 px-2.5 pt-3" :class="b.key === lastKey ? 'pb-0' : 'pb-3'" data-chat-reply>
              <SessionAvatar :agent-id="agentId || ''" class="max-sm:absolute max-sm:top-3 max-sm:left-2.5" aria-hidden="true" data-chat-reply-picture />
              <div class="flex min-w-0 flex-1 flex-col gap-3" data-chat-reply-body>
                <span class="-mb-2 text-xs font-semibold text-muted max-sm:flex max-sm:min-h-6 max-sm:items-center max-sm:pl-8" data-chat-reply-name>{{ agentName || 'The agent' }}</span>
                <div v-if="stepsLine(b)" class="-ml-2 flex flex-col" data-chat-steps>
                  <button type="button" class="flex w-fit items-center gap-1.5 rounded-md px-2 py-1 text-xs text-muted hover:bg-elevated hover:text-default" :aria-expanded="opened.has(b.key)" :disabled="!b.steps.length" data-chat-steps-line @click="toggleSteps(b)">
                    <UIcon v-if="b.steps.length" :name="opened.has(b.key) ? 'i-lucide-chevron-down' : 'i-lucide-chevron-right'" class="size-3.5" aria-hidden="true" />
                    <UIcon v-else name="i-lucide-loader-circle" class="size-3.5 animate-spin" aria-hidden="true" />
                    <span>{{ stepsLine(b) }}</span>
                  </button>
                  <ul v-if="opened.has(b.key)" class="mt-1 flex flex-col" data-chat-step-rows>
                    <ToolStepRow v-for="s in b.steps" :key="s.seq" :entry="s" :read="read" />
                  </ul>
                </div>
                <template v-for="it in b.items" :key="it.kind === 'text' ? `t${it.seq}` : `e${it.entry.seq}`">
                  <!-- The agent's words, each block rendered by its own component, again only when its text changed. -->
                  <ChatWords v-if="it.kind === 'text'" :text="it.text" framed :seq="it.seq" />
                  <InlineDiff v-else-if="it.kind === 'file'" class="-ml-2" :entry="it.entry" :read="read" :can-open="!readOnly && opensChanges" @open-diff="emit('openDiff', $event)" />
                  <AgentPlan v-else-if="asksPlan(it.entry)" :entry="it.entry" :can-answer="canAnswer" :answers-elsewhere="answersElsewhere" :tile="tile" :agent-name="agentName" :read="read" :answer="answer" :epoch="epoch" @drawing="cardDraws(it.entry)" />
                  <AgentQuestion v-else-if="asksQuestion(it.entry)" :entry="it.entry" :can-answer="canReply" :answers-elsewhere="answersElsewhere" :answer="answer" @drawing="cardDraws(it.entry)" @vue:mounted="questionCame(it.entry)" />
                  <PermissionQuestion v-else :entry="it.entry" :can-answer="canAnswer" :answers-elsewhere="answersElsewhere" :read-card="cardOf" :answer="answer" :epoch="epoch" @drawing="cardDraws(it.entry)" />
                </template>
                <p v-if="b.outcome === 'interrupted'" class="text-xs text-muted" data-chat-turn-stopped>The turn was stopped.</p>
                <div v-if="actionTurn?.key === b.key && (replyText(b) || (controls && askAgainText(b)))" class="-ml-2 flex gap-1" data-chat-reply-actions>
                  <UButton v-if="replyText(b)" label="Copy reply" icon="i-lucide-copy" size="xs" color="neutral" variant="ghost" class="text-muted pointer-coarse:min-h-11" data-chat-copy-reply @click="copyText(replyText(b))" />
                  <UButton v-if="controls && askAgainText(b)" label="Ask again" icon="i-lucide-rotate-ccw" size="xs" color="neutral" variant="ghost" class="text-muted pointer-coarse:min-h-11" :disabled="askingAgain" data-chat-ask-again @click="(e: MouseEvent) => askAgain(b, e)" />
                </div>
              </div>
            </article>
          </section>
        </template>
        <!-- The session's first line, this window's own, as the person's row until the transcript's entry or the acknowledgement comes;
             a line with no word in time says so, in the words of an unconfirmed message. -->
        <OwnLineRow v-if="firstLine" :text="firstLine.text" :state="firstLine.state" mark="chat-pending" :data-pending-state="firstLine.state" />
        <!-- The agent's row while it starts: its picture and name, a spinner and the one line. Always the conversation's last row, it
             gives up the space under it as a last reply does (lastKey): the conversation ends 12 px above the box whatever its last
             row is, so nothing moves by 12 px when the chat is ready. -->
        <article v-if="opening" class="relative flex gap-3 px-2.5 pt-3" data-chat-starting>
          <SessionAvatar :agent-id="agentId || ''" class="max-sm:absolute max-sm:top-3 max-sm:left-2.5" aria-hidden="true" />
          <div class="flex min-w-0 flex-1 flex-col gap-0.5">
            <span class="text-xs font-semibold text-muted max-sm:flex max-sm:min-h-6 max-sm:items-center max-sm:pl-8">{{ agentName || 'The agent' }}</span>
            <p class="flex items-center gap-1.5 text-sm text-muted" role="status"><UIcon name="i-lucide-loader-circle" class="size-3.5 flex-none animate-spin" aria-hidden="true" /><span data-chat-starting-words>Starting {{ agentName || 'the agent' }}…</span></p>
          </div>
        </article>
      </div>
    </div>
    <!-- The chat's foot, in the conversation's column: the card for the agent's question (the page's `ask`) just above the box, so
         that what it asks and where to answer sit together. The card draws nothing while nothing is asked. -->
    <div v-if="$slots.ask || controls" class="w-full border-t border-default" data-chat-foot>
      <!-- The foot runs as wide as the rows: the same width, its parts' own sides added. -->
      <div :class="widthClasses.foot" data-chat-foot-width>
        <div v-if="askAway && openAsk" class="px-5 pt-2.5 max-sm:px-3" data-chat-permission-away>
          <div class="flex items-center gap-3 rounded-lg border border-warning bg-warning/10 px-3.5 py-2">
            <span class="size-2 flex-none rounded-full bg-warning" aria-hidden="true" />
            <!-- A question at most two lines here, its card has it whole: the session's text, in a stretch of its own. -->
            <p class="min-w-0 flex-1 break-words text-sm text-default" :class="openAskWords && 'line-clamp-2'"><span class="font-semibold">{{ agentName || 'The agent' }} asks:</span> <span v-if="openAskWords" class="contents" data-card-text><CardLeafView :leaf="openAskWords" /></span><template v-else>{{ asksPlan(openAsk) ? PLAN_ASK : plainWords(openAsk.plain) }}</template></p>
            <UButton label="Show it" size="sm" color="neutral" variant="outline" class="flex-none" data-chat-permission-show @click="showQuestion" />
          </div>
        </div>
        <div v-if="$slots.ask" class="px-5 max-sm:px-3 [&_[data-quick-reply]]:mt-2.5" data-chat-ask><slot name="ask" /></div>
        <ChatComposer
          v-if="controls"
          ref="composer"
          :files="canExpand && conn.fileView.value ? files : undefined"
          :commands="canExpand && conn.commands.value ? conn.commands.value : null"
          :agent="{ verbatim, running, canStop: controls && (chatWelcome ? !!conn.welcome.value?.interrupt : true), said: said || pending?.said(pendingKey) || '', name: agentName, draftKey, asked: boxAsked, expand: canExpand, folder: conn.welcome.value?.cwd, noMessage: conn.noMessage.value, holdsOne: !!pending?.holds(pendingKey) }"
          data-chat-box
          @send="(text, _to, how) => send(text, how)"
          @stop="stop"
          @answer="boxAnswer"
        />
      </div>
    </div>
  </div>
</template>
