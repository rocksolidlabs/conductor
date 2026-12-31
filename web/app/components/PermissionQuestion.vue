<script setup lang="ts">
import { CardLeafView, CardWhole } from '~/utils/cardNodes'
import { CardReads, headJSON, parseCard, parseHead, type Card, type CardBox, type CardLeaf, type CardNode, type LeafKind, type ReadAt } from '~/utils/cardTree'
import { messageBytes, PERMISSION_FAILED, plainWords, SESSION_GRANT, SKILL_GRANT } from '~/utils/permissionInput'
import type { PermissionAnswer, TranscriptEntry } from '~/utils/protocol'
import { ReplyError } from '~/utils/reply'
import { MAX_PERMISSION_MESSAGE } from '~/utils/protocol'
import { OWN_ANSWER_LINE, permissionEnd } from '~/utils/transcript'

/**
 * A chat's permission question (docs/plans/chat-or-terminal.md, designs 7 and 11): amber while it waits on a person. Its card is the
 * text the session made (utils/cardTree.ts), drawn as it is and nothing else in its stretch (`data-card-text`): the entry's head (the
 * call in plain words and the tool that runs it, or the tool server that asks; the one line) until its card part is read, then the
 * card: a short input drawn whole, open, as it arrives; a longer one as its one line in the code font that opens to the whole input
 * (a path never cut); a tool server's words under "It says:". Every character a person cannot see is a mark the session made, a line
 * feed a line break, a value's line ends and the spaces left at them marked; a line says so when a hidden one is there. The input has
 * no scroll of its own: it lies in the chat's. Allow once is offered only once the card was read whole and strictly under this
 * connection's welcome (its digest computed here the entry's, its header naming the entry's input digest and head), the whole input
 * is drawn, and its first row and its end have been in view: the answer carries both digests, so it binds to exactly what was shown.
 * A new welcome reads the card again before Allow once is offered. While it waits it looks like nothing to press, and one line says
 * what it waits for. Anyone but the operator sees the question and who answers it, never a button. An answered question reads its
 * card only when its line, or a tool server's head, is opened. Where the request offers an answer for the session (`offersSession`),
 * Allow for this chat is held to exactly what Allow once is held to. Allow once and Deny stand where they stand on every card; Allow
 * for this chat is on a row of its own with its line. An entry with no head and no card says only that the call cannot be shown
 * exactly.
 */
const props = withDefaults(
  defineProps<{
    entry: TranscriptEntry
    /** This connection is the operator's own (the welcome's `permissionAnswer`). */
    canAnswer: boolean
    /** Reads the entry's card part whole and strictly (utils/cardTree.ts readCard over the connection, waiting its turn among the reads). */
    readCard: (seq: number) => Promise<Uint8Array>
    answer: (a: Omit<PermissionAnswer, 't' | 'reqId'>) => Promise<boolean>
    /** Rises with each welcome of the connection: an open question reads its card again before it may be allowed. */
    epoch?: number
    /**
     * A tile of the operator's own page (its connection the operator's, the tile itself taking no answer): the request is answered where
     * the tile opens (`Open it to answer`), so no line says this viewer cannot answer.
     */
    answersElsewhere?: boolean
  }>(),
  { epoch: 0, answersElsewhere: false },
)
/** The card grows with no entry coming: its input was read, or its reason came, and is drawn next (ChatView's drawing). */
const emit = defineEmits<{ drawing: []; answered: [] }>()
/** An answer given here, once it is over (ChatView's goOn). */
const root = useTemplateRef<HTMLElement>('root')
const mine = useOwnAnswer(() => root.value, () => props.entry, () => emit('answered'))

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
/** The card read and judged (utils/cardTree.ts parseCard), and what its last read ran under. */
const card = shallowRef<Card | null>(null)
const cardAt = shallowRef<ReadAt | null>(null)
/** A card read that is not one the page draws or allows: nothing of it is drawn. */
const refused = ref(false)
const readError = ref('')
const opened = ref(false)
const sending = ref(false)
const said = ref('')
const message = ref('')
const reads = new CardReads()
let reading: { at: ReadAt; ticket: number; done: Promise<void> } | null = null

/** What a read begun now runs under: this welcome, this entry, its card's digest. */
const now = (): ReadAt => ({ epoch: props.epoch, seq: props.entry.seq, sha256: props.entry.cardSha256 ?? '' })
const sameAt = (a: ReadAt, b: ReadAt) => a.epoch === b.epoch && a.seq === b.seq && a.sha256 === b.sha256

function load(): Promise<void> {
  const at = now()
  if (reading && sameAt(reading.at, at)) return reading.done
  if (!at.sha256) return Promise.resolve()
  readError.value = ''
  const ticket = reads.begin()
  const done = (async () => {
    try {
      const bytes = await props.readCard(at.seq)
      // A completion for a read begun under another welcome or entry, or for one a later read replaced, is dropped.
      if (!reads.takes(ticket, at, now())) return
      const got = parseCard(bytes, props.entry)
      if (!got) {
        card.value = null
        cardAt.value = null
        refused.value = true
        return
      }
      // The same card read again keeps what is drawn of it, and what was seen of it.
      const before = card.value
      if (card.value?.sha256 !== got.sha256) card.value = got
      cardAt.value = at
      refused.value = false
      if (card.value !== before && open.value) emit('drawing')
    } catch (e) {
      if (!reads.takes(ticket, at, now())) return
      readError.value = e instanceof ReplyError && e.code === 'transcript_gone' ? 'That part of the chat is no longer kept.' : inexactWords.value
    } finally {
      if (reading?.ticket === ticket) reading = null
    }
  })()
  reading = { at, ticket, done }
  return done
}
// An open question reads its card at once, and again at each welcome of the connection; a closed one only when its line is opened.
// Another entry, or another card of it, discards what was read.
watch(
  () => [props.entry.seq, props.entry.cardSha256, props.entry.inputSha256, open.value] as const,
  ([seq, sha, input, isOpen], before) => {
    if (before && (before[0] !== seq || before[1] !== sha || before[2] !== input)) {
      reads.drop()
      reading = null
      card.value = null
      cardAt.value = null
      refused.value = false
      readError.value = ''
    }
    if (isOpen && !card.value) void load()
  },
  { immediate: true },
)
watch(
  () => props.epoch,
  () => {
    if (open.value) void load()
  },
)

async function toggle() {
  if (!card.value) await load()
  if (card.value && !card.value.short) opened.value = !opened.value
}

/** A server's request once answered: its claims open from its head, not from a line it has none of. */
const closedServer = computed(() => serverKind.value && !open.value)
async function toggleClaims() {
  if (!card.value) await load()
  opened.value = !opened.value
}

/** The entry's head as the session made it; null where it carries none the page reads. */
const entryHead = computed(() => (props.entry.head === undefined ? null : parseHead(props.entry.head)))
/** What the card draws at its top: the card's nodes once read, else the entry's head. */
const top = computed<CardNode[]>(() => card.value?.nodes ?? entryHead.value?.leaves ?? [])
const leafOf = (kind: LeafKind) => (top.value.find((n) => 'leaf' in n && n.leaf === kind) as CardLeaf | undefined) ?? null
const askLeaf = computed(() => leafOf('ask'))
const toolLeaf = computed(() => leafOf('tool'))
const serverLeaf = computed(() => leafOf('server'))
const lineLeaf = computed(() => leafOf('line'))
/** "It says:", over a tool server's words. */
const claimsLeaf = computed(() => leafOf('label'))
const whole = computed(() => (card.value?.nodes.find((n) => 'box' in n && n.box === 'whole') as CardBox | undefined) ?? null)
/** A head to draw: the card's, or the entry's. */
const headShown = computed(() => top.value.length > 0)
/** A tool server's head that names its server (in the code font). */
const serverNamed = computed(() => !!serverLeaf.value?.atoms.some((a) => a.t === 'code'))
const hidden = computed(() => card.value?.hidden ?? entryHead.value?.hidden ?? false)
/** A path is never cut: it wraps whole. A command stays one line until opened. */
const pathLine = computed(() => props.entry.plain === 'file' || props.entry.plain === 'read')
/** A short input is drawn whole, open, as it arrives: no line to open. A server's request is always drawn whole. */
const short = computed(() => !!card.value?.short)
/** The input is drawn: short, or opened by the person; an answered server's request only once its claims are opened. */
const drawn = computed(() => !!whole.value && (closedServer.value ? opened.value : short.value || opened.value))
/** An answered server's request whose name is kept and whose card is kept: its head is the fold that opens what was shown. */
const foldHead = computed(() => closedServer.value && serverNamed.value && !!props.entry.cardSha256)
/** The line opens the whole input: a long one, of a request that has a card. */
const opens = computed(() => !short.value && !!props.entry.cardSha256)
/**
 * The card read is the entry's now: its digest, the input's digest and the head its header names are the entry's. A card read under
 * this welcome is fresh: a new welcome reads it again before it may be allowed.
 */
const cardMatches = computed(() => {
  const c = card.value
  const e = props.entry
  if (!c || c.sha256 !== e.cardSha256 || c.inputSha256 !== e.inputSha256) return false
  return e.head === undefined || (!!entryHead.value && headJSON(e.head) === c.headJSON)
})
const fresh = computed(() => !!cardAt.value && sameAt(cardAt.value, now()))
/** The card cannot be shown exactly: a request with no card, or a card read that is not the entry's. */
const inexact = computed(() => !props.entry.cardSha256 || refused.value || (!!card.value && !cardMatches.value))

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
watch([opened, card, inputStart, inputEnd], () => void nextTick(watchEnd), { flush: 'post' })
onBeforeUnmount(() => observer?.disconnect())

/** The whole input is drawn (short, or opened), and its first row and its end have been in view. */
const wholeDrawn = computed(() => drawn.value && startSeen.value && endSeen.value)
const allowable = computed(() => open.value && props.canAnswer && !!props.entry.tool && cardMatches.value && fresh.value && wholeDrawn.value && !sending.value)
const end = computed(() => permissionEnd(props.entry))
const typed = useTypedAnswers()
/** The reason this tab denied it with, once it was taken: nobody else is shown it, and the session keeps none. */
const reason = computed(() => (props.entry.state === 'denied' ? typed.of(props.entry.question ?? '') : ''))
/**
 * While Allow once waits on the person, one line says what it waits for: a long input not opened yet, or an input whose first row
 * and end were not both in view. None while it waits on nothing they can do (an input not shown exactly says so itself).
 */
const waiting = computed(() => {
  if (!open.value || !props.canAnswer || !cardMatches.value || allowable.value || sending.value) return ''
  if (!drawn.value) return 'Open the call above and read it whole to allow it.'
  if (!startSeen.value || !endSeen.value) return serverKind.value ? 'Read the request from its start to its end to allow it.' : 'Read the call from its start to its end to allow it.'
  return ''
})
/** A deny's message is bounded in bytes on the wire (500), whatever its script. */
const tooLong = computed(() => messageBytes(message.value.trim()) > MAX_PERMISSION_MESSAGE)

async function send(choice: 'allow_once' | 'allow_session' | 'deny') {
  if (!open.value || !props.canAnswer || sending.value) return
  // Both granting answers are held to the same checks: the card read whole under this welcome, the entry's, drawn and seen.
  const grants = choice !== 'deny'
  const shown = cardMatches.value ? card.value : null
  if (grants && (!allowable.value || !shown)) return
  if (choice === 'allow_session' && !offersSession.value) return
  if (choice === 'deny' && asksMessage.value && tooLong.value) return
  sending.value = true
  said.value = ''
  const words = asksMessage.value ? message.value.trim() : ''
  mine.given()
  try {
    await props.answer({
      question: props.entry.question ?? '',
      call: props.entry.call ?? '',
      // Both digests: the input's the card's header names (the entry's, or it is not offered), and the card's computed here over the
      // bytes drawn. A deny names the card where the page holds the entry's, else none.
      sha256: shown ? shown.inputSha256 : (props.entry.inputSha256 ?? ''),
      ...(shown ? { cardSha256: shown.sha256 } : {}),
      choice,
      ...(choice === 'deny' && words ? { message: words } : {}),
    })
    if (choice === 'deny' && words) {
      typed.remember(props.entry.question, words)
      // Its card drawn closed already: it grows by the reason. Otherwise the reason is drawn with the entry's end.
      if (!open.value) emit('drawing')
    }
    mine.took()
  } catch (e) {
    said.value = (e instanceof ReplyError && PERMISSION_FAILED[e.code]) || 'The answer was not sent.'
  } finally {
    sending.value = false
  }
}
</script>

<template>
  <section
    ref="root"
    class="flex flex-col gap-2.5 rounded-lg border px-3.5 py-3"
    :class="open ? 'border-warning bg-warning/10' : 'border-default bg-elevated/40'"
    data-permission-question
    :data-permission-state="entry.state"
    :data-question="entry.question"
    :data-input-end-seen="endSeen || undefined"
  >
    <!-- An entry whose head did not come: the question's place in the page's fixed words until its card is read. -->
    <div v-if="!headShown && entry.cardSha256" class="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
      <span v-if="open" class="size-2 flex-none rounded-full bg-warning" aria-hidden="true" />
      <h3 class="text-sm font-semibold text-highlighted" data-permission-words :data-permission-server="serverKind || undefined">{{ serverKind ? 'A tool server asks' : plainWords(entry.plain) }}</h3>
    </div>
    <!-- The card's stretch: the text the session made and nothing else (utils/cardNodes.ts draws each leaf and box). -->
    <div class="contents" data-card-text>
      <component
        :is="foldHead ? 'button' : 'div'"
        v-if="headShown"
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
        <CardLeafView v-if="serverLeaf" :leaf="serverLeaf" tag="h3" class="text-sm font-semibold text-highlighted" :class="serverNamed && 'min-w-0'" data-permission-words data-permission-server />
        <CardLeafView v-if="askLeaf" :leaf="askLeaf" tag="h3" class="text-sm font-semibold text-highlighted" data-permission-words />
        <!-- The tool that runs it, always: the digest binds it, so it is read before Allow once. -->
        <CardLeafView v-if="toolLeaf" :leaf="toolLeaf" tag="code" class="min-w-0 break-all [overflow-wrap:anywhere] font-mono text-xs text-muted" data-mono="id" data-permission-tool />
      </component>

      <!-- The one line of a long input (or of one not read yet): the exact command or path, opening to the whole input. A path wraps
           whole; a command is one line until opened. A short input has none: it is drawn whole below, at once. -->
      <component
        :is="opens ? 'button' : 'div'"
        v-if="!short && lineLeaf"
        :type="opens ? 'button' : undefined"
        class="flex min-w-0 items-start gap-1.5 rounded-md bg-default px-2.5 py-1.5 text-left font-mono text-xs text-default ring-1 ring-default"
        :aria-expanded="opens ? opened : undefined"
        data-mono="command"
        data-permission-line
        :data-permission-line-opens="opens || undefined"
        @click="opens && toggle()"
      >
        <UIcon v-if="opens" :name="opened ? 'i-lucide-chevron-down' : 'i-lucide-chevron-right'" class="mt-0.5 size-3.5 flex-none text-muted" aria-hidden="true" />
        <CardLeafView :leaf="lineLeaf" class="min-w-0 flex-1" :class="pathLine ? 'break-all whitespace-break-spaces [overflow-wrap:anywhere]' : 'truncate whitespace-pre'" data-permission-line-text />
      </component>

      <!-- The whole input, short (at once) or opened, in the chat's own scroll (no scroll of its own); "It says:" over a tool server's
           words, drawn only above the rows it marks; a mark before its first row and one after its last, which Allow once waits to
           have seen. -->
      <CardLeafView v-if="claimsLeaf && drawn" :leaf="claimsLeaf" tag="p" class="text-xs text-muted" data-permission-claims />
      <span ref="inputStart" class="-mb-2.5 block h-px" aria-hidden="true" data-permission-input-start />
      <CardWhole v-if="drawn && whole" :whole="whole" :short="short" />
      <!-- The input's end: Allow once waits until this, and the mark before its first row, have been in view. -->
      <span ref="inputEnd" class="-mt-2.5 block h-px" aria-hidden="true" data-permission-input-end />
    </div>

    <p v-if="entry.plain === 'skill' && open" class="text-xs text-default" data-permission-skill-grant>{{ SKILL_GRANT }}</p>
    <p v-if="hidden" class="text-xs font-medium text-default" data-permission-hidden>{{ hiddenWords }}</p>
    <p v-if="readError && (open || opened)" class="text-xs text-muted" data-permission-unread>{{ readError }}</p>
    <p v-else-if="inexact && open" class="text-xs text-muted" data-permission-inexact>{{ inexactWords }}</p>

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
    <template v-else>
      <p class="text-xs text-muted" data-permission-end>{{ end }}</p>
      <template v-if="reason">
        <p class="text-sm break-words whitespace-pre-wrap text-highlighted" data-permission-reason>{{ reason }}</p>
        <p class="text-[11px] text-muted">{{ OWN_ANSWER_LINE }}</p>
      </template>
    </template>
    <p v-if="said" class="text-xs text-error" role="status" data-permission-said>{{ said }}</p>
  </section>
</template>
