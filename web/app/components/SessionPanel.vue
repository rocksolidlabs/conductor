<script setup lang="ts">
import type { ActivityEntry, FileRequester } from '~/utils/protocol'
import type { SessionDetails } from '~/utils/inspector'
import type { TouchedRow } from '~/utils/touched'
import { approvalsWords, codeFirstLine, codeHead, viewWords } from '~/utils/chatCode'

/**
 * The side panel's Session view (#1251): what the session is (its agent, its host, who launched it, the way it runs with the messages
 * people sent, its approvals); the code its chat holds, each block a row that brings it into view (`showCode`, its id) with its own
 * Copy; the files the agent read or changed, the rows and the press of Activity's Files filter (TouchedList); and for a chat, at the
 * foot, what Chat is: the sentences the first-time note said, and the agent's site.
 *
 * `rows` are the touched files where the inspector holds them; without them (the sheet below xl) the view reads its own (useTouched
 * over `request`, `cwd` and `activity`), from the moment it is drawn.
 */
const props = defineProps<{ details: SessionDetails; rows?: TouchedRow[]; request?: FileRequester; cwd?: string; activity?: ActivityEntry[] }>()
const emit = defineEmits<{ openFile: [path: string]; showCode: [id: string] }>()

const own = props.rows === undefined && props.request ? useTouched(props.request, () => props.cwd, () => props.activity) : null
onMounted(() => void own?.load())
const touched = computed(() => props.rows ?? own?.rows.value ?? [])
const copy = useCopy()
const chat = computed(() => props.details.way === 'protocol')
const siteHost = computed(() => {
  const site = props.details.about?.site
  try {
    return site?.startsWith('https://') ? new URL(site).host : ''
  } catch {
    return ''
  }
})
</script>

<template>
  <div class="flex min-h-0 flex-1 flex-col gap-5 overflow-y-auto p-4" data-session-panel>
    <section class="flex flex-col gap-2" data-session-facts>
      <h3 class="text-[11px] font-semibold uppercase tracking-wider text-muted">Session</h3>
      <dl class="grid grid-cols-[88px_minmax(0,1fr)] gap-x-3 gap-y-1.5 text-[13px]">
        <dt class="text-muted">Agent</dt>
        <dd class="min-w-0 break-words text-highlighted" data-session-fact="agent">{{ details.agent }}</dd>
        <template v-if="details.host">
          <dt class="text-muted">Host</dt>
          <dd class="min-w-0 break-all font-mono text-xs leading-5" data-mono="id" data-session-fact="host">{{ details.host }}</dd>
        </template>
        <template v-if="details.launchedBy">
          <dt class="text-muted">Launched by</dt>
          <dd class="min-w-0 break-words" data-session-fact="launched-by"><bdi>{{ details.launchedBy }}</bdi></dd>
        </template>
        <dt class="text-muted">View</dt>
        <dd class="min-w-0" data-session-fact="view">{{ viewWords(details.way, details.messages) }}</dd>
        <dt class="text-muted">Approvals</dt>
        <dd class="min-w-0" data-session-fact="approvals">{{ approvalsWords(details.yolo) }}</dd>
      </dl>
    </section>

    <section v-if="chat && details.codes.length" class="flex flex-col gap-2" data-session-codes>
      <h3 class="text-[11px] font-semibold uppercase tracking-wider text-muted">Code in this chat · {{ details.codes.length }}</h3>
      <div v-for="c in details.codes" :key="c.id" class="flex items-center gap-2.5 rounded-md border border-default py-1.5 pr-1.5 pl-2.5" :data-session-code="c.id">
        <button type="button" class="flex min-w-0 flex-1 flex-col items-stretch gap-0.5 rounded-sm py-0.5 text-left" data-session-code-show @click="emit('showCode', c.id)">
          <code class="truncate font-mono text-xs font-medium text-highlighted" :title="codeFirstLine(c.code)">{{ codeFirstLine(c.code) }}</code>
          <span class="text-xs text-muted">{{ codeHead(c) }}</span>
        </button>
        <UButton v-if="c.copy !== null" label="Copy" size="xs" color="primary" variant="link" class="flex-none pointer-coarse:min-h-11" data-session-code-copy @click="copy(c.copy)" />
      </div>
    </section>

    <section class="flex flex-col gap-2" data-session-tools>
      <h3 class="text-[11px] font-semibold uppercase tracking-wider text-muted">Tool calls</h3>
      <p v-if="!touched.length" class="text-[13px] text-muted" data-session-tools-empty>No tool calls in this {{ chat ? 'chat' : 'session' }} yet. Files the agent reads or changes are listed here.</p>
      <TouchedList v-else :rows="touched" class="-mx-4" @open="emit('openFile', $event)" />
    </section>

    <section v-if="details.about" class="mt-auto flex flex-col gap-1.5 border-t border-default pt-4 text-xs text-muted" data-session-about>
      <h3 class="text-[11px] font-semibold uppercase tracking-wider text-muted">About Chat</h3>
      <p data-chat-terms-first>Chat runs the agent's own non-interactive mode with its existing sign-in; the agent's terms decide how that may be used and counted.</p>
      <p v-if="!details.about.ownServers" data-chat-terms-second>In Chat the agent has Conductor's tools only; your own tool servers stay in its terminal.</p>
      <ULink v-if="details.about.site && siteHost" :to="details.about.site" target="_blank" rel="noopener noreferrer" class="w-fit font-medium text-primary underline underline-offset-2" data-chat-terms-site>{{ siteHost }}</ULink>
    </section>
  </div>
</template>
