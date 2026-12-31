<script setup lang="ts">
import { PERMISSION_FAILED, PLAN_ASK, sha256Sync } from '~/utils/permissionInput'
import type { PermissionAnswer, TranscriptEntry, TranscriptPartName } from '~/utils/protocol'
import { ReplyError } from '~/utils/reply'
import { OWN_ANSWER_LINE, permissionEnd, type ReadPart } from '~/utils/transcript'

/**
 * A plan a chat's agent asks approval for with its own plan tool (the entry's `plan`; docs/protocol.md, Permission requests): its text
 * read whole from the session, held to the entry's digest, and drawn as the agent's replies are (ChatWords), or as written. Approve
 * and start allows the call, at once; what should be different is written in the chat's own box (ChatView's boxAnswer), so the card has
 * no field. Who may answer is who may answer any permission request; anyone else sees the plan and no answer. Once it is over, one line
 * says how; the words it was sent back with are shown to their sender alone, by the tab that sent them.
 */
const props = withDefaults(
  defineProps<{
    entry: TranscriptEntry & Required<Pick<TranscriptEntry, 'plan'>>
    canAnswer: boolean
    read: (seq: number, name: TranscriptPartName) => Promise<ReadPart>
    answer: (a: Omit<PermissionAnswer, 't' | 'reqId'>) => Promise<boolean>
    agentName?: string
    /** Rises with each welcome of the connection: a plan whose read failed is read again. */
    epoch?: number
    /** A tile of the operator's own page: the plan is answered where the tile opens. */
    answersElsewhere?: boolean
    /** A tile's form: the question alone, the plan read where the tile opens. */
    tile?: boolean
  }>(),
  { agentName: undefined, epoch: 0, answersElsewhere: false, tile: false },
)
/** The plan's text came and is drawn next: the chat then places the card (ChatView's drawing). */
const emit = defineEmits<{ drawing: []; answered: [] }>()
/** An answer given here, once it is over (ChatView's goOn). */
const root = useTemplateRef<HTMLElement>('root')
const mine = useOwnAnswer(() => root.value, () => props.entry, () => emit('answered'))

const open = computed(() => props.entry.state === 'open')
const end = computed(() => permissionEnd(props.entry))
const typed = useTypedAnswers()
/** What this tab sent the plan back with, once it was taken. */
const own = computed(() => (props.entry.state === 'denied' ? typed.of(props.entry.question ?? '') : ''))
// Sent back through the box: its words are kept as the line is taken.
watch(() => typed.of(props.entry.question ?? ''), (words) => words && mine.took(true))
const text = ref('')
const unread = ref('')
const asWritten = ref(false)
const sending = ref(false)
const said = ref('')

let reading = ''
async function load() {
  const { seq, plan } = props.entry
  if (props.tile || text.value || reading === plan.sha256) return
  reading = plan.sha256
  unread.value = ''
  try {
    const part = await props.read(seq, 'plan')
    if (part.cut || sha256Sync(part.bytes) !== plan.sha256) throw new Error('not the plan the entry names')
    text.value = new TextDecoder().decode(part.bytes)
    // Said with the text set and not yet drawn: the chat measures where the person is, and moves once the plan is drawn.
    emit('drawing')
  } catch (e) {
    unread.value = e instanceof ReplyError && e.code === 'transcript_gone' ? 'That part of the chat is no longer kept.' : 'Conductor cannot show this plan exactly.'
  } finally {
    reading = ''
  }
}
watch(() => props.epoch, load, { immediate: true })

async function approve() {
  // Only the plan as drawn is approved.
  if (!open.value || !props.canAnswer || sending.value || !text.value) return
  sending.value = true
  said.value = ''
  mine.given()
  try {
    await props.answer({ question: props.entry.question ?? '', call: props.entry.call ?? '', sha256: props.entry.inputSha256 ?? '', cardSha256: props.entry.cardSha256, choice: 'allow_once' })
    mine.took()
  } catch (e) {
    said.value = (e instanceof ReplyError && PERMISSION_FAILED[e.code]) || 'The answer was not sent.'
  } finally {
    sending.value = false
  }
}
/** An Enter held down since before the focus came here approves nothing: only a press of its own does. */
function dropRepeat(e: KeyboardEvent) {
  if (e.repeat && e.key === 'Enter') e.preventDefault()
}
</script>

<template>
  <section
    ref="root"
    class="flex flex-col gap-2.5 rounded-lg border px-3.5 py-3"
    :class="open ? 'border-warning bg-warning/10' : 'border-default bg-elevated/40'"
    data-permission-question
    data-agent-plan
    :data-permission-state="entry.state"
    :data-question="entry.question"
    @keydown.capture="dropRepeat"
  >
    <div class="flex min-w-0 items-center gap-2">
      <span v-if="open" class="size-2 flex-none rounded-full bg-warning" aria-hidden="true" />
      <h3 class="min-w-0 flex-1 text-sm font-semibold text-highlighted" data-agent-plan-ask>{{ open ? PLAN_ASK : 'Plan' }}</h3>
      <UButton v-if="text" :label="asWritten ? 'Show formatted' : 'Show as written'" size="xs" color="neutral" variant="ghost" class="flex-none text-muted pointer-coarse:min-h-11" data-agent-plan-written @click="asWritten = !asWritten" />
    </div>
    <div v-if="text" class="min-w-0 rounded-md bg-default px-3 py-2.5 ring-1 ring-default" data-agent-plan-text>
      <pre v-if="asWritten" class="font-sans text-sm break-words whitespace-pre-wrap text-default" data-agent-plan-source>{{ text }}</pre>
      <ChatWords v-else :text="text" framed :seq="entry.seq" />
    </div>
    <p v-else-if="unread" class="text-xs text-muted" data-agent-plan-unread>{{ unread }}</p>

    <template v-if="open">
      <div v-if="canAnswer" class="flex flex-col items-start gap-1">
        <UButton label="Approve and start" size="sm" color="warning" :disabled="!text" :loading="sending" data-agent-plan-approve @click="approve" />
        <p v-if="entry.plan.unasked" class="text-xs text-muted" data-agent-plan-unasked>{{ agentName || 'The agent' }} builds it without asking again</p>
      </div>
      <p v-else-if="!answersElsewhere" class="text-xs text-muted" data-permission-operator-only>Only the person who runs this server can answer.</p>
    </template>
    <template v-else>
      <p v-if="own" class="text-sm break-words whitespace-pre-wrap text-highlighted" data-agent-plan-typed>{{ own }}</p>
      <p class="text-xs break-words text-muted" data-permission-end>{{ end }}<template v-if="own">{{ ' ' }}{{ OWN_ANSWER_LINE }}</template></p>
    </template>
    <p v-if="said" class="text-xs text-error" role="status" data-permission-said>{{ said }}</p>
  </section>
</template>
