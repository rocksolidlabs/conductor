<script setup lang="ts">
import { refRoute } from '~/utils/brakeman'
import { pageState } from '~/utils/pageState'
import { relativeTime } from '~/utils/sessions'
import {
  INBOX_KINDS,
  INBOX_ROW_CLASS,
  atZero,
  choicesWords,
  decisionIdOf,
  firstToOpen,
  staysAnswered,
  inboxEmpty,
  inboxSections,
  kindLook,
  lastClosedWords,
  pickShown,
  recentBadge,
  rowLine,
  showingWords,
  trackKey,
  type InboxAction,
  type RecentEntry,
} from '~/utils/inbox'
import type { ReplyTaken } from '~/utils/reply'

// Needs you (docs/plans/decision-inbox.md, Program item MB0, PR-2): every item a person must decide, oldest first, then
// what this browser acted on in the last day with the four steps of each action. Built for a phone first: one column below sm, the
// list and the open item side by side at lg, every target at least 44 px tall. The item is read whole before anything is done to it
// (the list carries no action's input or scope); each action goes through its own operation's route at the revision that operation
// checks, and the operation, not the page, judges whether that still holds. `?item=<ref>` opens one; a Recent row adds its own
// action (`receipt`, `attempt`), whose steps the item then shows.
//
// A DR1 record (docs/plans/decision-inbox.md, PR-4) is read from DR1's own route and drawn by DR1's card and controls (DecisionCard,
// DecisionRespond) inside the item, its brief, what waits and its evidence around it; one answered and not yet applied stays under
// "Answered, not yet applied" from the server's list, and the records closed in the last day are the server's Recent, the same for
// every viewer. This browser's Recent keeps only its actions on the items DR1 does not hold.
useHead({ title: 'Needs you' })

const inbox = useInbox()
const live = useAttention()
const route = useRoute()
const router = useRouter()

/** The workbench token: the page asks for it as the workbench's other pages do (a pass held without one never reaches it: decide.global.ts). */
const admin = useWorkbenchToken()

let stopTracking: (() => void) | undefined
onMounted(() => {
  if (!admin.hasToken.value) admin.needsToken.value = true
  live.start()
  inbox.start()
  stopTracking = inbox.live.track()
})
onBeforeUnmount(() => stopTracking?.())

const state = computed(() => inbox.state.value)
const showing = computed(() => showingWords(state.value.items.length, state.value.total))
/** What needs a person now, and the DR1 records answered and not yet applied, each in the list's order. */
const sections = computed(() => inboxSections(state.value.items))
/** The open item: the query's. */
const openRef = computed(() => (typeof route.query.item === 'string' ? route.query.item : ''))
/** The action a Recent row opened, when one did: its receipt and its attempt. */
const openAction = computed(() => ({
  receipt: typeof route.query.receipt === 'string' ? route.query.receipt : '',
  attempt: typeof route.query.attempt === 'string' ? route.query.attempt : '',
}))
const empty = computed(() => inboxEmpty(state.value))
/** Before the first answer the page says it reads; a first read that failed says so with Read again (PageEmpty, UX1 PR-23). */
const shape = computed(() => (state.value.unavailable ? 'content' : pageState({ read: state.value.loaded, error: state.value.error, count: 0 })))
/** Nothing needs the person and nothing is open: the page is one column that says so (UX1 PR-6). */
const zero = computed(() => atZero(state.value, openRef.value))
/** "Pick an item" only while there is an item to pick. */
const pick = computed(() => pickShown(sections.value, openRef.value))
/**
 * At lg the oldest open item opens by itself (UX1 PR-21), through the query, which the page's acting rests on; never below lg and
 * never over an item already in the query. A row picked while that item is read wins: the reader drops a read for an item no longer
 * open.
 */
const wide = useMedia('(min-width: 1024px)')
/** The items this window answered and left (#1436), each as it was then, until a list comes without it (the first may come late): none opens again by itself. */
const answered = ref<Array<{ ref: string; since: string }>>([])
watch(
  () => state.value.items,
  (items) => {
    if (answered.value.length) answered.value = answered.value.filter((r) => items.some((s) => staysAnswered([r], s)))
  },
)
watch(
  () => firstToOpen(wide.value, openRef.value, sections.value, answered.value),
  (r) => {
    if (r) void router.replace({ query: { ...route.query, item: r, receipt: undefined, attempt: undefined } })
  },
  { immediate: true },
)

/**
 * The open item: read whole, answered, and what became of it (useWaitingItem). It writes no address of its own: an action taken on an
 * item a Recent row opened drops that row's action from the query here, so the card shows the new one's steps.
 */
const { item, missing, gone, record, now, latest, delivery, busy, refusal, unknown, out, act, comment, reread, confirmQuestion, askBrakeman, askingBrakeman, askAbout } = useWaitingItem(
  () => openRef.value,
  () => openAction.value,
  () => void router.replace({ query: { ...route.query, receipt: undefined, attempt: undefined } }),
)
/** The items an answer of this window is on its way for: until it is done, its board rests. */
const answering = ref<string[]>([])
const pill = useNeedsCursor()
const rests = useAnswerRest(() => item.value, () => !!pill.shown.value)
/** The open board takes no press: it has just appeared or changed (useAnswerRest), or an answer to it is on its way. */
const resting = computed(() => rests.value || (!!item.value && answering.value.includes(item.value.ref)))
/** The person went to another page, or to another item, since the last press here: from as soon as they set out. */
let elsewhere = false
onBeforeRouteLeave(() => {
  elsewhere = true
})
onBeforeRouteUpdate((to, from) => {
  if (to.query.item !== from.query.item) elsewhere = true
})
/**
 * An answer of this window. Once it is confirmed and the item, read again, has no answer left or is gone, the page leaves it (#1436): at
 * lg the oldest open item opens in its place, below it the list shows. Nothing else moves the page: an answer refused, not confirmed or
 * not sent stays with its reason, as does an item that asks again or that someone else closed, and one that comes back after the person
 * went elsewhere moves nothing.
 */
async function answer(r: string, a: InboxAction, text?: string, taken?: ReplyTaken) {
  answering.value = [...answering.value, r]
  elsewhere = false
  const since = item.value?.since ?? ''
  try {
    const how = await act(r, a, text, taken)
    if (elsewhere || how !== 'confirmed' || openRef.value !== r || !(gone.value || item.value?.actions.length === 0)) return
    answered.value = [...answered.value, { ref: r, since }]
    await router.replace({ query: { ...route.query, item: undefined, receipt: undefined, attempt: undefined } })
  } finally {
    const i = answering.value.indexOf(r)
    answering.value = answering.value.filter((_, k) => k !== i)
  }
}
/** The number keys answer the open item here: at lg, where they are drawn, and while no pill takes the digits for its own question. */
const numbers = computed(() => wide.value && !pill.shown.value)
useAnswerKeys({ numbers: () => numbers.value, item: () => item.value, resting: () => resting.value || !!busy.value, answer: (r, a) => void answer(r, a) })
/** Who reads the page: its own responses on a record are judged by the read with it (SW1 PR-9). */
const operatorSubject = useOperatorSubject()
/** Whether the record's DecisionRespond draws its buttons: its card then leaves out its option rows (UX1 PR-20). */
const controls = ref(false)
/** The open item as the list sums it up, while the list holds it: its title stands in the pane until the item is read whole. */
const openSummary = computed(() => state.value.items.find((s) => s.ref === openRef.value))
function open(ref: string) {
  void router.push({ query: { ...route.query, item: ref, receipt: undefined, attempt: undefined } })
}
/** A Recent row: its item, with this action's own steps. */
function openRecent(e: RecentEntry) {
  void router.push({ query: { ...route.query, item: e.ref, receipt: e.receipt, attempt: e.attempt } })
}
function back() {
  void router.push({ query: { ...route.query, item: undefined, receipt: undefined, attempt: undefined } })
}

/** The page's own routes for a ref: the workbench's (a decision link's page gives its own, MB0's PR-7). */
const routeOf = (r: string): string | null => refRoute(r)

/** Open on your phone: the dialog the layout mounts once (OpenOnPhone), opened here as from your menu. */
const phone = useOpenOnPhone()

const recent = computed(() => state.value.recent)
/** A Recent row's word (recentBadge: Not confirmed before any word of success). */
const recentWord = (e: RecentEntry) => recentBadge(e, state.value.tracks[trackKey(e)], out(e))
/** When the last thing closed, by the server's records and this browser's own acts. */
const lastClosed = computed(() => lastClosedWords(state.value.closed, recent.value, now.value))
</script>

<template>
  <UDashboardPanel id="decisions">
    <template #header>
      <UDashboardNavbar title="Needs you" :toggle="false">
        <template #right>
          <UButton label="Open on your phone" icon="i-lucide-smartphone" color="neutral" variant="outline" size="sm" class="hidden lg:inline-flex" data-open-on-phone @click="phone.show()" />
        </template>
      </UDashboardNavbar>
    </template>

    <template #body>
      <div class="grid min-h-0 gap-6" :class="zero ? 'mx-auto w-full max-w-2xl' : 'lg:grid-cols-[minmax(0,24rem)_minmax(0,1fr)]'" :data-decisions-zero="zero ? '' : undefined" data-decisions>
        <!-- The list: the open items oldest first, then this browser's recent actions. Below lg it gives way to the open item. -->
        <section class="flex min-w-0 flex-col gap-4" :class="openRef && 'max-lg:hidden'" data-decisions-list>
          <UAlert v-if="state.unavailable" color="neutral" variant="subtle" icon="i-lucide-info" :title="state.unavailable" data-decisions-unavailable />
          <UAlert
            v-else-if="state.error && state.loaded"
            color="warning"
            variant="subtle"
            icon="i-lucide-triangle-alert"
            :title="state.error"
            description="What needs you is not known now: the list below is as it was last read."
            data-decisions-error
          />
          <!-- Before the first answer, and when it failed: the one shape of a page that has nothing to show yet (PageEmpty). -->
          <PageEmpty v-if="shape === 'reading'" page="decisions" state="reading" thing="list of what needs you" />
          <PageEmpty v-else-if="shape === 'failed'" page="decisions" state="failed" :error="state.error" data-decisions-error @again="inbox.changed()" />
          <!-- Nothing needs you: the empty shape, with what shows up here and what was decided in the last day. -->
          <PageEmpty v-else-if="zero" page="decisions" state="empty" words="Nothing needs you now." data-decisions-empty>
            <div class="flex w-full flex-col gap-6">
              <p v-if="lastClosed" class="text-center text-xs text-muted" data-decisions-last>{{ lastClosed }}</p>
              <section class="flex flex-col gap-2 text-left" data-decisions-kinds>
                <h2 class="text-xs font-semibold uppercase tracking-wide text-muted">What shows up here</h2>
                <ul class="flex flex-col gap-2">
                  <li v-for="k in INBOX_KINDS" :key="k" class="flex items-center gap-3 rounded-md border border-default px-3 py-2" :data-decisions-kind="k">
                    <UIcon :name="kindLook(k).icon" class="size-5 shrink-0 text-muted" />
                    <span class="min-w-0">
                      <span class="block text-sm font-medium text-highlighted">{{ kindLook(k).word }}</span>
                      <span class="block text-xs text-muted">{{ kindLook(k).line }}</span>
                    </span>
                  </li>
                </ul>
              </section>
              <DecisionsRecent :closed="state.closed" :recent="recent" :word="recentWord" zero @open="open" @open-recent="openRecent" />
            </div>
          </PageEmpty>
          <!-- Only records answered and not yet applied: nothing needs a person, and they are listed below. -->
          <p v-else-if="empty" class="py-2 text-sm text-muted" data-decisions-empty>Nothing needs you now.</p>
          <ul v-else-if="sections.open.length" class="flex flex-col gap-2">
            <li v-for="s in sections.open" :key="s.ref">
              <button
                type="button"
                :class="[INBOX_ROW_CLASS, openRef === s.ref ? 'border-primary bg-elevated/50' : 'border-default']"
                :aria-current="openRef === s.ref ? 'true' : undefined"
                :data-inbox-row="s.ref"
                @click="open(s.ref)"
              >
                <span class="flex items-baseline justify-between gap-2">
                  <span class="truncate text-sm font-medium text-highlighted" data-inbox-row-title>{{ s.title }}</span>
                  <span class="shrink-0 text-xs text-muted" data-inbox-row-since>{{ relativeTime(s.since) }}</span>
                </span>
                <span class="line-clamp-2 text-xs text-muted" data-inbox-row-line>{{ rowLine(s) }}</span>
                <span class="flex flex-wrap gap-1">
                  <UBadge :label="kindLook(s.kind).word" :icon="kindLook(s.kind).icon" color="neutral" variant="outline" size="sm" :data-inbox-row-kind="s.kind" />
                  <UBadge v-if="s.card" label="Brakeman's brief" color="primary" variant="subtle" size="sm" />
                  <UBadge v-if="s.blocks" :label="`${s.blocks} waiting on it`" color="neutral" variant="subtle" size="sm" />
                  <UBadge v-if="!s.actions.length" label="Open the terminal" color="warning" variant="subtle" size="sm" />
                  <UBadge v-else-if="choicesWords(s)" :label="choicesWords(s)" color="neutral" variant="outline" size="sm" data-inbox-row-choices />
                </span>
              </button>
            </li>
          </ul>
          <!-- DR1's records answered and not yet applied: from the server's list, until DR1 gives each a final state. -->
          <section v-if="sections.tracking.length" class="flex flex-col gap-2" data-decisions-tracking>
            <h2 class="text-xs font-semibold uppercase tracking-wide text-muted">Answered, not yet applied</h2>
            <ul class="flex flex-col gap-2">
              <li v-for="s in sections.tracking" :key="s.ref">
                <button
                  type="button"
                  :class="[INBOX_ROW_CLASS, openRef === s.ref ? 'border-primary bg-elevated/50' : 'border-default']"
                  :aria-current="openRef === s.ref ? 'true' : undefined"
                  :data-inbox-row="s.ref"
                  data-inbox-tracking
                  @click="open(s.ref)"
                >
                  <span class="flex items-baseline justify-between gap-2">
                    <span class="truncate text-sm font-medium text-highlighted" data-inbox-row-title>{{ s.title }}</span>
                    <span class="shrink-0 text-xs text-muted" data-inbox-row-since>{{ relativeTime(s.since) }}</span>
                  </span>
                  <span class="line-clamp-2 text-xs text-muted" data-inbox-row-line>{{ rowLine(s) }}</span>
                  <span class="flex flex-wrap gap-1">
                    <UBadge :label="kindLook(s.kind).word" :icon="kindLook(s.kind).icon" color="neutral" variant="outline" size="sm" :data-inbox-row-kind="s.kind" />
                    <UBadge label="Recorded" color="neutral" variant="subtle" size="sm" />
                  </span>
                </button>
              </li>
            </ul>
          </section>
          <div v-if="showing" class="flex items-center justify-between gap-2 text-xs text-muted">
            <span data-decisions-showing>{{ showing }}</span>
            <UButton v-if="state.next" label="More" color="neutral" variant="outline" size="sm" class="min-h-11" data-decisions-more @click="inbox.more()" />
          </div>

          <DecisionsRecent v-if="!zero" :closed="state.closed" :recent="recent" :word="recentWord" @open="open" @open-recent="openRecent" />
          <!-- Other machines' decisions, read only (docs/plans/sync-seams.md, OS-4): what the server holds of them, none with no sync store. -->
          <RemoteDecisionRows title="On other machines" />
        </section>

        <!-- The open item, whole. Below lg it takes the page, with the way back to the list. -->
        <section v-if="!zero" class="min-w-0" :class="!openRef && 'max-lg:hidden'" data-decisions-item>
          <UButton v-if="openRef" label="Back to the list" icon="i-lucide-arrow-left" color="neutral" variant="ghost" size="lg" class="mb-3 min-h-11 lg:hidden" data-inbox-back @click="back" />
          <InboxItem
            v-if="item"
            :key="item.ref"
            :item="item"
            :now="now"
            :route-of="routeOf"
            :delivery="delivery"
            :busy="busy"
            :refusal="refusal"
            :unknown="unknown"
            :resting="resting"
            :numbers="numbers"
            :ask-brakeman="askBrakeman"
            :asking-brakeman="askingBrakeman"
            :confirm-question="confirmQuestion"
            :drawn="record.decision.value?.request.evidence"
            :record-shown="!!record.decision.value && record.decision.value.id === decisionIdOf(item.ref)"
            @act="answer"
            @comment="comment"
            @reread="reread"
            @ask="askAbout"
          >
            <template #record>
              <UAlert v-if="record.error.value" color="warning" variant="subtle" icon="i-lucide-triangle-alert" :title="record.error.value" data-inbox-record-error>
                <template #actions><UButton label="Read again" size="xs" color="neutral" variant="outline" class="min-h-11" @click="record.read()" /></template>
              </UAlert>
              <p v-if="!record.decision.value && !record.error.value" class="text-sm text-muted">Reading {{ decisionIdOf(item.ref) }}…</p>
              <template v-if="record.decision.value && record.decision.value.id === decisionIdOf(item.ref)">
                <DecisionCard :decision="record.decision.value" :refs="record.refs.value" :now="now" :controls="controls" captures :policy-now="record.policyNow.value" :quorum="record.quorum.value" />
                <DecisionRespond :decision="record.decision.value" :begin="record.begin" :policy-now="record.policyNow.value" :quorum="record.quorum.value" :subject="operatorSubject" :router="record.router.value" @read="record.read()" @controls="controls = $event" />
              </template>
            </template>
          </InboxItem>
          <div v-else-if="missing" class="flex flex-col gap-4">
            <UAlert color="neutral" variant="subtle" icon="i-lucide-info" :title="missing" data-inbox-missing />
            <!-- The item is gone, and what this browser did to it is what is left: its steps, as the server's track keeps them. -->
            <section v-if="delivery?.length" class="flex flex-col gap-2" data-inbox-missing-delivery>
              <h3 class="text-xs font-semibold uppercase tracking-wide text-muted">What became of your action<template v-if="latest?.label"> · {{ latest.label }}</template></h3>
              <InboxDelivery :steps="delivery" :route-of="routeOf" />
            </section>
          </div>
          <!-- The open item while it is read whole: the list's own title for it, when the list holds it, and that it is being read. -->
          <div v-else-if="openRef" class="flex flex-col gap-2" data-inbox-reading>
            <h2 v-if="openSummary" class="text-base font-semibold text-highlighted text-pretty break-words" data-inbox-reading-title>{{ openSummary.title }}</h2>
            <p class="flex items-center gap-2 text-sm text-muted"><UIcon name="i-lucide-loader-circle" class="size-4 animate-spin" /> Reading the item…</p>
          </div>
          <p v-else-if="pick" class="hidden py-8 text-center text-sm text-muted lg:block">Pick an item to see its brief, its choices and what each authorizes.</p>
        </section>
      </div>

    </template>
  </UDashboardPanel>
</template>
