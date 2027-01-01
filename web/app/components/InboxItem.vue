<script setup lang="ts">
import type { ReplyTaken } from '~/utils/reply'
import { briefLine, inboxKindWords, itemTimeWords, ticketOf, type DeliveryStep, type InboxAction, type InboxItem } from '~/utils/inbox'
import type { LaneEvidence } from '~/utils/transport/decide'

/**
 * One item of the decision page, whole (docs/plans/decision-inbox.md, PR-2): its brief (Brakeman's card, named as Brakeman's, or
 * Conductor's own line), the question whole, the choices from the live record each with exactly what it authorizes, the
 * recommendation and its uncertainty from Brakeman's card alone ("No recommendation" otherwise: Conductor recommends nothing), what
 * is blocked, who answers and whom a router named, the evidence folded, the actions, and after an action its four steps. The card
 * acts through its parent (`act`): the workbench's page through each operation's route, a decision link's page through its lane
 * (MB0's PR-7). The answers, and the question some of them ask first, are BoardAnswers'. Its routes come from `routeOf`.
 *
 * A DR1 record (`decision`, docs/plans/decision-inbox.md PR-4) is drawn by DR1's own card in the `record` slot (DecisionCard: the
 * question, the alternatives, the recommendation, the evidence it cites, the four states, the history; DecisionRespond on the
 * workbench: the controls by its type), the inbox's brief, what waits and its own evidence around it, and nothing of the record twice:
 * no question, choices, answerer or steps of the inbox's, and none of the evidence the card draws (`drawn`).
 *
 * A plan of one builder and one checker (`item.plan`, #1358) is the whole decision and little else: a link to its ticket, what counts as
 * done, who builds and who checks (with Brakeman's brief about it under them, when there is one), the Yolo warning when Yolo is on, and the button, which approves and starts in one press. Why its run
 * could not start stays in view; the audit trail (who answers, what waits, each action's fine print, the receipts, the evidence) is
 * under Details.
 *
 * One card is one item: the page keys it by the item's ref, so a typed line, a comment's draft or a question asked first never
 * carries over to another item, and every action it emits names the item it was drawn for (the page acts on that item or on none).
 */
const props = defineProps<{
  item: InboxItem
  /** The page's clock: the heading's time follows it. */
  now: number
  routeOf: (ref: string) => string | null
  /** This browser's latest action's steps on the item, when it acted: shown before the item's own. */
  delivery?: readonly DeliveryStep[]
  /** The label of this item's action under way, if any (another item's never shows here). */
  busy?: string
  /** Why this item's last action was refused (or not sent), in words; for a question, where it can still be answered. */
  refusal?: string
  /** The words of an action whose outcome nobody confirmed (sent, and no word will come), with a way to read again; none otherwise. */
  unknown?: string
  /** The board has just appeared or changed: its answers take no press (BoardAnswers). */
  resting?: boolean
  /** Its answers show the number keys that press them (BoardAnswers). */
  numbers?: boolean
  /** The subject Ask Brakeman asks Brakeman to explain, at once (the page sends it: `ask`), when the server has Brakeman. */
  askBrakeman?: string
  /** Whether that ask is on its way. */
  askingBrakeman?: boolean
  /** The question Accept anyway and Cancel ask, the run page's (useTaskCommands.question). */
  confirmQuestion?: (a: InboxAction) => { title: string; detail: string }
  /** A decision link's page (the join page's Needs you tab): an evidence entry read through the link's lane. */
  readEvidence?: (evidence: string) => Promise<LaneEvidence>
  /** A decision link's page: a session's terminal, one tab away, in place of the workbench's route. */
  openTerminal?: (ref: string) => void
  /** Comment on the ticket is not offered: a decision link has no comment operation (the workbench's page offers it). */
  noComments?: boolean
  /** A DR1 record's evidence refs its card draws (its request's): left out of the inbox's evidence, never drawn twice. */
  drawn?: readonly string[]
  /**
   * A DR1 record's card is drawn in the `record` slot: its question heads the item. Until it is (the record still read, or its read
   * failed) the item's own title, the question as the server words it, heads the item, so the question is never shown nowhere.
   */
  recordShown?: boolean
}>()
const emit = defineEmits<{ act: [ref: string, action: InboxAction, text?: string, taken?: ReplyTaken]; comment: [ref: string, ticket: string, text: string, taken: (sent: boolean) => void]; reread: []; ask: [subject: string] }>()

const brakeman = computed(() => props.item.briefBy === 'brakeman')
/** The heading's time: waiting while the item is open, when it was answered once it is not (itemTimeWords). */
const timeWords = computed(() => itemTimeWords(props.item, props.now))
/** A DR1 record: its record, alternatives, controls and four states are DR1's card's (the `record` slot). */
const durable = computed(() => props.item.kind === 'decision')
const evidence = computed(() => (props.drawn?.length ? (props.item.evidence ?? []).filter((e) => !props.drawn!.includes(e.ref)) : (props.item.evidence ?? [])))
const steps = computed(() => (props.delivery?.length ? props.delivery : props.item.delivery) ?? [])
/** The brief under the title, never the title or the item's `now` again (briefLine, D12). */
const brief = computed(() => briefLine(props.item))
/** Whether Details is open: the answers' fine print (BoardAnswers) and, on a plan's card, the rest of the card. One state for both. */
const scopesOpen = ref(false)
/** A builder-and-checker plan's card, and its ticket's page. */
const card = computed(() => (props.item.kind === 'plan' ? props.item.plan : undefined))
const cardTicket = computed(() => (card.value ? props.routeOf(`ticket:${card.value.ticket}`) : null))
/** The audit trail is in view: always, but for a plan's card, where Details opens it. */
const audit = computed(() => !card.value || scopesOpen.value)
const ticket = computed(() => (props.noComments ? '' : ticketOf(props.item)))

const commenting = ref(false)
const comment = ref('')
/** Sends the draft unless an action on the item is under way; the draft goes only once the parent says it was sent (`taken`). */
function sendComment() {
  if (props.busy || !comment.value.trim()) return
  const body = comment.value
  emit('comment', props.item.ref, ticket.value, body, (sent) => {
    if (!sent || comment.value !== body) return
    comment.value = ''
    commenting.value = false
  })
}
</script>

<template>
  <article class="flex flex-col gap-4" :data-inbox-item="item.ref" :data-inbox-kind="item.kind">
    <header class="flex flex-col gap-1">
      <!-- A run's decision: its card's question heads it once the card is drawn, so no title says it again. -->
      <h2 v-if="!durable || !recordShown" class="text-base font-semibold text-highlighted text-pretty break-words" data-inbox-title>{{ card ? card.title : item.title }}</h2>
      <p class="text-xs text-muted">
        <template v-if="card">
          <NuxtLink v-if="cardTicket" :to="cardTicket" class="font-mono text-primary underline underline-offset-2 hover:text-highlighted" data-mono="id" :title="`Open the ticket ${card.ticket}`" data-inbox-plan-ticket>{{ card.ticket }}</NuxtLink>
          <span v-else class="font-mono" data-mono="id" data-inbox-plan-ticket>{{ card.ticket }}</span>
          <span> · {{ card.starting ? 'A plan that is starting' : !item.actions.some((a) => a.name === 'start') ? 'Its plan' : card.approved ? 'A plan to start' : 'A plan to approve and start' }}</span>
        </template>
        <span v-else>{{ inboxKindWords(item.kind, item.question) }}</span>
        <span v-if="timeWords" data-inbox-time> · {{ timeWords }}</span>
      </p>
    </header>

    <!-- A plan's card: what its button starts, whoever wrote a brief about it. -->
    <section v-if="card" class="flex flex-col gap-3" data-inbox-plan>
      <div class="flex flex-col gap-1">
        <h3 class="text-xs font-semibold uppercase tracking-wide text-muted">What counts as done</h3>
        <p class="whitespace-pre-wrap break-words text-sm" data-inbox-plan-done>{{ card.done || 'The ticket names nothing yet.' }}</p>
      </div>
      <dl class="grid grid-cols-[max-content_1fr] gap-x-3 gap-y-1 text-sm">
        <dt class="text-muted">Builds</dt>
        <dd data-inbox-plan-builder>{{ card.builder }}</dd>
        <dt class="text-muted">Checks</dt>
        <dd data-inbox-plan-checker>{{ card.checker }}</dd>
      </dl>
    </section>
    <!-- The brief: Brakeman's card about this item, named as Brakeman's, or Conductor's own line from the record. -->
    <section v-if="brakeman" class="flex flex-col gap-2 rounded-md border border-default p-3" data-inbox-brief="brakeman">
      <p class="flex flex-wrap items-center gap-2 text-xs font-semibold uppercase tracking-wide text-muted">
        Brakeman's brief
        <ULink v-if="item.card && routeOf(item.card)" :to="routeOf(item.card)!" class="font-normal normal-case tracking-normal text-primary" data-inbox-card>the brief</ULink>
      </p>
      <BrakemanDecisionText :happened="item.brief" :why-human="item.whyHuman" :answerer="item.answerer" :authorizes="item.authorizes" :alternatives="item.considered ?? []" :recommended="item.recommended" :uncertainty="item.uncertainty" />
      <p v-if="item.cardBlocked?.length" class="flex flex-wrap items-center gap-1.5 text-xs text-muted" data-inbox-card-blocked>
        <span>Brakeman says these wait on it:</span>
        <template v-for="r in item.cardBlocked" :key="r">
          <ULink v-if="routeOf(r)" :to="routeOf(r)!" class="text-primary break-all">{{ r }}</ULink>
          <span v-else class="break-all">{{ r }}</span>
        </template>
      </p>
      <p v-if="item.cardNote" class="text-xs text-warning" data-inbox-card-note>{{ item.cardNote }}</p>
    </section>
    <section v-if="!brakeman && !card && (brief || !durable)" class="flex flex-col gap-1" data-inbox-brief="conductor">
      <p v-if="brief" class="whitespace-pre-line break-words text-sm text-pretty" data-inbox-brief-text>{{ brief }}</p>
      <p v-if="!durable" class="text-xs text-muted" data-inbox-recommendation>No recommendation</p>
    </section>

    <!-- A DR1 record, whole: DR1's card (and its controls, on the workbench), drawn by the page that reads the record. -->
    <section v-if="durable" class="flex flex-col gap-3" data-inbox-record>
      <slot name="record" />
    </section>

    <section v-if="item.question && !durable" class="flex flex-col gap-1">
      <h3 class="text-xs font-semibold uppercase tracking-wide text-muted">The question</h3>
      <p class="whitespace-pre-wrap break-words text-sm font-medium text-highlighted" data-inbox-question>{{ item.question }}</p>
    </section>

    <dl v-if="audit" class="grid gap-x-3 gap-y-1 text-sm sm:grid-cols-[max-content_1fr]" data-inbox-audit>
      <dt v-if="!durable" class="text-muted">Who answers</dt>
      <dd v-if="!durable" data-inbox-answerer>
        {{ item.answerer }}
        <span v-if="item.routedTo?.length" class="text-muted" data-inbox-routed>· routed to {{ item.routedTo.map((d) => d.name).join(', ') }}<template v-if="item.routedRule"> ({{ item.routedRule }})</template></span>
      </dd>
      <dt class="text-muted">What waits</dt>
      <dd class="flex flex-col gap-1" data-inbox-blocking>
        <span>{{ item.blocking.words }}</span>
        <span v-if="item.blocking.refs.length || item.blocking.more" class="flex flex-wrap gap-1.5">
          <template v-for="r in item.blocking.refs" :key="r">
            <ULink v-if="routeOf(r)" :to="routeOf(r)!" class="text-xs text-primary break-all" data-inbox-blocked>{{ r }}</ULink>
            <span v-else class="text-xs text-muted break-all" data-inbox-blocked>{{ r }}</span>
          </template>
          <span v-if="item.blocking.more" class="text-xs text-muted">and {{ item.blocking.more }} more</span>
        </span>
      </dd>
    </dl>

    <!-- The choices, from the live record, and what became of the last press; what is no answer (Details, Ask Brakeman, a comment) under them. -->
    <BoardAnswers
      v-if="!durable"
      v-model:details="scopesOpen"
      :item="item"
      :route-of="routeOf"
      :busy="busy"
      :refusal="refusal"
      :unknown="unknown"
      :resting="resting"
      :numbers="numbers"
      :confirm-question="confirmQuestion"
      :open-terminal="openTerminal"
      @act="(ref, action, text, taken) => emit('act', ref, action, text, taken)"
      @reread="emit('reread')"
    >
      <div class="flex flex-wrap gap-2">
        <UButton
          v-if="card"
          label="Details"
          :icon="scopesOpen ? 'i-lucide-chevron-down' : 'i-lucide-chevron-right'"
          color="neutral"
          variant="ghost"
          size="md"
          class="min-h-11"
          :aria-expanded="scopesOpen"
          data-inbox-details-toggle
          @click="scopesOpen = !scopesOpen"
        />
        <UButton v-if="askBrakeman" label="Ask Brakeman" icon="i-lucide-notebook-pen" color="neutral" variant="outline" size="md" class="min-h-11" :loading="askingBrakeman" :disabled="askingBrakeman" data-inbox-ask-brakeman @click="emit('ask', askBrakeman)" />
        <UButton v-if="ticket" :label="`Comment on ${ticket}`" icon="i-lucide-message-square" color="neutral" variant="outline" size="md" class="min-h-11" data-inbox-comment-open @click="commenting = !commenting" />
      </div>
      <form v-if="commenting" class="flex flex-col gap-2" data-inbox-comment @submit.prevent="sendComment">
        <UTextarea v-model="comment" :rows="3" autoresize placeholder="A comment on the ticket" data-inbox-comment-input />
        <UButton type="submit" :label="`Comment on ${ticket}`" icon="i-lucide-send" size="md" class="min-h-11 self-end" :loading="busy === 'Comment'" :disabled="!!busy || !comment.trim()" data-inbox-comment-send />
      </form>
    </BoardAnswers>

    <section v-if="card ? audit && steps.length : (steps.length && !durable) || item.now" class="flex flex-col gap-2">
      <h3 class="text-xs font-semibold uppercase tracking-wide text-muted">{{ delivery?.length && !durable ? 'What became of your action' : 'Where it is' }}</h3>
      <InboxDelivery v-if="steps.length && !durable" :steps="steps" :now="item.now" :route-of="routeOf" />
      <UAlert v-else color="neutral" variant="subtle" icon="i-lucide-info" :title="`Now: ${item.now}`" data-inbox-now />
    </section>

    <InboxEvidence v-if="evidence.length && audit" :evidence="evidence" :route-of="routeOf" :read="readEvidence" :open-terminal="openTerminal" />
  </article>
</template>
