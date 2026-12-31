<script setup lang="ts">
import type { SessionInfo } from '~/composables/useSessions'
import type { NewWorkPage } from '~/composables/useNewWork'
import { joinArgv } from '~/utils/argv'
import { ATTEMPT_WARNING, SHARED_TREE_WARNING } from '~/utils/clone'
import { chipStep, launchKey, noTaskLine } from '~/utils/launch'
import type { AllowWay } from '~/utils/folderAllow'

const open = defineModel<boolean>('open', { default: false })
const launchModal = useLaunchModal()
const emit = defineEmits<{ launched: [session: SessionInfo] }>()

const msg = useLine()
// What the launch knows (its words, its choices, its start) is the frame's, shared: useNewWork. What looks for an element is here.
const work = useNewWork()
const {
  state, message, onTaskInput, messageError, submitting, starting, error, errorCode,
  cloning, cloneNamed, nameField, sharedTree, missingAgent,
  selected, offered, offersMessage, takesMessage, listNote, runsOnChoice, runAs, showsRunAs,
  yoloShown, yoloOff, accounts, adapter, account, decided, takesAccount, accountsUnread,
  model, modelError, modelNames, modelTwice, argsShown, argsProblem, recipeArgs, runsView,
  capacityQuery, usageOpen, usageFace, note, plainServer, command, localReady, arrived,
  folderPlaceholder, folderSent, folderUnchecked, folderRefusal, cwdRefused,
  moreOpen, hasMore, moreLine,
} = work
const form = ref<HTMLFormElement>()

const YOLO_TIP = 'The agent runs commands and changes files without asking you.'
const usageId = useId()
const modelListId = useId()

// A session started on this computer has arrived: the dialog goes to it.
watch(arrived, (s) => {
  if (!s) return
  open.value = false
  emit('launched', s)
})

// The line under Folder (FolderAllowLine, R30): what the server's check says of the folder, and in the desktop app Allow this folder.
// It is checked again before every launch, and a folder it says cannot be used is not sent.
const folderLine = useTemplateRef<{ check: () => Promise<boolean>; blocks: boolean; way: AllowWay }>('folderLine')
const folderFocused = ref(false)
const lineBlocks = computed(() => !!folderLine.value?.blocks)
function onFolderBlur(e: FocusEvent) {
  const to = e.relatedTarget as Node | null
  if (!to || !(e.currentTarget as HTMLElement | null)?.contains(to)) folderFocused.value = false
}
/** One press allowed the folder: the launch goes on as if it always had been, from Launch. */
function onFolderAllowed() {
  cwdRefused.value = null
  void nextTick(() => form.value?.closest('[role="dialog"]')?.querySelector<HTMLElement>('[data-launch-submit], [data-launch-clone-submit]')?.focus())
}
/**
 * Whether the folder may be launched in, checked now; a folder that cannot be is not sent, and the press puts the focus in Folder, never
 * on the line's button: allowing a folder is a press of its own.
 */
async function folderReady(): Promise<boolean> {
  const line = folderLine.value
  if (!line || folderUnchecked.value) return true
  return line.check()
}
function focusFolder() {
  void nextTick(() => form.value?.querySelector<HTMLInputElement>('[data-dir-input] input')?.focus())
}

// The agents as chips: one Tab stop, the arrows within it (chipStep); a press of the pointer hands the cursor back to the task.
const chipIds = computed(() => offered.value.map((a) => a.id))
const chipTab = (id: string) => ((chipIds.value.includes(state.agentId) ? state.agentId : chipIds.value[0]) === id ? 0 : -1)
function onChipKey(e: KeyboardEvent) {
  const next = chipStep(chipIds.value, state.agentId, e.key)
  if (!next) return
  e.preventDefault()
  state.agentId = next
  void nextTick(() => form.value?.querySelector<HTMLElement>(`[data-launch-agent="${CSS.escape(next)}"]`)?.focus())
}
function pickChip(id: string, e: MouseEvent) {
  state.agentId = id
  // A click of the pointer (detail > 0), not Space or Enter on the chip: the cursor goes back where the next keys belong.
  if (e.detail > 0) void nextTick(() => focusTarget()?.focus())
}

// The cursor starts in `What should it do?` (a clone's in its Name), placed by the dialog's own open-focus hook and, when the field
// is drawn only once the catalog answers, as it appears; never after the person has moved the focus themselves.
let focusPending = false
watch([open, launchModal.asked], ([v]) => {
  if (v) focusPending = true
})
function focusTarget(): HTMLElement | null {
  const root = form.value
  if (!root) return null
  if (cloning.value) return root.querySelector<HTMLElement>('input[data-clone-name]')
  if (takesMessage.value) return root.querySelector<HTMLElement>('textarea[data-launch-message-input]')
  // An agent that takes no task: Launch, in the dialog's footer.
  return selected.value && state.runsOn === 'server' ? (root.closest('[role="dialog"]')?.querySelector<HTMLElement>('[data-launch-submit]') ?? null) : null
}
function placeFocus(): boolean {
  if (!focusPending || !open.value) return false
  const target = focusTarget()
  if (!target) return false
  focusPending = false
  target.focus()
  return true
}
/** The dialog launched a session whose box takes the cursor: closing, it does not hand the cursor back to what opened it. */
let keepCursorAway = false
function onCloseFocus(e: Event) {
  // Opened by the box's All choices: the button pressed there is gone, and what opened the box gets the cursor back.
  const from = launchModal.takeOpener()
  if (keepCursorAway || from) e.preventDefault()
  if (!keepCursorAway) from?.focus()
  keepCursorAway = false
}
function onOpenFocus(e: Event) {
  e.preventDefault()
  // Until the field is drawn the focus waits on the dialog itself, never on its close button, where Enter would close it.
  if (!placeFocus()) (e.target as HTMLElement | null)?.focus()
}
watch([takesMessage, cloning, selected], () => {
  void nextTick(placeFocus)
})
function onFocusIn(e: FocusEvent) {
  if (focusPending && e.target !== focusTarget()) focusPending = false
}

/** Enter in the task box launches (Shift+Enter is a new line), and Ctrl or Cmd+Enter from any field; see launchKey. */
function onKeydown(e: KeyboardEvent) {
  const inTask = (e.target as HTMLElement | null)?.matches?.('textarea[data-launch-message-input]') ?? false
  if (!launchKey(e, inTask)) return
  e.preventDefault()
  e.stopPropagation()
  void submit()
}

/**
 * From the press until the launch is answered or refused the dialog's fields take no input and no focus (inert): the focus goes to the
 * dialog itself, where Escape still closes it and Cancel is a Tab away (Clone… and the rename dialog's rule, #281: never behind the
 * dialog on a button disabled as it sends). The function returned puts it back where it was, for a refusal.
 */
function holdFocus(): () => void {
  const was = import.meta.client ? (document.activeElement as HTMLElement | null) : null
  form.value?.closest<HTMLElement>('[role="dialog"]')?.focus()
  return () => void nextTick(() => was?.isConnected && was.focus())
}

/** What a press reaches here, handed to the shared launch each time. */
const page: NewWorkPage = { emit, holdFocus, folderReady, focusFolder, folderLine: () => folderLine.value, keepCursorAway: () => (keepCursorAway = true) }
const submit = () => work.submit(page)
</script>

<template>
  <UModal
    v-model:open="open"
    :title="cloning ? `Clone ${cloning.name}` : 'Launch agent'"
    :description="cloning ? undefined : 'Start an agent in a folder.'"
    :ui="{ content: 'max-w-xl', body: 'p-0 sm:p-0' }"
    :content="{ onOpenAutoFocus: onOpenFocus, onCloseAutoFocus: onCloseFocus }"
  >
    <template #body>
      <form ref="form" class="flex flex-col gap-4 p-5" :aria-busy="submitting || undefined" :data-launch-clone="cloning ? cloning.id : undefined" @submit.prevent="submit" @keydown.capture="onKeydown" @focusin="onFocusIn">
        <!-- From the press until the launch is answered or refused, nothing here takes input or focus; Cancel stays live. -->
        <div class="contents" :inert="submitting || undefined" data-launch-fields>
          <UAlert v-if="error" color="error" variant="subtle" icon="i-lucide-triangle-alert" :title="error" :data-launch-error-code="errorCode || undefined" data-launch-error />
          <UAlert v-if="missingAgent" color="warning" variant="subtle" icon="i-lucide-triangle-alert" :title="`${missingAgent}, the agent it was launched with, is not offered on this server: it is gone from the catalog or not installed here. Pick an agent to clone with.`" data-clone-missing-agent />
          <UAlert v-if="cloning?.attempt" color="warning" variant="subtle" icon="i-lucide-triangle-alert" :title="ATTEMPT_WARNING" data-clone-attempt />
          <UAlert v-if="sharedTree" color="warning" variant="subtle" icon="i-lucide-triangle-alert" :title="SHARED_TREE_WARNING" data-clone-shared-tree />

          <!-- The agents as chips: one Tab stop, the arrows within it; each says what it is in its tooltip. -->
          <div class="grid grid-cols-2 gap-1.5 sm:grid-cols-3" role="radiogroup" aria-label="Agent" data-launch-agents @keydown="onChipKey">
            <UTooltip v-for="a in offered" :key="a.id" :text="a.description" :disabled="!a.description">
              <button
                type="button"
                role="radio"
                :aria-checked="state.agentId === a.id"
                :tabindex="chipTab(a.id)"
                class="flex min-w-0 items-center gap-2 rounded-md border px-2 py-1.5 text-left text-sm transition-colors max-sm:min-h-11"
                :class="state.agentId === a.id ? 'border-primary bg-primary/5 font-semibold ring-1 ring-primary' : 'border-default font-medium hover:border-accented'"
                :data-launch-agent="a.id"
                @click="pickChip(a.id, $event)"
              >
                <SessionAvatar :agent-id="a.id" size="sm" :solid="state.agentId === a.id" />
                <span class="min-w-0 [overflow-wrap:anywhere]">{{ a.name }}</span>
              </button>
            </UTooltip>
            <p v-if="listNote === 'checking'" class="col-span-full flex items-center gap-2 text-sm text-muted" data-agents-checking>
              <UIcon name="i-lucide-loader-circle" class="size-4 animate-spin" /> Checking which agents are installed here…
            </p>
            <p v-else-if="listNote" class="col-span-full text-sm text-muted" data-none-available>
              <template v-if="listNote === 'none-installed'">No agent in the catalog is installed on this server. <NuxtLink to="/agents" class="underline" @click="open = false">See the Agents page</NuxtLink> for what is missing, or run one on your machine.</template>
              <template v-else>No agents in the catalog.</template>
            </p>
          </div>

          <!-- Name, on the face for every launch, under the agents (#1227): required for a clone and on this computer, optional here. -->
          <UFormField label="Name" name="name" :hint="nameField.hint" :error="nameField.error" :help="nameField.help">
            <UInput v-model="state.name" :placeholder="nameField.placeholder" class="w-full" :data-clone-name="cloning ? '' : undefined" />
          </UFormField>

          <template v-if="state.runsOn === 'server'">
            <UFormField label="Folder" name="cwd" :error="(folderRefusal && !lineBlocks ? folderRefusal.words : lineBlocks) || undefined" data-launch-folder @focusin="folderFocused = true" @focusout="onFolderBlur">
              <DirInput v-model="state.cwd" :placeholder="folderPlaceholder" name="cwd" picker-title="Where the session runs" lined />
              <FolderAllowLine ref="folderLine" :path="folderSent" :focused="folderFocused" :off="folderUnchecked" @use="(p: string) => (state.cwd = p)" @allowed="onFolderAllowed" @leave="open = false" />
              <template v-if="folderRefusal && !lineBlocks" #error>
                <span data-launch-folder-refused>{{ folderRefusal.words }}<template v-if="folderRefusal.settings"> <NuxtLink to="/settings?section=folders" class="underline" data-launch-folder-settings @click="open = false">Settings</NuxtLink>{{ folderRefusal.after }}</template></span>
              </template>
            </UFormField>
            <p v-if="accountsUnread" class="text-xs text-muted" data-launch-accounts-unread>No Account or Model to choose: the accounts could not be read ({{ accountsUnread }}). The server picks the account as for a launch that names none.</p>
            <!-- The account and its usage beside it: on the face, never folded. -->
            <div v-if="capacityQuery" class="flex flex-col gap-2">
              <div v-if="(takesAccount && decided.offered) || usageFace.length" class="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
                <UFormField v-if="takesAccount && decided.offered" label="Account" name="account" orientation="horizontal" :ui="{ root: 'items-center justify-start gap-3', container: 'w-64 max-w-full' }" data-launch-account>
                  <AccountSelect v-model="account" :doc="accounts.doc.value" :adapter="adapter" />
                </UFormField>
                <span v-else class="text-sm font-medium">Account</span>
                <UButton
                  v-if="usageFace.length"
                  color="neutral"
                  variant="ghost"
                  size="xs"
                  :trailing-icon="usageOpen ? 'i-lucide-chevron-up' : 'i-lucide-chevron-down'"
                  class="min-w-0 max-sm:min-h-11"
                  :aria-expanded="usageOpen"
                  :aria-controls="usageId"
                  data-launch-usage
                  @click="usageOpen = !usageOpen"
                >
                  <span class="min-w-0 text-left [overflow-wrap:anywhere]">
                    <template v-for="(part, i) in usageFace" :key="i"><template v-if="i"> · </template><span :class="part.tone === 'error' ? 'text-error' : part.tone === 'warning' ? 'text-warning' : 'text-muted'">{{ part.text }}</span></template>
                  </span>
                </UButton>
              </div>
              <p v-if="note" role="status" class="flex items-start gap-1.5 text-sm [overflow-wrap:anywhere]" :class="note.tone === 'error' ? 'text-error' : 'text-warning'" data-launch-note :data-launch-note-tone="note.tone">
                <UIcon name="i-lucide-triangle-alert" class="mt-0.5 size-4 flex-none" />{{ note.words }}
              </p>
              <div v-show="usageOpen" :id="usageId" data-launch-usage-panel>
                <CapacityPanel :query="capacityQuery" :model="takesAccount ? model : undefined" read-on-open />
              </div>
            </div>
            <UFormField v-if="takesMessage" label="What should it do?" name="message" hint="optional" :error="messageError || undefined" data-launch-message>
              <UTextarea v-model="message" autoresize :rows="2" :maxrows="6" placeholder="Typed to the agent once it starts." class="w-full" enterkeyhint="go" data-launch-message-input @input="onTaskInput" />
            </UFormField>
            <p v-else-if="offersMessage && selected" class="text-sm text-muted" data-launch-no-message>{{ noTaskLine(selected) }}</p>
          </template>

          <template v-else>
            <UFormField v-if="selected?.allowArgs" label="Extra arguments" name="args">
              <UInput v-model="state.args" placeholder="--model opus" autocapitalize="off" autocorrect="off" spellcheck="false" class="w-full font-mono" />
            </UFormField>
            <UFormField label="Run this in a terminal on this computer" name="command">
              <CodeBlock :commands="[command]" wrap :disabled="!localReady" copy-title="Command copied" copy-description="It carries your workbench token; keep it private." />
              <template #hint><span>carries your workbench token; keep it private</span></template>
            </UFormField>
            <p v-if="plainServer" class="flex items-start gap-1.5 text-xs leading-relaxed text-warning" data-insecure-notice>
              <UIcon name="i-lucide-triangle-alert" class="mt-0.5 size-3.5 flex-none" />
              <span>
                This workbench is plain <code class="font-mono">http://</code> on another machine, so the command carries <code class="font-mono">--insecure</code>: the host refuses such a server without it, and what passes between them, the session's output and its viewers'
                keys among it, travels in the clear and unverified. Serve the workbench over https to do without the flag.
              </span>
            </p>
            <p class="text-xs leading-relaxed text-muted">The session appears here as <b class="text-default">hosted</b> as soon as it connects, and this dialog closes; your terminal stays attached to it.</p>
          </template>

          <MoreOptions v-if="hasMore" v-model:open="moreOpen" data-launch-more>
            <template v-if="showsRunAs" #end><RunAsChoice v-model="runAs" orientation="horizontal" :ui="{ root: 'items-center gap-3', wrapper: 'flex-none' }" /></template>
            <template v-if="moreLine" #line><code class="font-mono whitespace-pre-wrap [overflow-wrap:anywhere]" data-launch-more-line>{{ moreLine }}</code></template>
            <UFormField v-if="runsOnChoice" label="Where it runs" name="runsOn" data-runs-on>
              <div class="grid grid-cols-2 rounded-md bg-elevated p-0.5 text-sm">
                <button type="button" class="rounded py-1.5 transition-colors" :class="state.runsOn === 'server' ? 'bg-default font-semibold shadow-xs ring-1 ring-default' : 'text-muted'" @click="state.runsOn = 'server'">On this server</button>
                <button type="button" class="rounded py-1.5 transition-colors" :class="state.runsOn === 'local' ? 'bg-default font-semibold shadow-xs ring-1 ring-default' : 'text-muted'" @click="state.runsOn = 'local'">On this computer</button>
              </div>
            </UFormField>
            <template v-if="state.runsOn === 'server'">
              <!-- Model alone (Name is on the face, #1227): half the row from sm up, as wide as it was, for a model's short name. -->
              <div v-if="takesAccount" class="grid gap-4 sm:grid-cols-2">
                <UFormField label="Model" name="model" :error="modelError || undefined" data-launch-model>
                  <ModelField v-model="model" :agent="selected ? { id: selected.id, name: selected.name, version: selected.identity?.version } : null" :recent="modelNames" placeholder="The agent's choice" autocapitalize="off" autocorrect="off" spellcheck="false" :list="modelNames.length ? modelListId : undefined" data-launch-model-input />
                  <datalist v-if="modelNames.length" :id="modelListId" data-launch-model-names>
                    <option v-for="n in modelNames" :key="n" :value="n" />
                  </datalist>
                </UFormField>
              </div>
              <div v-if="argsShown" class="flex flex-col gap-1.5">
                <UFormField
                  label="Extra arguments"
                  name="args"
                  :hint="selected?.allowArgs ? undefined : 'this agent takes no extra arguments now'"
                  :help="selected?.allowArgs ? undefined : 'Recorded at its launch: the server refuses a clone with them; clear them to clone without'"
                  :error="modelTwice || undefined"
                  data-launch-args-field
                >
                  <AgentArgsField v-model="state.args" :agent="selected?.allowArgs ? { id: selected.id, name: selected.name, version: selected.identity?.version } : null" :model-field="takesAccount" :yolo-args="recipeArgs" :cwd="state.cwd" above @problem="argsProblem = $event" autocapitalize="off" autocorrect="off" spellcheck="false" data-launch-args />
                </UFormField>
                <p v-if="selected?.allowArgs && runsView.argv.length" class="text-xs text-muted [overflow-wrap:anywhere]" data-launch-runs>
                  Runs: <code class="font-mono" data-mono="command">{{ joinArgv(runsView.argv) }}</code><template v-if="takesAccount && model.trim()"> · model {{ model.trim() }}</template>
                </p>
              </div>
            </template>
          </MoreOptions>
          <div v-else-if="showsRunAs" class="flex min-w-0 justify-end">
            <!-- A fold that holds nothing is not drawn; Run as stays where it was, at the right end of that row. -->
            <RunAsChoice v-model="runAs" orientation="horizontal" :ui="{ root: 'items-center gap-3', wrapper: 'flex-none' }" />
          </div>
        </div>
      </form>
    </template>
    <template #footer>
      <!-- Yolo beside Launch: one press, on the face, the same words on and off; on a phone it takes its own line above the buttons. -->
      <div class="flex w-full flex-wrap items-center gap-x-4 gap-y-3">
        <span v-if="localReady" class="flex items-center gap-2 text-xs text-muted"><span class="size-1.5 rounded-full bg-warning animate-pulse" aria-hidden="true" />Waiting for your machine…</span>
        <UTooltip v-else-if="state.runsOn === 'server'" :text="YOLO_TIP">
          <div class="flex min-w-0 items-center max-sm:min-h-11" :inert="submitting || undefined" data-launch-yolo>
            <USwitch v-model="yoloShown" :disabled="!!yoloOff" :ui="{ label: 'font-medium' }" data-yolo-switch>
              <template #label>Yolo <span class="font-normal text-muted" data-yolo-words>{{ yoloOff || 'skips permission prompts' }}</span></template>
            </USwitch>
          </div>
        </UTooltip>
        <div class="ms-auto flex items-center gap-2">
          <UButton label="Cancel" color="neutral" variant="ghost" class="max-sm:min-h-11" @click="open = false" />
          <UButton v-if="cloning" label="Clone" icon="i-lucide-copy" :loading="submitting" :disabled="!state.agentId || !!cloneNamed.problem" class="max-sm:min-h-11" data-launch-clone-submit @click="submit" />
          <UButton v-else-if="state.runsOn === 'server'" label="Launch" icon="i-lucide-play" :loading="submitting || starting" :disabled="!state.agentId || !!messageError || (argsShown && !!argsProblem)" class="max-sm:min-h-11" data-launch-submit @click="submit" />
        </div>
      </div>
    </template>
  </UModal>
</template>
