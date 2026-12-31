<script setup lang="ts">
import type { SessionInfo } from '~/composables/useSessions'
import type { NewWorkPage } from '~/composables/useNewWork'
import { SHELL_ID } from '~/utils/agents'
import { chipStep, launchKey } from '~/utils/launch'
import { folderChips, folderName, keyLetters, PLACES, placeKey, readLine, restsPageKeys, type FolderChip, type Place } from '~/utils/newWork'
import type { AllowWay } from '~/utils/folderAllow'

/**
 * The box that New work opens (docs/design/system.md, The box that starts work): what you want, who does it and where, and Start. What
 * it knows is the shared launch (useNewWork), the Launch agent dialog's too: All choices shows that dialog over the same opening. What
 * looks for an element is here.
 */
const open = defineModel<boolean>('open', { default: false })
const emit = defineEmits<{ launched: [session: SessionInfo] }>()
const work = useNewWork()
const {
  state, message, onTaskInput, messageError, hasWords, submitting, starting, launchable, error, errorCode,
  offered, listNote, yoloShown, yoloOff, note, nameField, argsProblem, argsShown, whoSays, modelError, modelTwice, selected,
  folderPlaceholder, folderSent, folderUnchecked, folderRefusal, cwdRefused, usedFolders, folderNow, folderChosen, readFolder, runsOnChoice, enterSays, runAs,
  place, moveTo, keeping, keepable, keepAt, keepLetters, keepFree, lettersWrong,
} = work
const whoId = useId()
const root = useTemplateRef<HTMLElement>('root')
const box = () => root.value?.closest<HTMLElement>('[role="dialog"]') ?? null
const find = (selector: string) => box()?.querySelector<HTMLElement>(selector) ?? null
const WORDS = 'textarea[data-new-work-words]'

// The folder's line (FolderAllowLine), as the dialog has it: checked again before every start.
const folderLine = useTemplateRef<{ check: () => Promise<boolean>; blocks: boolean; way: AllowWay }>('folderLine')
const lineBlocks = computed(() => !!folderLine.value?.blocks)
function onFolderAllowed() {
  cwdRefused.value = null
  void readFolder()
  void nextTick(() => find('[data-new-work-start]')?.focus())
}
async function folderReady(): Promise<boolean> {
  return !folderLine.value || folderUnchecked.value || folderLine.value.check()
}
function focusFolder() {
  another.value = true
  void nextTick(() => find('[data-dir-input] input')?.focus())
}

// Where: the folders used last as chips, and the field for any other behind the last button. The chosen folder that is not among them
// stands at the end; while the field is open, and once another chip is pressed, the one that stood there does.
const phone = useIsPhone()
const another = ref(false)
const stood = ref<{ path: string; branch?: string } | null>(null)
const isUsed = (path: string) => folderChips(usedFolders.value, null, phone.value).some((f) => f.path === path)
const atEnd = computed(() => (another.value || !folderChosen.value || isUsed(folderChosen.value) ? stood.value : { path: folderChosen.value, branch: folderNow.value?.branch }))
const folders = computed(() => folderChips(usedFolders.value, atEnd.value, phone.value))
/** The branch of the chosen folder is the one read last, as the line beside Enter says it. */
const branchOf = (f: FolderChip) => (f.path === folderChosen.value && folderNow.value?.state ? folderNow.value.branch : f.branch)
const chosenIn = computed(() => folders.value.some((f) => f.path === folderChosen.value))
const folderTab = (path: string, i: number) => ((chosenIn.value ? path === folderChosen.value : i === 0) ? 0 : -1)
watch(open, (shown) => {
  if (!shown) return
  another.value = false
  stood.value = null
})
function pickFolder(path: string, e?: MouseEvent) {
  stood.value = atEnd.value
  another.value = false
  state.cwd = path
  if (e && e.detail > 0) find(WORDS)?.focus()
}
function onFolderKey(e: KeyboardEvent) {
  const next = chipStep(folders.value.map((f) => f.path), folderChosen.value, e.key)
  if (!next) return
  e.preventDefault()
  pickFolder(next)
  void nextTick(() => find(`[data-folder-chip="${CSS.escape(next)}"]`)?.focus())
}
function toggleAnother() {
  if (another.value) return void (another.value = false)
  stood.value = atEnd.value
  focusFolder()
}
/** The dialog on its choice of this computer, with what was written. */
function onThisComputer() {
  state.runsOn = 'local'
  allChoices()
}

// The agents as chips: one Tab stop, the arrows within it; a press of the pointer hands the cursor back to the words.
// The shell, which is no agent, stands last.
const chips = computed(() => [...offered.value.filter((a) => a.id !== SHELL_ID), ...offered.value.filter((a) => a.id === SHELL_ID)])
const chipIds = computed(() => chips.value.map((a) => a.id))
// The line under Who opens what it says in place; a problem inside opens it, so that none is said out of sight.
const whoOpen = ref(false)
const whoFields = useId()
watch([open, () => !!modelError.value || !!modelTwice.value || !!argsProblem.value], ([shown, bad], [was]) => {
  if (shown && (bad || !was)) whoOpen.value = bad
})

const chipTab = (id: string) => ((chipIds.value.includes(state.agentId) ? state.agentId : chipIds.value[0]) === id ? 0 : -1)
function onChipKey(e: KeyboardEvent) {
  const next = chipStep(chipIds.value, state.agentId, e.key)
  if (!next) return
  e.preventDefault()
  state.agentId = next
  void nextTick(() => find(`[data-launch-agent="${CSS.escape(next)}"]`)?.focus())
}
function pickChip(id: string, e: MouseEvent) {
  state.agentId = id
  if (e.detail > 0) find(WORDS)?.focus()
}

// The cursor: in the words as the box opens, and as it closes back on what opened it, unless the new session takes it or All choices
// shows the dialog (which then gives it back itself).
let opener: HTMLElement | null = null
let keepCursorAway = false
function onOpenFocus(e: Event) {
  e.preventDefault()
  opener = document.activeElement as HTMLElement | null
  find(WORDS)?.focus()
}
function onCloseFocus(e: Event) {
  if (keepCursorAway) e.preventDefault()
  keepCursorAway = false
}
function allChoices() {
  keepCursorAway = true
  work.allChoices(opener)
}

/** From the press until its answer the fields take no input; the focus waits on the box itself, where Escape still closes it. */
function holdFocus(): () => void {
  const was = document.activeElement as HTMLElement | null
  box()?.focus()
  return () => void nextTick(() => was?.isConnected && was.focus())
}
const page: NewWorkPage = { emit, holdFocus, folderReady, focusFolder, folderLine: () => folderLine.value, keepCursorAway: () => (keepCursorAway = true) }
const start = () => void work.submit(page)
const keep = () => void work.keep(page)

// A folder with no project in Dispatch: the letters of the one made for it, or a project that names no folder yet.
const NEW_PROJECT = 'new'
const keepProjects = computed(() => [{ label: 'A new project', value: NEW_PROJECT }, ...(keepAt.value?.free ?? []).map((p) => ({ label: `${p.key} · ${p.name}`, value: p.key }))])
const keepInto = computed({ get: () => keepFree.value || NEW_PROJECT, set: (v: string) => (keepFree.value = v === NEW_PROJECT ? '' : v) })
const letters = computed({ get: () => keepLetters.value, set: (v: string) => (keepLetters.value = keyLetters(v)) })

// The switch: one Tab stop, the arrows within it. Moved by its key the cursor stays where it is, unless its field is not drawn on the
// other choice; pressed with the pointer it goes back to the words.
const onStart = computed(() => place.value === 'start')
function move(to: Place, words = false) {
  moveTo(to)
  void nextTick(() => {
    if (words || !box()?.contains(document.activeElement) || document.activeElement === box()) find(WORDS)?.focus()
  })
}
function onPlaceKey(e: KeyboardEvent) {
  const next = chipStep(PLACES.map((p) => p.id), place.value, e.key) as Place | undefined
  if (!next) return
  e.preventDefault()
  moveTo(next)
  void nextTick(() => find(`[data-new-work-place="${next}"]`)?.focus())
}

/** Whether Enter starts now: with words an agent that takes them, with none a shell; else only the Start button does. */
const enterStarts = computed(() => onStart.value && launchable.value && (hasWords.value || (state.agentId === SHELL_ID && !message.value.trim())))

// The line beside Enter: drawn with its button (the way), and said once more to a screen reader as its words change.
const line = computed(() => enterSays(phone.value))
const lineSaid = computed(() => line.value.map((p) => p.text).join(''))
const otherWay = () => (runAs.value = runAs.value === 'protocol' ? 'terminal' : 'protocol')

/** Alt with its digit moves the switch. Enter in the words, in Name and in the letters does what the switch says, and Ctrl or Cmd+Enter from any field; a plain Enter is never a new line in the words. */
function onKeyCapture(e: KeyboardEvent) {
  const to = placeKey(e)
  if (to) {
    e.preventDefault()
    if (!submitting.value) move(to)
    return
  }
  const at = e.target as HTMLElement | null
  const inWords = !!at?.matches?.(WORDS)
  const starts = launchKey(e, inWords || !!at?.matches?.('input[data-new-work-name], input[data-new-work-letters]'))
  if (starts || (inWords && e.key === 'Enter' && !e.shiftKey && !e.isComposing && e.keyCode !== 229)) e.preventDefault()
  if (!starts) return
  e.stopPropagation()
  if (!onStart.value) keep()
  else if (enterStarts.value) start()
}
/** A plain key pressed outside a text field is not the page's behind. */
function onKey(e: KeyboardEvent) {
  if (restsPageKeys(e, !!(e.target as HTMLElement | null)?.closest?.('input, textarea, [contenteditable]'))) e.stopPropagation()
}
const content = { onOpenAutoFocus: onOpenFocus, onCloseAutoFocus: onCloseFocus, onKeydownCapture: onKeyCapture, onKeydown: onKey }
</script>

<template>
  <UModal v-model:open="open" title="What's next?" :ui="{ content: 'max-w-xl', body: 'p-0 sm:p-0', footer: 'p-4 sm:px-5' }" :content="content">
    <template #body>
      <div ref="root" class="flex flex-col gap-4 p-4 sm:p-5" :aria-busy="submitting || undefined" :inert="submitting || undefined" data-new-work>
        <UAlert v-if="error" color="error" variant="subtle" icon="i-lucide-triangle-alert" :title="error" :data-launch-error-code="errorCode || undefined" data-launch-error />
        <div class="grid grid-cols-2 gap-1 rounded-md bg-elevated p-1" role="radiogroup" aria-label="What Enter does" data-new-work-switch @keydown="onPlaceKey">
          <button
            v-for="p in PLACES"
            :key="p.id"
            type="button"
            role="radio"
            :aria-checked="place === p.id"
            :tabindex="place === p.id ? 0 : -1"
            :aria-keyshortcuts="`Alt+${p.digit}`"
            class="flex min-w-0 items-center justify-center gap-2 rounded px-2 py-1 text-sm transition-colors max-sm:min-h-11"
            :class="place === p.id ? 'bg-default font-semibold text-highlighted ring-1 ring-primary' : 'font-medium text-default hover:bg-accented/50'"
            :data-new-work-place="p.id"
            @click="move(p.id, $event.detail > 0)"
          >
            <span class="min-w-0 [overflow-wrap:anywhere]">{{ p.label }}</span>
            <span class="flex flex-none items-center gap-0.5 max-sm:hidden" aria-hidden="true"><UKbd value="alt" size="sm" /><UKbd :value="p.digit" size="sm" /></span>
          </button>
        </div>
        <div class="flex flex-col gap-2">
          <UFormField name="words" :error="(onStart && messageError) || undefined">
            <UTextarea v-model="message" autoresize :rows="3" :maxrows="6" :placeholder="onStart ? 'Write it as you would to a colleague' : 'Say what should be done one day'" aria-label="What's next?" class="w-full" enterkeyhint="go" data-new-work-words @input="onTaskInput" />
          </UFormField>
          <UFormField v-if="onStart" label="Name" name="name" orientation="horizontal" :ui="{ root: 'items-center justify-start gap-3', container: 'min-w-0 flex-1', label: 'text-muted' }">
            <UInput v-model="state.name" size="sm" :placeholder="nameField.placeholder" class="w-full" data-new-work-name />
          </UFormField>
        </div>

        <div v-if="onStart" class="flex flex-col gap-1.5">
          <span :id="whoId" class="text-sm font-medium">Who</span>
          <div class="flex flex-wrap gap-1.5" role="radiogroup" :aria-labelledby="whoId" data-new-work-who @keydown="onChipKey">
            <UTooltip v-for="a in chips" :key="a.id" :text="a.description" :disabled="!a.description">
              <button
                type="button"
                role="radio"
                :aria-checked="state.agentId === a.id"
                :tabindex="chipTab(a.id)"
                class="flex min-w-0 max-w-full items-center gap-2 rounded-md border px-2 py-1 text-left text-sm transition-colors max-sm:min-h-11"
                :class="state.agentId === a.id ? 'border-primary bg-primary/5 font-semibold ring-1 ring-primary' : 'border-default font-medium hover:border-accented'"
                :data-launch-agent="a.id"
                @click="pickChip(a.id, $event)"
              >
                <SessionAvatar :agent-id="a.id" size="sm" :solid="state.agentId === a.id" />
                <span class="min-w-0 [overflow-wrap:anywhere]">{{ a.id === SHELL_ID ? 'A shell' : a.name }}</span>
              </button>
            </UTooltip>
            <p v-if="listNote === 'checking'" class="flex items-center gap-2 text-sm text-muted" data-agents-checking>
              <UIcon name="i-lucide-loader-circle" class="size-4 animate-spin" /> Checking which agents are installed here…
            </p>
            <p v-else-if="listNote" class="text-sm text-muted" data-none-available>
              <template v-if="listNote === 'none-installed'">No agent in the catalog is installed on this server. <NuxtLink to="/agents" class="underline" @click="open = false">See the Agents page</NuxtLink> for what is missing.</template>
              <template v-else>No agents in the catalog.</template>
            </p>
          </div>
          <p v-if="state.agentId === SHELL_ID" class="text-sm text-muted" data-new-work-shell>A program of its own, not an agent</p>
          <button
            v-if="whoSays"
            type="button"
            class="flex min-w-0 items-center gap-1 self-start text-left text-sm text-muted hover:text-default max-sm:min-h-11"
            :aria-expanded="whoOpen"
            :aria-controls="whoFields"
            data-new-work-with
            @click="whoOpen = !whoOpen"
          >
            <span class="min-w-0 [overflow-wrap:anywhere]">{{ whoSays }}</span>
            <UIcon :name="whoOpen ? 'i-lucide-chevron-up' : 'i-lucide-chevron-down'" class="size-4 flex-none" />
          </button>
          <div v-if="whoSays" v-show="whoOpen" :id="whoFields" class="flex flex-col gap-3 rounded-md border border-default p-3" data-new-work-who-fields>
            <p class="text-sm font-medium">{{ selected?.id === SHELL_ID ? 'A shell' : selected?.name }}, this time</p>
            <LaunchModel />
            <LaunchAccount no-note />
            <LaunchArgs label="More arguments" />
          </div>
          <p v-if="note" role="status" class="flex items-start gap-1.5 text-sm [overflow-wrap:anywhere]" :class="note.tone === 'error' ? 'text-error' : 'text-warning'" data-launch-note :data-launch-note-tone="note.tone">
            <UIcon name="i-lucide-triangle-alert" class="mt-0.5 size-4 flex-none" />{{ note.words }}
          </p>
        </div>

        <UFormField label="Where" name="cwd" :error="(folderRefusal && !lineBlocks ? folderRefusal.words : lineBlocks) || undefined" data-new-work-where>
          <div class="flex flex-wrap items-center gap-1.5">
            <div v-if="folders.length" class="contents" role="radiogroup" aria-label="Where" data-new-work-folders @keydown="onFolderKey">
              <UTooltip v-for="(f, i) in folders" :key="f.path" :text="f.path">
                <button
                  type="button"
                  role="radio"
                  :aria-checked="f.path === folderChosen"
                  :tabindex="folderTab(f.path, i)"
                  class="flex min-w-0 max-w-full items-baseline gap-1.5 rounded-md border px-2 py-1 text-left text-sm transition-colors max-sm:min-h-11 max-sm:items-center"
                  :class="f.path === folderChosen ? 'border-primary bg-primary/5 font-semibold ring-1 ring-primary' : 'border-default font-medium hover:border-accented'"
                  :data-folder-chip="f.path"
                  @click="pickFolder(f.path, $event)"
                >
                  <span class="min-w-0 [overflow-wrap:anywhere]">{{ f.label }}</span>
                  <span v-if="branchOf(f)" class="min-w-0 truncate text-xs font-normal text-muted" data-folder-branch>{{ branchOf(f) }}</span>
                </button>
              </UTooltip>
            </div>
            <button type="button" class="rounded-md border border-dashed border-accented px-2 py-1 text-sm text-muted hover:text-default max-sm:min-h-11" :aria-expanded="another" data-new-work-another @click="toggleAnother">{{ runsOnChoice && onStart ? 'Another folder or machine' : 'Another folder' }}</button>
          </div>
          <div v-if="another" class="mt-2 flex flex-col gap-1.5" data-new-work-another-panel>
            <!-- Above the field, whose list opens under it as it gets the cursor. -->
            <UButton v-if="runsOnChoice && onStart" label="On this computer" icon="i-lucide-laptop" color="neutral" variant="outline" size="sm" class="self-start max-sm:min-h-11" data-new-work-local @click="onThisComputer" />
            <DirInput v-model="state.cwd" :placeholder="folderPlaceholder" name="cwd" picker-title="Where the session runs" lined />
            <p v-if="state.cwd && readLine(folderNow)" class="text-sm text-muted [overflow-wrap:anywhere]" data-new-work-read>{{ readLine(folderNow) }}</p>
          </div>
          <FolderAllowLine ref="folderLine" :path="folderSent" :off="folderUnchecked" @use="(p: string) => (state.cwd = p)" @allowed="onFolderAllowed" @leave="open = false" />
          <template v-if="folderRefusal && !lineBlocks" #error>
            <span data-launch-folder-refused>{{ folderRefusal.words }}<template v-if="folderRefusal.settings"> <NuxtLink to="/settings?section=folders" class="underline" @click="open = false">Settings</NuxtLink>{{ folderRefusal.after }}</template></span>
          </template>
        </UFormField>

        <div v-if="keepAt && !keepAt.project" class="flex flex-col gap-1.5 text-sm" data-new-work-project>
          <p class="text-muted [overflow-wrap:anywhere]">{{ folderName(keepAt.folder) }} has no project in Dispatch yet. Its first ticket makes one.</p>
          <div class="flex flex-wrap items-start gap-3">
            <UFormField v-if="keepAt.free?.length" label="Project" name="keepProject" class="min-w-0">
              <USelect v-model="keepInto" :items="keepProjects" size="sm" class="w-56 max-w-full" data-new-work-into />
            </UFormField>
            <UFormField v-if="!keepFree" label="Letters of its tickets" name="keepLetters" :error="lettersWrong || undefined">
              <UInput v-model="letters" size="sm" class="w-28" :ui="{ base: 'font-mono' }" autocomplete="off" spellcheck="false" data-new-work-letters />
            </UFormField>
          </div>
        </div>
      </div>
    </template>
    <template #footer>
      <div class="flex w-full flex-col gap-3">
        <div v-if="onStart" class="flex w-full flex-wrap items-center gap-x-4 gap-y-2">
          <UTooltip text="The agent runs commands and changes files without asking you.">
            <div class="flex min-w-0 items-center max-sm:min-h-11" :inert="submitting || undefined" data-launch-yolo>
              <USwitch v-model="yoloShown" :disabled="!!yoloOff" :ui="{ label: 'font-medium' }" data-yolo-switch>
                <template #label>Yolo <span class="font-normal text-muted" data-yolo-words>{{ yoloOff || 'runs without asking' }}</span></template>
              </USwitch>
            </div>
          </UTooltip>
          <div class="ms-auto" :inert="submitting || undefined">
            <UButton label="All choices" color="neutral" variant="ghost" class="max-sm:min-h-11" data-new-work-all @click="allChoices" />
          </div>
        </div>
        <div class="flex w-full items-center gap-3 max-sm:flex-col max-sm:items-stretch" :inert="submitting || undefined">
          <p class="min-w-0 flex-1 text-sm text-muted [overflow-wrap:anywhere]" data-new-work-line>
            <template v-for="(p, i) in line" :key="i">
              <b v-if="p.kind === 'strong'" class="font-semibold text-highlighted">{{ p.text }}</b>
              <span v-else-if="p.kind === 'folder'" class="font-medium text-default" :title="p.title" data-line-folder>{{ p.text }}</span>
              <button v-else-if="p.kind === 'way'" type="button" class="font-medium text-default underline decoration-dotted underline-offset-2 hover:decoration-solid" data-line-way @click="otherWay">{{ p.text }}</button>
              <template v-else>{{ p.text }}</template>
            </template>
          </p>
          <span class="sr-only" aria-live="polite" data-new-work-said>{{ lineSaid }}</span>
          <UButton v-if="!onStart" label="Keep in Dispatch" icon="i-lucide-ticket" :loading="keeping" :disabled="!keepable" class="justify-center max-sm:min-h-11" data-new-work-keep @click="keep">
            <template v-if="keepable" #trailing><UKbd value="enter" size="sm" class="max-sm:hidden" data-new-work-enter /></template>
          </UButton>
          <UButton v-else label="Start" icon="i-lucide-play" :loading="submitting || starting" :disabled="!state.agentId || !!messageError || (argsShown && !!argsProblem)" class="justify-center max-sm:min-h-11" data-new-work-start @click="start">
            <template v-if="enterStarts" #trailing><UKbd value="enter" size="sm" class="max-sm:hidden" data-new-work-enter /></template>
          </UButton>
        </div>
      </div>
    </template>
  </UModal>
</template>
