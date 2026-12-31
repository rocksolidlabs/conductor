<script setup lang="ts">
import { holdLine, type ReplyTaken } from '~/utils/reply'
import type { InboxAction, InboxItem } from '~/utils/inbox'
import { MODE_CHOICE } from '~/utils/attention'
import { yoloWords } from '~/utils/dispatchPlans'

/**
 * The answers of one waiting item (#1405, out of InboxItem): its choices, the typed line and its commands, each with what it
 * authorizes, the question Accept anyway, Cancel and Withdraw ask first, a turn held for the terminal, and what became of the last
 * press (its refusal, or that nobody confirmed it). It sends nothing itself: every press goes up as `act`, naming the item it was
 * drawn for, and its parent sends it. What is no answer (a comment, Ask Brakeman) comes in through the slot, under them.
 *
 * It lives inside the card keyed by the item's ref, so a typed line or a question asked first never carries over to another item. A
 * DR1 record is not answered here (DecisionRespond). `details` is the card's: one Details button opens the fine print here and, on a
 * plan's card, the rest of the card.
 */
const props = defineProps<{
  item: InboxItem
  routeOf: (ref: string) => string | null
  /** The label of this item's action under way, if any. */
  busy?: string
  /** Why this item's last action was refused (or not sent), in words. */
  refusal?: string
  /** The words of an action whose outcome nobody confirmed; none otherwise. */
  unknown?: string
  /** The board has just appeared or changed (useAnswerRest): every answer is disabled and nothing pressed is sent; the field takes words. */
  resting?: boolean
  /** Each answer with a number key shows it (`key`): the page takes the digits (useAnswerKeys). */
  numbers?: boolean
  /** The question Accept anyway and Cancel ask, the run page's (useTaskCommands.question). */
  confirmQuestion?: (a: InboxAction) => { title: string; detail: string }
  /** A decision link's page: a session's terminal, one tab away, in place of the workbench's route. */
  openTerminal?: (ref: string) => void
}>()
const emit = defineEmits<{ act: [ref: string, action: InboxAction, text?: string, taken?: ReplyTaken]; reread: [] }>()
const scopesOpen = defineModel<boolean>('details', { required: true })

/** A builder-and-checker plan's card. */
const card = computed(() => (props.item.kind === 'plan' ? props.item.plan : undefined))
/**
 * A question's fine print (each choice's and the line's scope) folds under Details, as the evidence folds; a plan's and a task's
 * stay in view: they say what an approval or a retry authorizes.
 */
const folds = computed(() => props.item.kind === 'question' || !!card.value)
const cardYolo = computed(() => (card.value?.yolo ? yoloWords(true) : null))
/** A command's fine print is in view: always, but for a plan's card, where Details opens it. */
const audit = computed(() => !card.value || scopesOpen.value)
const scopesShown = computed(() => !folds.value || scopesOpen.value)
const choices = computed(() => props.item.actions.filter((a) => a.name === 'answer' && !a.text))
/** The answers to this request alone, and, apart from them, those that allow from now on. */
const answers = computed(() => choices.value.filter((a) => !a.lasts))
const lasting = computed(() => choices.value.filter((a) => a.lasts))
const line = computed(() => props.item.actions.find((a) => a.name === 'answer' && a.text))
const commands = computed(() => props.item.actions.filter((a) => a.name !== 'answer'))
/** A question whose turn is held for the terminal: no answer at all, the terminal first in its evidence. */
const held = computed(() => props.item.kind === 'question' && !props.item.actions.length && !props.item.delivery?.length)
const terminal = computed(() => props.item.evidence?.find((e) => e.ref.startsWith('session:')))
/** The terminal of the session the item is about, by this page's route or a link's tab; null when neither has it. */
const terminalTo = computed(() => (terminal.value && props.routeOf(terminal.value.ref)) || null)
const terminalOpens = computed(() => !!terminal.value && (!!terminalTo.value || !!props.openTerminal))
/**
 * The session the item is about runs as a chat (the listing this page holds says so): it has no terminal, and the button that opens
 * it says it opens the chat. Unknown here (a link's page holds no listing): the terminal's words, as before.
 */
const attentionStore = useAttentionStore()
const inChat = computed(() => {
  const id = terminal.value?.ref.slice('session:'.length)
  return !!id && attentionStore.value.sessions.get(id)?.way === 'protocol'
})
const openWords = computed(() => (inChat.value ? 'Open the chat' : 'Open the terminal'))
/**
 * The quiet line of a question that is answered here but not whole: its words are cut, or it takes keys and no words of the person's.
 * It names the place the button beside it opens.
 */
const way = computed(() => {
  if (props.item.kind !== 'question' || !(choices.value.length || line.value)) return ''
  const place = inChat.value ? 'chat' : 'terminal'
  if (props.item.cut) return `This question is cut here. Read it whole in the ${place} before you answer.`
  return line.value ? '' : `To answer in your own words, open the ${place}.`
})
function openTheTerminal() {
  if (terminal.value && props.openTerminal) props.openTerminal(terminal.value.ref)
}

const text = ref('')
const asking = ref<InboxAction | null>(null)
const askOpen = computed({
  get: () => !!asking.value,
  set: (v: boolean) => {
    if (!v) asking.value = null
  },
})
const question = computed(() => {
  const a = asking.value
  if (!a) return { title: '', detail: '' }
  if (props.confirmQuestion) return props.confirmQuestion(a)
  return { title: `${a.label}?`, detail: a.scope }
})

/**
 * The press that reaches an answer began while the board rested, though it is let go after: dropped as one made whole in the rest is.
 * A disabled answer lets the pointer through to the board (`disabled:pointer-events-none`): not every browser says that a press began on
 * a disabled button.
 */
const pressInRest = usePressInRest(() => !!props.resting)
/** Nothing pressed now is sent. */
const dropped = () => props.resting || pressInRest()

function press(a: InboxAction) {
  if (dropped()) return
  if (a.confirm) asking.value = a
  else emit('act', props.item.ref, a)
}
function confirm() {
  if (dropped()) return
  const a = asking.value
  asking.value = null
  if (a) emit('act', props.item.ref, a)
}
/** Sends the typed line; it stays in the field until the page says it was sent (`taken`), as typed when it was not (#654). */
function sendLine() {
  const a = line.value
  if (dropped() || !a || !text.value.trim()) return
  emit('act', props.item.ref, a, text.value, holdLine(text))
}
/** A held key's repeats answer nothing: Enter's in the line's field or on a button, Space's on a button. A comment's text keeps them. */
function dropRepeat(e: KeyboardEvent) {
  const on = e.target as HTMLElement
  if (e.repeat && (e.key === 'Enter' ? !on.closest('textarea') : e.key === ' ' && !!on.closest('button'))) e.preventDefault()
}

/** The key cap before an answer's words: its number is drawn, never text, so that the button's words stay its own. */
const CAP = 'inline-flex h-5 min-w-5 shrink-0 items-center justify-center rounded-sm border border-current/40 px-1 font-mono text-[11px] before:content-[attr(data-key)]'
/** An answer's words wrap inside its button, a long word broken, and are never cut (Nuxt UI's label is one cut line). */
const WORDS = { label: 'text-clip whitespace-normal overflow-visible min-w-0 text-left [overflow-wrap:anywhere]' }
</script>

<template>
  <section class="flex max-w-[700px] flex-col gap-2" data-inbox-actions :data-resting="resting || undefined" @keydown.capture="dropRepeat">
    <h3 v-if="!card" class="text-xs font-semibold uppercase tracking-wide text-muted">{{ item.actions.length ? 'Your choices' : 'Nothing to choose here' }}</h3>
    <!-- A plan's card: why its run could not start, and the Yolo warning, above its button. -->
    <UAlert v-if="card && item.now" :color="item.actions.length ? 'warning' : 'neutral'" variant="subtle" :icon="item.actions.length ? 'i-lucide-triangle-alert' : 'i-lucide-info'" :title="item.now" data-inbox-now />
    <p v-if="cardYolo && item.actions.length" class="text-xs text-warning text-pretty" data-inbox-plan-yolo>{{ cardYolo.label }}: {{ cardYolo.words }}</p>
    <div v-for="a in answers" :key="`${a.name}:${a.input}`" class="flex flex-col gap-1">
      <UButton :label="a.label" color="primary" variant="soft" size="lg" block class="min-h-11 justify-start text-left disabled:pointer-events-none" :ui="WORDS" :loading="busy === a.label" :disabled="!!busy || resting" :aria-keyshortcuts="numbers && a.key ? String(a.key) : undefined" :data-inbox-action="a.name" :data-action-label="a.label" @click="press(a)">
        <template v-if="numbers && a.key && busy !== a.label" #leading><span :class="CAP" data-mono="key" :data-key="a.key" aria-hidden="true" /></template>
      </UButton>
      <p v-if="scopesShown" class="text-xs text-muted text-pretty" data-action-scope>{{ a.scope }}</p>
    </div>
    <div v-if="way" class="flex flex-wrap items-center gap-x-2 text-sm text-muted" data-inbox-way>
      <p class="text-pretty">{{ way }}</p>
      <UButton v-if="terminalTo" :to="terminalTo" :label="openWords" color="neutral" variant="ghost" class="min-h-11" />
      <UButton v-else-if="terminalOpens" :label="openWords" color="neutral" variant="ghost" class="min-h-11" @click="openTheTerminal" />
    </div>
    <form v-if="line" class="flex flex-col gap-1" data-inbox-line @submit.prevent="sendLine">
      <div class="flex gap-2">
        <UInput v-model="text" :placeholder="line.label" size="lg" class="min-w-0 flex-1" :disabled="!!busy" data-inbox-line-input />
        <UButton type="submit" label="Send" icon="i-lucide-send" size="lg" class="min-h-11 disabled:pointer-events-none" :loading="busy === line.label" :disabled="!!busy || resting || !text.trim()" data-inbox-line-send />
      </div>
      <p v-if="scopesShown" class="text-xs text-muted text-pretty" data-action-scope>{{ line.scope }}</p>
    </form>
    <!-- What lasts stands apart, under the others and the field, and has no number. -->
    <div v-if="lasting.length" class="mt-4 flex flex-col gap-2" data-inbox-lasting>
      <p class="text-xs text-muted">{{ MODE_CHOICE }}</p>
      <div v-for="a in lasting" :key="`${a.name}:${a.input}`" class="flex flex-col gap-1">
        <UButton :label="a.label" color="warning" variant="soft" size="lg" block class="min-h-11 justify-start text-left disabled:pointer-events-none" :ui="WORDS" :loading="busy === a.label" :disabled="!!busy || resting" :data-inbox-action="a.name" :data-action-label="a.label" @click="press(a)" />
        <p v-if="scopesShown" class="text-xs text-muted text-pretty" data-action-scope>{{ a.scope }}</p>
      </div>
    </div>
    <UButton
      v-if="folds && !card && (choices.length || line)"
      label="Details"
      :icon="scopesOpen ? 'i-lucide-chevron-down' : 'i-lucide-chevron-right'"
      color="neutral"
      variant="ghost"
      size="sm"
      class="min-h-11 self-start"
      :aria-expanded="scopesOpen"
      data-inbox-scopes-toggle
      @click="scopesOpen = !scopesOpen"
    />
    <div v-for="a in commands" :key="a.name + a.label" class="flex flex-col gap-1">
      <UButton
        :label="a.confirm ? `${a.label}…` : a.label"
        :color="a.name === 'cancel' || a.name === 'withdraw' ? 'error' : a.name === 'accept' ? 'warning' : a.name === 'approve' || a.name === 'start' || a.name === 'retry' ? 'primary' : 'neutral'"
        :variant="a.name === 'approve' || a.name === 'start' || a.name === 'retry' ? 'solid' : 'outline'"
        :icon="a.name === 'start' ? 'i-lucide-play' : undefined"
        size="lg"
        block
        class="min-h-11 justify-start text-left disabled:pointer-events-none"
        :ui="WORDS"
        :loading="busy === a.label"
        :disabled="!!busy || resting"
        :aria-keyshortcuts="numbers && a.key ? String(a.key) : undefined"
        :data-inbox-action="a.name"
        :data-action-label="a.label"
        @click="press(a)"
      >
        <template v-if="numbers && a.key && busy !== a.label" #leading><span :class="CAP" data-mono="key" :data-key="a.key" aria-hidden="true" /></template>
      </UButton>
      <p v-if="audit" class="text-xs text-muted text-pretty" data-action-scope>{{ a.scope }}</p>
    </div>
    <!-- A turn held for the terminal: the session refuses every reply naming it, so none is offered; its terminal goes on. -->
    <div v-if="held" class="flex flex-col gap-2" data-inbox-held>
      <p class="text-sm text-pretty">{{ item.blocking.words }}</p>
      <UButton v-if="terminalTo" :to="terminalTo" :label="openWords" icon="i-lucide-square-terminal" size="lg" class="min-h-11 self-start" data-inbox-terminal />
      <UButton v-else-if="terminalOpens" :label="openWords" icon="i-lucide-square-terminal" size="lg" class="min-h-11 self-start" data-inbox-terminal @click="openTheTerminal" />
    </div>
    <UAlert
      v-if="refusal"
      color="warning"
      variant="subtle"
      icon="i-lucide-triangle-alert"
      :title="refusal"
      :actions="item.kind === 'question' && terminalOpens ? [{ label: openWords, icon: inChat ? 'i-lucide-messages-square' : 'i-lucide-square-terminal', color: 'neutral', variant: 'outline', class: 'min-h-11', ...(terminalTo ? { to: terminalTo } : { onClick: openTheTerminal }) }] : undefined"
      data-inbox-refusal
    />
    <UAlert
      v-if="unknown"
      color="neutral"
      variant="subtle"
      icon="i-lucide-circle-help"
      title="Not confirmed"
      :description="unknown"
      :actions="[{ label: 'Read again', color: 'neutral', variant: 'outline', class: 'min-h-11', onClick: () => emit('reread') }]"
      data-inbox-unknown
    />
    <slot />

    <UModal v-model:open="askOpen" :title="question.title" :description="question.detail">
      <template #footer>
        <div class="flex w-full justify-end gap-2" @keydown.capture="dropRepeat">
          <UButton label="Keep it" color="neutral" variant="ghost" class="min-h-11" @click="asking = null" />
          <UButton :label="asking?.label ?? ''" :color="asking?.name === 'accept' ? 'warning' : 'error'" class="min-h-11 disabled:pointer-events-none" :disabled="resting" data-inbox-confirm @click="confirm" />
        </div>
      </template>
    </UModal>
  </section>
</template>
