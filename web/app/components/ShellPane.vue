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
const terminal = ref<{ focus: () => void } | null>(null)
const again = ref<{ $el?: HTMLElement } | null>(null)
let wantFocus = false
let gone = false
onBeforeUnmount(() => (gone = true))

/** The refusals that mean this session has no shell to give: the page shows none (docs/protocol.md, the Shell's route). */
const NO_SHELL = new Set(['session_ended', ERR_SHELL_NOT_HERE, 'switchyard', 'not_found'])

async function start() {
  state.value = 'starting'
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
  }
  if (wantFocus) void nextTick(focus)
}
onMounted(start)
/** Start again: a new shell in the same folder, the cursor in it once it is up. */
function startAgain() {
  void start()
  wantFocus = true
}

function onStatus(status: string) {
  if (status === 'exited' || status === 'stopped') state.value = 'ended'
}
function onClosed(info: CloseInfo) {
  // 4410: the shell ended (or ended before this connection); 4404: the session is gone.
  if (info.code === CloseCode.SessionEnded || info.code === CloseCode.NotFound) state.value = 'ended'
}

/** The cursor in the shell, or on Start again once it ended; asked while the shell is still being started, once it is. */
function focus() {
  wantFocus = state.value === 'starting'
  if (state.value === 'live') terminal.value?.focus()
  else if (state.value === 'ended') again.value?.$el?.focus()
}
defineExpose({ focus })
</script>

<template>
  <div class="h-full w-full" :data-shell-state="state">
    <TerminalView v-if="state === 'live'" ref="terminal" :key="round" :create-transport="() => shell(sessionId, admin.token.value)" :auto-focus="false" data-shell-terminal @status="onStatus" @closed="onClosed" />
    <div v-else-if="state === 'ended'" class="flex flex-col items-start gap-2.5 p-4 text-sm text-muted" data-shell-ended>
      <span>Shell ended.</span>
      <UButton ref="again" label="Start again" size="sm" data-shell-start-again @click="startAgain" />
    </div>
    <div v-else class="flex h-full items-center justify-center" data-shell-starting>
      <UIcon name="i-lucide-loader-circle" class="size-4 animate-spin text-muted" />
    </div>
  </div>
</template>
