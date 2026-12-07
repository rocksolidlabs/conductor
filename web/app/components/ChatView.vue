<script setup lang="ts">
import type { SessionConnection } from '~/composables/useSessionConnection'
import type { PermissionAnswer, TranscriptEntry, TranscriptPartName, TranscriptRequest } from '~/utils/protocol'
import { ReplyError, type ReplyTaken } from '~/utils/reply'
import { answerOf, atChatEnd, chatBlocks, limitReads, OWN_ANSWER_LINE, permissionFoot, promptLine, promptSigner, promptText, readPart, stepsLine, type ChatTurn } from '~/utils/transcript'
import { MAX_TRANSCRIPT_IN_FLIGHT } from '~/utils/protocol'
import { plainWords } from '~/utils/permissionInput'
import { readCard } from '~/utils/cardTree'
import { holdCardCopy } from '~/utils/cardCopy'
import { fromFolder } from '~/utils/chatBoxMenu'
import { avatarTone } from '~/utils/avatar'
import { initials } from '~/utils/sessions'
import { askAgainText, CODE_COLOURS, CodeColours, replyText, replyTurn } from '~/utils/chatCode'
import { chatWidthClasses } from '~/utils/chatWidth'
import { MESSAGE_FAILED, shownLine, type PendingLines } from '~/utils/pendingLine'
import { UNCONFIRMED_LINE } from '~/utils/transcript'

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
/** The name this page signs its lines with (its hello's), for the first line's row. */
const you = useIdentity().name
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

// The chat's reads wait their turn among the connection's MAX_TRANSCRIPT_IN_FLIGHT, never refused for it.
const get = limitReads((req: TranscriptRequest) => conn.transcriptGet(req), MAX_TRANSCRIPT_IN_FLIGHT)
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
  props.pending?.unsay(props.pendingKey)
  // While the chat starts, a line is the session's first: kept to go once the chat is ready (a second is held in the box).
  if (opening.value) {
    props.pending?.put(props.pendingKey, text, how?.own === true)
    return
  }
  // Only the person's own line, and only where the server said so: anything else goes as written.
  const expand = canExpand.value && how?.own === true
  try {
    await going(() => conn.submitAcked(text, expand ? { expand: true } : {}))
  } catch (e) {
    // The owner's no is the truth: the line comes back into the box, in the owner's words.
    if (e instanceof ReplyError && e.code === 'not_sent') {
      said.value = e.message || 'Not sent.'
      how?.back(text)
      return
    }
    // A message not acknowledged in time is shown by its entry ("Sent, not yet confirmed."); every other refusal in the owner's words.
    if (e instanceof ReplyError && (e.code === 'no_word' || e.code === 'unconfirmed')) return
    said.value = (e instanceof ReplyError && MESSAGE_FAILED[e.code]) || 'The message was not sent.'
  }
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
const answer = (a: Omit<PermissionAnswer, 't' | 'reqId'>) => going(() => conn.permissionAnswer(a))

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
watch(
  () => conn.transcriptVersion.value,
  () => {
    const el = scroller.value
    // A tile has no scroll of its own to leave the end by: it always shows the end.
    if (el && !props.tile && !atChatEnd(el)) return
    void nextTick(() => {
      const box = scroller.value
      if (box) box.scrollTop = box.scrollHeight
    })
  },
  { flush: 'pre' },
)

/** The oldest open permission question, brought into view (the reply bar's "Answer it in the chat."). */
function showQuestion() {
  const q = scroller.value?.querySelector<HTMLElement>('[data-permission-question][data-permission-state="open"]')
  q?.scrollIntoView({ block: 'center', behavior: 'smooth' })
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
  askAway.value = r.bottom <= s.top || r.top >= s.bottom
}
watch(
  () => conn.transcriptVersion.value,
  () => void nextTick(measureAway),
  { flush: 'post' },
)
let sized: ResizeObserver | undefined
onMounted(() => {
  if (typeof ResizeObserver === 'undefined' || !scroller.value) return
  sized = new ResizeObserver(() => measureAway())
  sized.observe(scroller.value)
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
const keysAnswer = computed(() => !!props.asked && (props.asked.choices || !props.asked.reply))
// A first line already written (the launch's task) leaves the cursor where it is.
function takeCursor() {
  if (!controls.value || keysAnswer.value || typeof document === 'undefined' || props.pending?.holds(props.pendingKey)) return
  const el = document.activeElement
  if (!el || el === document.body) composer.value?.focus()
}
onMounted(() =>
  void nextTick(() => {
    if (props.tile && scroller.value) scroller.value.scrollTop = scroller.value.scrollHeight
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
              <PermissionQuestion v-else :entry="it.entry" :can-answer="canAnswer" :answers-elsewhere="answersElsewhere" :read-card="cardOf" :answer="answer" :epoch="epoch" />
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
                  <PermissionQuestion v-else :entry="it.entry" :can-answer="canAnswer" :answers-elsewhere="answersElsewhere" :read-card="cardOf" :answer="answer" :epoch="epoch" />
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
        <article v-if="firstLine" class="relative flex gap-3 rounded-lg bg-elevated/50 px-2.5 py-3" data-chat-pending :data-pending-state="firstLine.state">
          <span v-if="you" class="grid size-6 flex-none place-items-center rounded-full text-[10px] font-semibold select-none max-sm:absolute max-sm:top-3 max-sm:left-2.5" :class="avatarTone(you)" aria-hidden="true">{{ initials(you) }}</span>
          <span v-else class="grid size-6 flex-none place-items-center rounded-full bg-accented text-muted max-sm:absolute max-sm:top-3 max-sm:left-2.5" aria-hidden="true"><UIcon name="i-lucide-user" class="size-3.5" /></span>
          <div class="flex min-w-0 flex-1 flex-col gap-0.5">
            <span v-if="you" class="flex items-center gap-1 text-xs font-semibold text-muted max-sm:min-h-6 max-sm:pl-8"><bdi class="min-w-0 truncate" data-chat-pending-name>{{ you }}</bdi></span>
            <span v-else class="min-h-6 sm:hidden" aria-hidden="true" />
            <p class="max-w-[76ch] text-sm whitespace-pre-wrap break-words text-highlighted" data-chat-pending-text>{{ firstLine.text }}</p>
            <span v-if="firstLine.state === 'uncertain'" class="text-[11px] text-muted" data-chat-prompt-line>{{ UNCONFIRMED_LINE }}</span>
          </div>
        </article>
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
            <p class="min-w-0 flex-1 break-words text-sm text-default"><span class="font-semibold">{{ agentName || 'The agent' }} asks:</span> {{ plainWords(openAsk.plain) }}</p>
            <UButton label="Show it" size="sm" color="neutral" variant="outline" class="flex-none" data-chat-permission-show @click="showQuestion" />
          </div>
        </div>
        <div v-if="$slots.ask" class="px-5 max-sm:px-3 [&_[data-quick-reply]]:mt-2.5" data-chat-ask><slot name="ask" /></div>
        <ChatComposer
          v-if="controls"
          ref="composer"
          :files="canExpand && conn.fileView.value ? files : undefined"
          :commands="canExpand && conn.commands.value ? conn.commands.value : null"
          :agent="{ verbatim, running, canStop: controls && (chatWelcome ? !!conn.welcome.value?.interrupt : true), said: said || pending?.said(pendingKey) || '', name: agentName, draftKey, asked, expand: canExpand, folder: conn.welcome.value?.cwd, noMessage: conn.noMessage.value, holdsOne: !!pending?.holds(pendingKey) }"
          data-chat-box
          @send="(text, _to, how) => send(text, how)"
          @stop="stop"
          @answer="(text, question, taken) => emit('reply', text, question, taken)"
        />
      </div>
    </div>
  </div>
</template>
