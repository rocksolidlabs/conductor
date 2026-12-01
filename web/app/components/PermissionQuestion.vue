<script setup lang="ts">
import { markHidden, markWhole } from '~/utils/hiddenMarks'
import { markValue, messageBytes, plainWords, SERVER_ROWS, SESSION_GRANT, shownInput, SKILL_GRANT, summaryLine, type ShownInput } from '~/utils/permissionInput'
import type { PermissionAnswer, TranscriptEntry } from '~/utils/protocol'
import { ReplyError } from '~/utils/reply'
import { MAX_PERMISSION_MESSAGE } from '~/utils/protocol'
import { permissionEnd, type ReadPart } from '~/utils/transcript'

/**
 * A chat's permission question (docs/plans/chat-or-terminal.md, designs 7 and 11): amber while it waits on a person. What the call
 * is in plain words and the tool that runs it; a short input (SHORT_INPUT_ROWS) drawn whole, open, as it arrives; a longer one as the
 * exact command or path in one line of the code font that opens to the whole input (a path never cut); and, below the whole input,
 * Allow once and Deny. The input is read whole (its `input` part) and drawn as text, never applied: every character a person cannot
 * see is a mark of its own (utils/hiddenMarks.ts), a line feed a line break, each line's end and the spaces left at it marked too, and
 * a line says so when a hidden one is there. An object or an array inside it is drawn member by member (PermissionValue.vue), every
 * string in it marked as a row's is. The input has no scroll of its own: it lies in the chat's. Allow once is offered only
 * once the whole input is drawn, its first row and its end have been in view, and the digest of the bytes drawn is the request's: the
 * answer carries that digest and the call, so it binds to exactly what was shown. While it waits it looks like nothing to press, and
 * one line says what it waits for. Anyone but the operator sees the question and who answers it, never a button. An answered
 * question reads its input only when its line is opened; until then its line is read out of its summary, never drawn as raw JSON.
 * A request a tool server passed on (`permissionKind` `server`) names no call: its card says who the program registered (`Tool server
 * <server> asks`, the name in the code font; `A tool server asks` where the entry keeps none)
 * and, under a line that marks them as the server's own words, the tool it claims, its message and its arguments, drawn whole from its
 * one input object as soon as it is read; Allow once and Deny, no message to the agent. Where the request offers an answer for the
 * session (`offersSession`), Allow for this chat is held to exactly what Allow once is held to, the same digest computed here.
 * Once answered, its head opens what was shown, read from the kept input: the tool, the message and the arguments whole, under
 * "It says:", whatever its summary holds; "It says:" is drawn only above the rows it marks. One refused unshown (no name kept) has
 * no fold. Allow once and Deny stand where they stand on every card; Allow for this chat is on a row of its own with its line. A
 * command's folder is drawn once: no folder row where its input's own `cwd` holds the same bytes.
 */
const props = withDefaults(
  defineProps<{
    entry: TranscriptEntry
    /** This connection is the operator's own (the welcome's `permissionAnswer`). */
    canAnswer: boolean
    /** Reads a part of an entry whole (utils/transcript.ts readPart over the connection, waiting its turn among the reads). */
    read: (seq: number, name: 'input') => Promise<ReadPart>
    answer: (a: Omit<PermissionAnswer, 't' | 'reqId'>) => Promise<boolean>
    /** Rises with each welcome of the connection: an open question whose read failed reads again. */
    epoch?: number
    /**
     * A tile of the operator's own page (its connection the operator's, the tile itself taking no answer): the request is answered where
     * the tile opens (`Open it to answer`), so no line says this viewer cannot answer.
     */
    answersElsewhere?: boolean
  }>(),
  { epoch: 0, answersElsewhere: false },
)

const open = computed(() => props.entry.state === 'open')
/** A request a tool server passed on: no call, the server's claims. */
const serverKind = computed(() => props.entry.permissionKind === 'server')
/** What the card says of an input it cannot show exactly, and of one holding characters not shown as typed: a server's is no call. */
const inexactWords = computed(() => (serverKind.value ? 'Conductor cannot show this request exactly.' : 'Conductor cannot show this call exactly.'))
const hiddenWords = computed(() => (serverKind.value ? 'This request holds characters that are not shown as typed.' : 'This call holds characters that are not shown as typed.'))
/** A deny of this request also stops the turn (the driver's own refusal is the one that does): its button says so. */
const denyStops = computed(() => !serverKind.value && props.entry.denyStopsTurn === true)
/** A deny reaches the agent with a message: only then is one asked for. What a person types never goes nowhere. */
const asksMessage = computed(() => !serverKind.value && props.entry.denyNoMessage !== true)
/** The request offers an answer for the rest of the chat's session, and lists it among its choices. */
const offersSession = computed(() => !!props.entry.offersSession && (props.entry.choices ?? []).includes('allow_session'))
const input = ref<ShownInput | null>(null)
const readError = ref('')
const opened = ref(false)
const sending = ref(false)
const said = ref('')
const message = ref('')
let reading: Promise<void> | null = null

function load(): Promise<void> {
  if (reading) return reading
  readError.value = ''
  reading = (async () => {
    try {
      const part = await props.read(props.entry.seq, 'input')
      // A part the session kept cut is not the whole input: nothing of it may be allowed.
      const shown = shownInput(props.entry, part.bytes)
      input.value = part.cut || part.total !== props.entry.inputBytes ? { ...shown, exact: false } : shown
    } catch (e) {
      readError.value = e instanceof ReplyError && e.code === 'transcript_gone' ? 'That part of the chat is no longer kept.' : inexactWords.value
    } finally {
      reading = null
    }
  })()
  return reading
}
// An open question reads its input at once (and again after a failed read, at the connection's next welcome); a closed one only
// when its line is opened.
watch(
  () => [props.entry.seq, props.entry.inputSha256, open.value] as const,
  ([, , isOpen], before) => {
    if (before && (before[0] !== props.entry.seq || before[1] !== props.entry.inputSha256)) input.value = null
    if (isOpen && !input.value) void load()
  },
  { immediate: true },
)
watch(
  () => props.epoch,
  () => {
    if (open.value && !input.value) void load()
  },
)

async function toggle() {
  if (!input.value) await load()
  const shown: ShownInput | null = input.value
  if (shown && !shown.whole) opened.value = !opened.value
}

/** A server's request once answered: its claims open from its head, not from a summary it has no line of. */
const closedServer = computed(() => serverKind.value && !open.value)
async function toggleClaims() {
  if (!input.value) await load()
  opened.value = !opened.value
}

/** The tool, the line and the rows, marked: the opened rows with each line's end and its trailing spaces marked too. */
const tool = computed(() => markHidden(props.entry.tool ?? ''))
// Before its input is read (an answered question, a link's view), the line is read out of the entry's summary, in the same form;
// never the summary's raw JSON.
const line = computed(() => markHidden(input.value ? input.value.line : summaryLine(props.entry)))
/** A path is never cut: it wraps whole. A command stays one line until opened. */
const pathLine = computed(() => props.entry.plain === 'file' || props.entry.plain === 'read')
const rows = computed(() => {
  const all = input.value?.rows ?? []
  // A server's request: its claims in the card's order, the server's name drawn in the heading instead.
  const shown = serverKind.value ? SERVER_ROWS.flatMap((k) => all.filter((r) => r.key === k)) : all
  // An object or an array is drawn member by member (PermissionValue), every string in it marked; any other value as its text.
  return shown.map((r) => {
    const tree = r.value.kind === 'object' || r.value.kind === 'array' ? markValue(r.value) : null
    return { key: markHidden(r.key), value: tree ? { pieces: [], hidden: tree.hidden } : markWhole(r.text), tree: tree?.value ?? null }
  })
})
/** The server's name as its request's input holds it (the entry's before the input is read), every hidden character marked. */
const serverName = computed(() => markHidden(input.value?.rows.find((r) => r.key === 'server')?.text ?? props.entry.server ?? ''))
/** The folder the request names, drawn as a row of its own unless its input's own `cwd` holds exactly it (the folder said once). */
const cwdSaid = computed(() => !!props.entry.cwd && (input.value?.rows ?? []).some((r) => r.key === 'cwd' && r.text === props.entry.cwd))
const cwd = computed(() => (props.entry.cwd && !cwdSaid.value ? markWhole(props.entry.cwd) : null))
const hidden = computed(() => tool.value.hidden || line.value.hidden || rows.value.some((r) => r.key.hidden || r.value.hidden) || !!cwd.value?.hidden || serverName.value.hidden)
/** A short input is drawn whole, open, as it arrives (SHORT_INPUT_ROWS): no line to open. A server's request is always drawn whole. */
const short = computed(() => !!input.value && (input.value.whole || serverKind.value))
/** The input is drawn: short, or opened by the person; an answered server's request only once its claims are opened. */
const drawn = computed(() => !!input.value && (closedServer.value ? opened.value : short.value || opened.value))
/** An answered server's request whose name is kept: its head is the fold that opens what was shown. */
const foldHead = computed(() => closedServer.value && serverName.value.pieces.length > 0)
/** The line can open: an input not read yet (a closed question's), or a long one; and it has words to open. */
const opens = computed(() => !short.value && (!!input.value || line.value.pieces.length > 0))

/**
 * The input's first row and its end have each been in view since it was drawn as it is now: an observer on the mark before its first
 * row and on the mark after its last, seen again after every open or close. Both, so that a question whose end shows while its top is
 * scrolled away does not count.
 */
const inputStart = ref<HTMLElement | null>(null)
const inputEnd = ref<HTMLElement | null>(null)
const startSeen = ref(false)
const endSeen = ref(false)
let observer: IntersectionObserver | undefined
function watchEnd() {
  startSeen.value = false
  endSeen.value = false
  observer?.disconnect()
  const start = inputStart.value
  const end = inputEnd.value
  if (!start || !end || typeof IntersectionObserver === 'undefined') return
  observer = new IntersectionObserver((seen) => {
    for (const s of seen) {
      if (!s.isIntersecting) continue
      if (s.target === start) startSeen.value = true
      if (s.target === end) endSeen.value = true
    }
  })
  observer.observe(start)
  observer.observe(end)
}
watch([opened, input, inputStart, inputEnd], () => void nextTick(watchEnd), { flush: 'post' })
onBeforeUnmount(() => observer?.disconnect())

/** The whole input is drawn (short, or opened), and its first row and its end have been in view. */
const wholeDrawn = computed(() => drawn.value && startSeen.value && endSeen.value)
const allowable = computed(() => open.value && props.canAnswer && !!props.entry.tool && !!input.value?.exact && wholeDrawn.value && !sending.value)
const end = computed(() => permissionEnd(props.entry))
/**
 * While Allow once waits on the person, one line says what it waits for: a long input not opened yet, or an input whose first row
 * and end were not both in view. None while it waits on nothing they can do (an input not shown exactly says so itself).
 */
const waiting = computed(() => {
  if (!open.value || !props.canAnswer || !input.value?.exact || allowable.value || sending.value) return ''
  if (!drawn.value) return 'Open the call above and read it whole to allow it.'
  if (!startSeen.value || !endSeen.value) return serverKind.value ? 'Read the request from its start to its end to allow it.' : 'Read the call from its start to its end to allow it.'
  return ''
})
/** A deny's message is bounded in bytes on the wire (500), whatever its script. */
const tooLong = computed(() => messageBytes(message.value.trim()) > MAX_PERMISSION_MESSAGE)

const FAILED: Record<string, string> = {
  stale_request: 'This request changed or was answered.',
  question_answered: 'This request changed or was answered.',
  not_answerer: 'Only the person who runs this server can answer.',
  moving: 'The session is moving; try again in a moment.',
  invalid: 'The message to the agent is too long.',
  not_connected: 'Not sent: the connection is down. Answer once it is back.',
  closed: 'Not sent: the connection is down. Answer once it is back.',
  no_word: 'The session did not say whether it took the answer. Look at the question before answering again.',
}

async function send(choice: 'allow_once' | 'allow_session' | 'deny') {
  if (!open.value || !props.canAnswer || sending.value) return
  // Both granting answers are held to the same checks: the whole input read, drawn and seen, its digest the request's.
  const grants = choice !== 'deny'
  if (grants && (!allowable.value || !input.value)) return
  if (choice === 'allow_session' && !offersSession.value) return
  if (choice === 'deny' && asksMessage.value && tooLong.value) return
  sending.value = true
  said.value = ''
  const words = asksMessage.value ? message.value.trim() : ''
  try {
    await props.answer({
      question: props.entry.question ?? '',
      call: props.entry.call ?? '',
      // An allow carries the digest of the bytes drawn (equal to the request's, or it is not offered); a deny the request's own.
      sha256: grants ? input.value!.digest : (props.entry.inputSha256 ?? ''),
      choice,
      ...(choice === 'deny' && words ? { message: words } : {}),
    })
  } catch (e) {
    said.value = (e instanceof ReplyError && FAILED[e.code]) || 'The answer was not sent.'
  } finally {
    sending.value = false
  }
}
</script>

<template>
  <section
    class="flex flex-col gap-2.5 rounded-lg border px-3.5 py-3"
    :class="open ? 'border-warning bg-warning/10' : 'border-default bg-elevated/40'"
    data-permission-question
    :data-permission-state="entry.state"
    :data-question="entry.question"
    :data-input-end-seen="endSeen || undefined"
  >
    <component
      :is="foldHead ? 'button' : 'div'"
      :type="foldHead ? 'button' : undefined"
      class="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1"
      :class="foldHead && 'self-start text-left'"
      :aria-expanded="foldHead ? opened : undefined"
      :data-permission-claims-opens="foldHead || undefined"
      @click="foldHead && toggleClaims()"
    >
      <span v-if="open" class="size-2 flex-none rounded-full bg-warning" aria-hidden="true" />
      <UIcon v-if="foldHead" :name="opened ? 'i-lucide-chevron-down' : 'i-lucide-chevron-right'" class="-mx-0.5 size-3.5 flex-none text-muted" aria-hidden="true" />
      <!-- A server's request: who the program registered, as fact. Its tool is the server's claim, drawn below with its words. -->
      <h3 v-if="serverKind && serverName.pieces.length" class="min-w-0 text-sm font-semibold text-highlighted" data-permission-words data-permission-server>Tool server <code class="break-all [overflow-wrap:anywhere] font-mono font-medium"><MarkedText :pieces="serverName.pieces" /></code> asks</h3>
      <h3 v-else-if="serverKind" class="text-sm font-semibold text-highlighted" data-permission-words data-permission-server>A tool server asks</h3>
      <h3 v-else class="text-sm font-semibold text-highlighted" data-permission-words>{{ plainWords(entry.plain) }}</h3>
      <!-- The tool that runs it, always: the digest binds it, so it is read before Allow once. -->
      <code v-if="!serverKind" class="min-w-0 break-all [overflow-wrap:anywhere] font-mono text-xs text-muted" data-permission-tool><MarkedText :pieces="tool.pieces" /></code>
    </component>

    <!-- The one line of a long input (or of one not read yet): the exact command or path, opening to the whole input. A path wraps
         whole; a command is one line until opened. Drawn as text: a hidden character is a mark. A short input has none: it is drawn
         whole below, at once. -->
    <component
      :is="opens ? 'button' : 'div'"
      v-if="!short && line.pieces.length"
      :type="opens ? 'button' : undefined"
      class="flex min-w-0 items-start gap-1.5 rounded-md bg-default px-2.5 py-1.5 text-left font-mono text-xs text-default ring-1 ring-default"
      :aria-expanded="opens ? opened : undefined"
      data-mono="command"
      data-permission-line
      :data-permission-line-opens="opens || undefined"
      @click="opens && toggle()"
    >
      <UIcon v-if="opens" :name="opened ? 'i-lucide-chevron-down' : 'i-lucide-chevron-right'" class="mt-0.5 size-3.5 flex-none text-muted" aria-hidden="true" />
      <span class="min-w-0 flex-1" :class="pathLine ? 'break-all whitespace-break-spaces [overflow-wrap:anywhere]' : 'truncate whitespace-pre'" data-permission-line-text><MarkedText :pieces="line.pieces" :breaks="false" /></span>
    </component>

    <!-- The whole input, short (at once) or opened, in the chat's own scroll (no scroll of its own): each field's name and its value
         as text, line feeds as breaks, each line's end and the spaces left at it marked, every hidden character marked; a mark before
         its first row and one after its last, which Allow once waits to have seen. -->
    <!-- The mark over the server's own words, drawn only above the rows it marks. -->
    <p v-if="serverKind && drawn" class="text-xs text-muted" data-permission-claims>It says:</p>
    <span ref="inputStart" class="-mb-2.5 block h-px" aria-hidden="true" data-permission-input-start />
    <dl v-if="drawn && input" data-mono="command" class="flex flex-col gap-1.5 rounded-md bg-default px-2.5 py-2 font-mono text-xs ring-1 ring-default" data-permission-whole :data-permission-short="short || undefined">
      <div v-if="cwd" class="flex flex-col gap-0.5" data-permission-cwd>
        <dt class="text-muted">folder</dt>
        <dd class="break-all whitespace-break-spaces [overflow-wrap:anywhere]"><MarkedText :pieces="cwd.pieces" /></dd>
      </div>
      <div v-for="(r, n) in rows" :key="n" class="flex flex-col gap-0.5" data-permission-row>
        <dt v-if="r.key.pieces.length" class="break-all whitespace-break-spaces [overflow-wrap:anywhere] text-muted"><MarkedText :pieces="r.key.pieces" /></dt>
        <dd v-if="r.tree" class="min-w-0" data-permission-nested><PermissionValue :value="r.tree" /></dd>
        <dd v-else class="break-all whitespace-break-spaces [overflow-wrap:anywhere]"><MarkedText :pieces="r.value.pieces" /></dd>
      </div>
    </dl>
    <!-- The input's end: Allow once waits until this, and the mark before its first row, have been in view. -->
    <span ref="inputEnd" class="-mt-2.5 block h-px" aria-hidden="true" data-permission-input-end />

    <p v-if="entry.plain === 'skill' && open" class="text-xs text-default" data-permission-skill-grant>{{ SKILL_GRANT }}</p>
    <p v-if="hidden" class="text-xs font-medium text-default" data-permission-hidden>{{ hiddenWords }}</p>
    <p v-if="readError && (open || opened)" class="text-xs text-muted" data-permission-unread>{{ readError }}</p>
    <p v-else-if="input && !input.exact && open" class="text-xs text-muted" data-permission-inexact>{{ inexactWords }}</p>

    <template v-if="open">
      <template v-if="canAnswer">
        <UInput v-if="asksMessage" v-model="message" size="sm" placeholder="Why you deny, for the agent (optional)" aria-label="What the agent is told with a deny" class="w-full" data-permission-message />
        <p v-if="asksMessage && tooLong" class="text-xs text-muted" data-permission-message-long>The message to the agent is too long: it takes at most 500 bytes.</p>
        <div class="flex flex-wrap items-center gap-2" data-permission-buttons>
          <!-- Waiting, Allow once has the neutral look of a control that cannot be pressed, never the action's colour dimmed. -->
          <UButton :label="serverKind ? 'Allow' : 'Allow once'" size="sm" :color="allowable ? 'warning' : 'neutral'" :variant="allowable ? 'solid' : 'outline'" :disabled="!allowable" :loading="sending" :data-permission-waiting="!allowable || undefined" data-permission-allow @click="send('allow_once')" />
          <UButton :label="denyStops ? 'Deny and stop turn' : 'Deny'" size="sm" color="neutral" variant="outline" :disabled="sending || (asksMessage && tooLong)" data-permission-deny @click="send('deny')" />
        </div>
        <!-- The third answer on a row of its own, its line beside it (below it where the row is narrow): Deny stays second. Held to
             exactly what Allow once is held to. -->
        <div v-if="offersSession" class="flex flex-wrap items-center gap-x-2 gap-y-1" data-permission-session-row>
          <UButton label="Allow for this chat" size="sm" color="neutral" variant="outline" :disabled="!allowable" :data-permission-waiting="!allowable || undefined" data-permission-allow-session @click="send('allow_session')" />
          <p class="min-w-0 flex-1 basis-60 text-xs text-muted" data-permission-session-grant>{{ SESSION_GRANT }}</p>
        </div>
        <p v-if="waiting" class="text-xs text-muted" data-permission-waiting-line>{{ waiting }}</p>
      </template>
      <!-- A viewer who cannot answer anywhere (a link's page) is told so; the operator's own tile is answered where it opens. -->
      <p v-else-if="!answersElsewhere" class="text-xs text-muted" data-permission-operator-only>Only the person who runs this server can answer.</p>
    </template>
    <p v-else class="text-xs text-muted" data-permission-end>{{ end }}</p>
    <p v-if="said" class="text-xs text-error" role="status" data-permission-said>{{ said }}</p>
  </section>
</template>
