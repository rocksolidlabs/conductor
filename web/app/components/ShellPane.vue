<script setup lang="ts">
import { CloseCode, ERR_SHELL_NOT_HERE } from '~/utils/protocol'
import type { CloseInfo } from '~/utils/transport/types'

/**
 * The Shell tab's pane (#1188): the operator's own shell beside an agent's server session, in the agent's folder. It asks the server
 * for the shell (`POST /api/sessions/{id}/shell`: started, or the one that runs) and attaches the same terminal the agent's own uses
 * to it (`GET /ws/sessions/{id}/shell`), fitted to the pane. A shell that ended (`exit`, a start that failed) says "Shell ended." with
 * Start again, which asks for a new one in the same folder. A session that has no shell to give (it ended, it runs elsewhere) is told
 * to the page (`unavailable`), which then shows no Shell at all.
 */
const props = defineProps<{ sessionId: string }>()
const emit = defineEmits<{ unavailable: [] }>()

const api = useSessions()
const admin = useWorkbenchToken()
const { shell } = useTerminalTransport()

const state = ref<'starting' | 'live' | 'ended'>('starting')
/** A new terminal for each shell asked for: Start again attaches afresh. */
const round = ref(0)
/** The shell's connection has been welcomed: keys typed into its terminal reach the shell. */
const welcomed = ref(false)
const pane = ref<HTMLElement | null>(null)
const terminal = ref<{ focus: () => void } | null>(null)
const again = ref<{ $el?: HTMLElement } | null>(null)
/**
 * The cursor was asked for while the shell could not take keys yet (starting, or its connection not yet welcomed): the pane itself holds
 * the focus meanwhile, a place that takes no text, and hands it to the terminal once it can, only if the focus is still there. A person
 * who moved elsewhere meanwhile keeps what they chose.
 */
let pending = false
let gone = false
onBeforeUnmount(() => (gone = true))

/** The refusals that mean this session has no shell to give: the page shows none (docs/protocol.md, the Shell's route). */
const NO_SHELL = new Set(['session_ended', ERR_SHELL_NOT_HERE, 'switchyard', 'not_found'])

/** The pane holds the focus it was given. */
const held = () => !!pane.value && document.activeElement === pane.value

async function start() {
  state.value = 'starting'
  welcomed.value = false
  try {
    await api.shell(props.sessionId)
    if (gone) return
    round.value++
    state.value = 'live'
  } catch (e) {
    if (gone) return
    const code = (e as { code?: unknown }).code
    if (typeof code === 'string' && NO_SHELL.has(code)) emit('unavailable')
    state.value = 'ended'
    if (pending && held()) {
      pending = false
      await nextTick()
      again.value?.$el?.focus()
    }
  }
}
onMounted(start)
/** Start again: a new shell in the same folder, the cursor in it once it is up (the pane holds it meanwhile, as Start again goes). */
function startAgain() {
  void start()
  void nextTick(() => {
    pane.value?.focus()
    pending = true
  })
}

function onWelcome() {
  welcomed.value = true
  if (pending && held()) terminal.value?.focus()
  pending = false
}
function onStatus(status: string) {
  if (status === 'exited' || status === 'stopped') state.value = 'ended'
}
function onClosed(info: CloseInfo) {
  welcomed.value = false
  // 4410: the shell ended (or ended before this connection); 4404: the session is gone.
  if (info.code === CloseCode.SessionEnded || info.code === CloseCode.NotFound) state.value = 'ended'
}

/** Keys pressed while the pane itself holds the focus go nowhere: not to the page's keys, not to the agent. Tab still leaves. */
function swallow(e: KeyboardEvent) {
  if (e.target !== pane.value || e.key === 'Tab') return
  e.preventDefault()
  e.stopPropagation()
}

/** The cursor in the shell once it takes keys, the pane holding it until then; on Start again once the shell ended. */
function focus() {
  if (state.value === 'ended') {
    pending = false
    again.value?.$el?.focus()
  } else if (state.value === 'live' && welcomed.value) {
    pending = false
    terminal.value?.focus()
  } else {
    pane.value?.focus()
    pending = true
  }
}
defineExpose({ focus })
</script>

<template>
  <div ref="pane" class="h-full w-full outline-none" tabindex="-1" :data-shell-state="state" :data-shell-welcomed="welcomed || undefined" @keydown="swallow">
    <TerminalView v-if="state === 'live'" ref="terminal" :key="round" :create-transport="() => shell(sessionId, admin.token.value)" :auto-focus="false" data-shell-terminal @welcome="onWelcome" @status="onStatus" @closed="onClosed" />
    <div v-else-if="state === 'ended'" class="flex flex-col items-start gap-2.5 p-4 text-sm text-muted" data-shell-ended>
      <span>Shell ended.</span>
      <UButton ref="again" label="Start again" size="sm" data-shell-start-again @click="startAgain" />
    </div>
    <div v-else class="flex h-full items-center justify-center" data-shell-starting>
      <UIcon name="i-lucide-loader-circle" class="size-4 animate-spin text-muted" />
    </div>
  </div>
</template>
