<script setup lang="ts">
import type { ScopeItem } from '~/utils/chat'
import { chatBytes, chatCounter, chatTooLong, cleanChatText } from '~/utils/chat'
import { MAX_SUBMIT, OPERATOR_ONLY_LINE } from '~/utils/protocol'
import { giveFocusBack, type ReplyTaken } from '~/utils/reply'
import { BOX_LINES, OwnLines, RowDrafts } from '~/utils/rowDrafts'
import { afterPick, expandsLine, freeHeld, listsOpen, markInput } from '~/utils/boxLine'
import { boxKey, commandAt, commandRows, fileRows, mentionAt, offeredCommands, outsideMention, pickCommand, pickMention, type CommandWord, type Mention, type MenuRow } from '~/utils/chatBoxMenu'
import type { AgentCommand } from '~/utils/protocol'
import { onWidthChange } from '~/utils/widthChange'

/**
 * Where a message is written (design 2a, 2c, 2e): Enter sends, Shift+Enter is
 * a new line (on a phone the keyboard's own key), a counter shows past 1.5
 * KiB, To agent sends and types it into the agent (a controller's). On a
 * run's chat the menu beside Send says where it goes: chat only, or also
 * typed into a member (`scopeItems`), a member that cannot take it disabled
 * with why. Offline, it says messages go once the connection is back, and
 * keeps taking them.
 */
const props = withDefaults(
  defineProps<{
    disabled?: boolean
    canSendToAgent?: boolean
    offline?: boolean
    placeholder?: string
    phone?: boolean
    scopeItems?: ScopeItem[]
    /**
     * The box of a chat's agent (docs/plans/chat-or-terminal.md, design 11; UX3 R4) rather than the people's chat: one row, the field,
     * `Stop turn` while a turn runs and this viewer may stop it (`stop`), then Send. Its messages go to the agent, bound to MAX_SUBMIT
     * bytes; a line that begins with / says what the session's `verbatim` means for it; `said` is the owner's refusal of the last
     * message, in its words. `name` is the agent's, for the placeholder and Stop's tooltip. `draftKey` is the session whose line the
     * app keeps (useBoxDrafts), so that it is there again when the person comes back to this agent; without one the line is this
     * box's alone.
     *
     * `asked` is the question the session's page shows (UX3 R5): while it takes a typed reply (`reply`), a line begun as it shows is
     * bound to it (replyLine's rule, by RowDrafts) and goes as its answer (`answer`), Send reading Answer; a line begun before it came
     * stays a message. A refused answer comes back into the box, bound as it was. `plan` says the question is a plan that waits for
     * approval: the line is what it should do differently, the hint says so and Send reads Send back.
     *
     * `expand` is the server's word that this connection may send a line for the agent to expand (UX3 R10): the agent's commands and
     * files then; `folder` is the session's folder, for the line about a file outside it. A line goes for expand only when the person
     * typed or pasted it, or picked from the list, themselves (OwnLines); `send`'s third argument says so, and hands back a refused
     * line (`back`).
     *
     * `noMessage` is the server's word that this connection's lines cannot reach the chat: no field and no Send, OPERATOR_ONLY_LINE in
     * their place; Stop turn and the owner's words stay. A line kept for this session stays kept, for a box drawn again.
     *
     * `holdsOne` says the session's first line waits to be sent (the opening in Chat: utils/pendingLine.ts): Send takes no second line,
     * and what is written stays in the box.
     */
    agent?: { verbatim?: boolean; running: boolean; canStop: boolean; said?: string; name?: string; draftKey?: string; asked?: { id?: string; choices: boolean; reply: boolean; plan?: boolean } | null; expand?: boolean; folder?: string; noMessage?: boolean; holdsOne?: boolean }
    /**
     * The agent's box's files for `@` (UX3 R6): the words typed after it ('' for the files the agent touched) to the paths from the
     * folder, and whether more match than came; rejected when the read was refused. None where this connection may not read files:
     * no list then.
     */
    files?: (words: string) => Promise<{ paths: string[]; more: boolean }>
    /**
     * The agent's own commands for `/` (UX3 R11), as the server sent them to this connection; given only where the server said this
     * connection may expand a line. None: no list.
     */
    commands?: { list: AgentCommand[]; more: boolean } | null
  }>(),
  {
    disabled: false,
    canSendToAgent: false,
    offline: false,
    placeholder: 'Message everyone here',
    phone: false,
    scopeItems: undefined,
    agent: undefined,
    files: undefined,
    commands: null,
  },
)
/** `to` is '' for the chat alone, `agent` for this session's agent, else a run member's name. */
const emit = defineEmits<{ send: [text: string, to: string, how?: { own: boolean; back: (text: string) => void }]; stop: []; answer: [text: string, question: string | undefined, taken: ReplyTaken] }>()

/**
 * The agent's box keeps its line by session in the app's store; without one, in its terminal view's own (BOX_LINES, a link's page);
 * the people's chat keeps its own.
 */
const viewLines = props.agent && !props.agent.draftKey ? inject(BOX_LINES, null) : null
const lines: RowDrafts = props.agent?.draftKey ? useBoxDrafts() : (viewLines?.drafts ?? (reactive(new RowDrafts()) as RowDrafts))
const lineKey = computed(() => props.agent?.draftKey ?? '')
/** Whose the line in the box is: the person's own typing or pasting (utils/boxLine.ts), or their own pick; else the page's. */
const own: OwnLines = props.agent?.draftKey ? useOwnLines() : (viewLines?.own ?? (reactive(new OwnLines()) as OwnLines))
function onInput(e: Event) {
  markInput(own, lineKey.value, e as InputEvent, (e.target as HTMLTextAreaElement | null)?.value ?? '')
  noteCaret()
}
/** The line in the box is the person's own, as it stands now. */
const mineNow = computed(() => own.is(lineKey.value, draft.value))
const people = ref('')
const draft = computed({
  get: () => (props.agent ? lines.text(lineKey.value) : people.value),
  set: (v: string) => {
    if (!props.agent) {
      people.value = v
      return
    }
    note.value = ''
    // An emptied box holds nobody's line.
    if (v === '') own.set(lineKey.value)
    // A line kept for an answered question rebinds only to a question that takes a typed reply: with none shown, it stays bound to
    // its own and goes nowhere until the person empties the box (UX3 R5: what was typed as an answer never becomes a message).
    const d = lines.get(lineKey.value)
    const now = asking()
    const back = lines.edit(lineKey.value, v, d?.kept && now === undefined ? d.question : now)
    // A line that comes back into the emptied box is the person's own again when they wrote it.
    if (back?.own) own.typed(lineKey.value, back.text)
  },
})
/** Why the line in the box goes nowhere, or goes otherwise than it was begun, said under it until the next edit. */
const note = ref('')
/** What a line begun now is bound to: the question shown while it takes a typed reply (its id, or ASKED for one with none). */
const ASKED = '\u0000asked'
/** The questions this box has sent an answer to: a line begun while one still shows is a message, never a second answer to it. */
const answeredHere = new Set<string>()
function asking(): string | undefined {
  const a = props.agent?.asked
  if (!a?.reply) return undefined
  const id = a.id ?? ASKED
  return answeredHere.has(id) ? undefined : id
}
/** The line in the box is an answer: it was begun for a question (which the owner refuses if it is no longer the one shown). */
const answering = computed(() => !!props.agent && lines.get(lineKey.value)?.question !== undefined)
/** The question its line was begun for is not the one shown: said, with the way on. */
const stale = computed(() => {
  if (!answering.value) return false
  const a = props.agent?.asked
  const shown = a?.reply ? (a.id ?? ASKED) : undefined
  return lines.get(lineKey.value)?.question !== shown
})
// A line begun while its question had no id yet takes the id as it comes (UX3 R5), so that Send names it.
watch(
  () => props.agent?.asked?.id,
  (now, was) => {
    if (now && !was) lines.rebind(lineKey.value, ASKED, now)
  },
)
const bytes = computed(() => (props.agent ? chatBytes(draft.value.replace(/\r\n/g, '\n').trim()) : chatBytes(cleanChatText(draft.value))))
/** The agent's box counts from three quarters of its bound, the people's chat from its own. */
const counter = computed(() => (props.agent ? (bytes.value < (MAX_SUBMIT * 3) / 4 ? '' : `${(bytes.value / 1024).toFixed(1)} / ${MAX_SUBMIT / 1024} KiB`) : chatCounter(bytes.value)))
const tooLong = computed(() => (props.agent ? bytes.value > MAX_SUBMIT : chatTooLong(bytes.value)))
const empty = computed(() => (props.agent ? draft.value.trim() === '' : cleanChatText(draft.value) === ''))
/** Who the agent's box writes to, in its placeholder and Stop's tooltip. */
const who = computed(() => props.agent?.name || 'the agent')
const boxPlaceholder = computed(() => {
  const a = props.agent?.asked
  // Where the line of keys is drawn under the box, it says what @ and / do: the placeholder names the agent alone.
  if (!a?.reply) return props.agent?.expand && !keysShown.value ? `Message ${who.value} · @ for a file, / for a command` : `Message ${who.value}`
  if (a.plan) return 'Approve the plan above, or write what should be different'
  return a.choices ? 'Pick an answer above, or type your own' : `Answer ${who.value}…`
})
/** The agent's line begins with /: what the session does with a command is said then, and only then. */
const slash = computed(() => !!props.agent && !props.agent.expand && draft.value.trimStart().startsWith('/'))
/** Where the box may expand a line, a line beginning with / that is not the person's own goes as plain text: said, with the way on. */
const plainSlash = computed(() => !!props.agent?.expand && !answering.value && draft.value.trimStart().startsWith('/') && !mineNow.value)
/** Messages the owner refused that wait for this box to be emptied: said, with the way on. */
const waitingBack = computed(() => (props.agent ? lines.waiting(lineKey.value) : 0))
/** A file the line names that lies outside the folder, where the agent would attach it: said, so that the person can take it out. */
const outside = computed(() => (props.agent?.expand ? outsideMention(draft.value) : ''))
const folderName = computed(() => props.agent?.folder?.replace(/\/+$/, '').split('/').pop() || 'the folder')

/** The run chat's choice: where the next message goes; back to chat only when the member can no longer take it. */
const scope = ref('')
const chosen = computed(() => props.scopeItems?.find((s) => s.to === scope.value) ?? props.scopeItems?.[0])
watch(
  () => props.scopeItems,
  (items) => {
    if (scope.value && !items?.some((s) => s.to === scope.value && !s.disabled)) scope.value = ''
  },
)
// `member`, never `to`: a menu item's `to` is a link.
const scopeMenu = computed(() => [(props.scopeItems ?? []).map((s) => ({ label: s.label, member: s.to, detail: s.detail, disabled: s.disabled, onSelect: () => (scope.value = s.to) }))])

const form = useTemplateRef<HTMLFormElement>('form')
const input = useTemplateRef<{ textareaRef?: HTMLTextAreaElement; autoResize?: () => void }>('input')
/**
 * The agent's field takes its height again for the text it holds whenever its width changes (onWidthChange): on a phone its buttons
 * go under it while Stop turn shows and beside it otherwise, so a line that fit one row can need two with nothing typed; a window
 * resized or a side panel opened does the same. Only the rows change: the focus and the selection stay where they are.
 */
watch(
  () => (props.agent ? input.value?.textareaRef : undefined),
  (el, _was, onCleanup) => {
    if (el) onCleanup(onWidthChange(el, () => input.value?.autoResize?.()))
  },
  { flush: 'post' },
)
function focus() {
  input.value?.textareaRef?.focus()
}
/** After a send, the cursor goes back to the field: from the field itself, Send, or nowhere; never from what else took it. */
function keepCursor() {
  if (typeof document === 'undefined') return
  const el = document.activeElement
  if (!el || el === document.body || form.value?.contains(el)) void nextTick(focus)
}

function send(to: string) {
  // A box whose lines cannot reach the chat is not drawn: nothing goes from it.
  if (props.disabled || props.agent?.noMessage || empty.value || tooLong.value) return
  if (answering.value) return answer()
  // The session's first line waits to be sent: this one is not taken, and stays in the box.
  if (props.agent?.holdsOne) return
  const key = lineKey.value
  const mine = expandsLine(true, own, key, draft.value)
  // A line of which nothing reached the agent (NOTHING_DELIVERED, utils/pendingLine.ts) comes back into its own session's box, as a
  // message bound to no question: at once if that box is empty, else when the person empties it (RowDrafts.putBack). It is the page's
  // line then: sent again unchanged, it goes as written.
  const back = (text: string) => lines.putBack(key, text)
  emit('send', draft.value, to, { own: mine, back })
  draft.value = ''
  own.sent(key)
  if (props.agent) keepCursor()
}

/** The line as the question's answer, through the page's answer: it leaves the box as it goes, and a refused one comes back bound. */
function answer() {
  const key = lineKey.value
  const raw = draft.value
  const bound = lines.get(key)?.question
  const from = typeof document === 'undefined' ? null : (document.activeElement as HTMLElement | null)
  if (bound && bound !== ASKED) answeredHere.add(bound)
  // The answer leaves the box: its record of whose it was goes with it, so that a line put back with the same words is not theirs.
  own.sent(key)
  emit('answer', raw.trim(), bound === ASKED ? undefined : bound, (outcome) => {
    // This page had already sent its answer to that question (a choice, a line before): the line goes free, a message now, and says so.
    if (outcome === 'held') {
      if (freeHeld(lines, own, key, raw)) note.value = 'That question is already answered. Send now sends this line as a message.'
      return
    }
    if (outcome === 'refused' && bound) answeredHere.delete(bound)
    lines.settle(key, raw, outcome)
    // What comes back into the box is the page's now, until the person changes it; a line they typed meanwhile stays theirs.
    if (outcome === 'refused' && lines.text(key) === raw) own.set(key)
    if (outcome === 'refused') giveFocusBack(from)
  })
  keepCursor()
}

/**
 * The list for `@` (UX3 R6): the `@` word at the cursor asks for files; with nothing typed after it, the files the agent touched,
 * else the folder's files whose name holds the words, 150 ms after the last key, one read on its way at a time and a late answer
 * dropped. Escape closes it and keeps the text; while it is open Enter and Tab pick and never send. A pick writes `@<path> ` as plain
 * text in the line.
 */
const caret = ref(0)
function noteCaret() {
  const el = input.value?.textareaRef
  if (el) caret.value = el.selectionStart ?? el.value.length
}
/** The lists open on the person's own line alone, never while the box would answer (listsOpen). */
const listsOn = computed(() => listsOpen({ mine: mineNow.value || draft.value === '', answering: answering.value || !!props.agent?.asked?.reply }))
const mention = computed<Mention | null>(() => (props.agent && props.files && listsOn.value ? mentionAt(draft.value, caret.value) : null))
const fileList = ref<{ words: string; rows: MenuRow[]; more: boolean } | null>(null)
const finding = ref(false)
const active = ref(0)
const dismissed = ref('')
const mentionKey = computed(() => (mention.value ? `${mention.value.start}:${mention.value.words}` : ''))
let asked = 0
let inFlight = false
let pending: string | null = null
let findTimer: ReturnType<typeof setTimeout> | undefined
let slowTimer: ReturnType<typeof setTimeout> | undefined
function find(words: string) {
  if (inFlight) {
    pending = words
    return
  }
  const n = ++asked
  inFlight = true
  clearTimeout(slowTimer)
  slowTimer = setTimeout(() => n === asked && (finding.value = true), 300)
  props.files!(words)
    .then((r) => {
      if (n !== asked || mention.value?.words !== words) return
      fileList.value = { words, rows: fileRows(r.paths), more: r.more }
      active.value = Math.max(0, fileList.value.rows.findIndex((x) => x.pickable))
    })
    .catch(() => undefined) // a refused read says nothing: the next key tries again
    .finally(() => {
      inFlight = false
      if (n === asked) finding.value = false
      clearTimeout(slowTimer)
      const next = pending
      pending = null
      if (next !== null && next === mention.value?.words) find(next)
    })
}
watch(mentionKey, () => {
  clearTimeout(findTimer)
  const m = mention.value
  if (!m) {
    fileList.value = null
    finding.value = false
    // A list closed with Escape opens again for the next @ word, even one typed the same.
    dismissed.value = ''
    asked++
    return
  }
  if (fileList.value && fileList.value.words !== m.words) active.value = 0
  if (m.words === '') find('')
  else findTimer = setTimeout(() => find(m.words), 150)
})
onBeforeUnmount(() => {
  clearTimeout(findTimer)
  clearTimeout(slowTimer)
})
/**
 * The list for `/` (UX3 R11): while the line begins with `/` and the cursor is in its first word, the agent's own commands that
 * match, on the person's own line alone. Enter and Tab complete the highlighted row; a line goes only by an Enter with the list closed.
 */
/** The commands offered now: the server's, where this box may expand a line and is not answering a question (offeredCommands). */
const commandList = computed(() => offeredCommands({ canExpand: !!props.agent?.expand && !!props.commands, answering: answering.value || !!props.agent?.asked?.reply, list: props.commands?.list }))
const command = computed<CommandWord | null>(() => (props.agent && commandList.value && listsOn.value ? commandAt(draft.value, caret.value) : null))
const commandKey = computed(() => (command.value ? `/:${command.value.typed}` : ''))
watch(commandKey, (k) => {
  if (!k) dismissed.value = ''
})
const fileShown = computed(() => (fileList.value && fileList.value.words === mention.value?.words ? fileList.value.rows : []))
const menuKind = computed<'file' | 'command'>(() => (command.value ? 'command' : 'file'))
const menuRows = computed(() => (command.value && commandList.value ? commandRows(commandList.value, command.value.typed) : fileShown.value))
// A change of the commands' rows (the list sent again, more typed) keeps the highlighted name where it is still there; the file list
// places its own highlight as each read comes.
watch(menuRows, (rows, before) => {
  if (!command.value) return
  const name = before?.[active.value]?.value
  const i = name ? rows.findIndex((r) => r.value === name) : -1
  active.value = i >= 0 ? i : Math.max(0, rows.findIndex((r) => r.pickable))
})
const menuFoot = computed(() => {
  // The commands' list says nothing of its own: its rows are the agent's.
  if (command.value) return ''
  const row = menuRows.value[active.value]
  if (row && !row.pickable) return 'Type this path yourself: its name has a space, a quote or a hidden character.'
  if (finding.value && !menuRows.value.length) return 'Finding…'
  if (fileList.value && fileList.value.words === mention.value?.words) {
    if (!menuRows.value.length) return mention.value?.words ? 'No file matches.' : 'Type a name to find a file.'
    if (fileList.value.more) return 'More files match. Keep typing.'
  }
  return ''
})
const openKey = computed(() => commandKey.value || mentionKey.value)
/** Whether the box has the cursor: a list shows, and takes a press, only then. */
const focused = ref(false)
const menuOpen = computed(
  () =>
    focused.value &&
    (command.value ? dismissed.value !== commandKey.value && menuRows.value.length > 0 : !!mention.value && dismissed.value !== mentionKey.value && (menuRows.value.length > 0 || !!menuFoot.value)),
)
const menuId = useId()
const activeId = computed(() => (menuOpen.value && menuRows.value.length ? `${menuId}-${active.value}` : undefined))

/** The person's pick: the `@` word becomes `@<path> `, the cursor after it, the list closed. Their own act, when the press is theirs. */
function pick(i: number, trusted: boolean) {
  const c = command.value
  const m = mention.value
  const row = menuRows.value[i]
  if ((!c && !m) || !row?.pickable) return
  const wasMine = mineNow.value
  const put = c ? pickCommand(draft.value, c, row.value) : pickMention(draft.value, m!, row.value)
  draft.value = put.text
  afterPick(own, lineKey.value, put.text, { trusted, wasMine })
  caret.value = put.caret
  fileList.value = null
  void nextTick(() => {
    const el = input.value?.textareaRef
    el?.focus()
    el?.setSelectionRange(put.caret, put.caret)
  })
}

/**
 * The box's keys, by boxKey (utils/chatBoxMenu.ts): while the list is open the arrows move, Enter and Tab complete the highlighted
 * row, Escape closes it; a line is sent only by the person's own Enter, not held down, with the list closed.
 */
function onKeydown(e: KeyboardEvent) {
  const act = boxKey(
    { key: e.key, shift: e.shiftKey, repeat: e.repeat, trusted: e.isTrusted, composing: e.isComposing, phone: props.phone },
    { open: menuOpen.value, rows: menuRows.value.length },
  )
  const n = menuRows.value.length
  if (act === 'move') {
    e.preventDefault()
    active.value = (active.value + (e.key === 'ArrowDown' ? 1 : n - 1)) % n
  } else if (act === 'complete') {
    e.preventDefault()
    pick(active.value, true)
  } else if (act === 'close') {
    e.preventDefault()
    e.stopPropagation()
    dismissed.value = openKey.value
  } else if (act === 'none') {
    e.preventDefault()
  } else if (act === 'send') {
    e.preventDefault()
    send(scope.value)
  } else if (e.key === 'Escape' && props.agent) {
    // Escape leaves the agent's box, so that the page's keys (a choice's number, S, X) work again.
    ;(e.target as HTMLElement | null)?.blur()
  }
}

defineExpose({ focus })

/** The line of keys under the agent's box: `/` where it offers the agent's commands; Enter and Shift Enter not on a phone. */
const offersCommands = computed(() => !!props.agent?.expand && !!props.commands)
const isPhone = useIsPhone()
const keysShown = computed(() => !!props.agent && !props.agent.noMessage && (!!props.files || offersCommands.value || !isPhone.value))
/** Stop turn is drawn beside Send: while a turn runs and this viewer may stop it. Only then does a phone's box put its buttons under the field. */
const stopShown = computed(() => !!props.agent?.running && !!props.agent?.canStop)

/** A choice made, the person goes on typing: the menu would hand focus back to its button. */
function keepTyping(e: Event) {
  e.preventDefault()
  focus()
}
</script>

<template>
  <!-- The agent's box: one framed box, the field (one row until the text needs a second) with Stop turn while a turn runs and Send at
       its right foot, ringed in the app's focus colour while it holds the keyboard; below sm, while Stop turn is shown, the field has the
       frame's width and the buttons wrap to a line under it, and otherwise Send stays beside it. Under the frame the line of keys, then
       only what the person must know now. -->
  <form v-if="agent" ref="form" class="relative flex flex-col gap-2 px-5 pt-3 pb-4 max-sm:px-3" data-chat-composer @submit.prevent="(e: Event) => e.isTrusted && send('')">
    <ChatBoxMenu v-if="menuOpen" :id="menuId" :kind="menuKind" :rows="menuRows" :active="active" :foot="menuFoot" @pick="(i, trusted) => pick(i, trusted)" @hover="(i) => (active = i)" />
    <div class="flex items-end gap-2 rounded-lg bg-elevated py-2 pr-2 pl-3 ring ring-inset ring-accented focus-within:ring-2 focus-within:ring-primary" :class="stopShown && 'max-sm:flex-wrap max-sm:justify-end'" data-chat-box-frame>
      <!-- A connection whose lines cannot reach this chat is told so before it types: no field and no Send. -->
      <p v-if="agent.noMessage" class="min-w-0 flex-1 self-center text-sm text-muted" data-chat-no-message>{{ OPERATOR_ONLY_LINE }}</p>
      <UTextarea
        v-else
        ref="input"
        v-model="draft"
        :placeholder="boxPlaceholder"
        :rows="1"
        autoresize
        :maxrows="6"
        :disabled="disabled"
        :aria-label="boxPlaceholder"
        :enterkeyhint="phone ? 'send' : undefined"
        variant="none"
        class="min-w-0 flex-1"
        :class="stopShown && 'max-sm:basis-full'"
        :ui="{ base: 'px-0 py-0.5 text-sm' }"
        :aria-controls="menuOpen && menuRows.length ? menuId : undefined"
        :aria-activedescendant="activeId"
        :aria-autocomplete="files || commands ? 'list' : undefined"
        :data-chat-list-for="`${draft.length}:${caret}:${mention || command ? 'open' : 'none'}`"
        data-chat-input
        @keydown="onKeydown"
        @input="onInput"
        @focus="focused = true"
        @blur="focused = false"
        @keyup="noteCaret"
        @click="noteCaret"
        @select="noteCaret"
      />
      <UTooltip v-if="stopShown" :text="`Stops what ${who} is doing now. The conversation stays.`">
        <UButton label="Stop turn" icon="i-lucide-square" color="neutral" variant="outline" class="flex-none" data-chat-stop @click="emit('stop')" />
      </UTooltip>
      <UButton v-if="!agent.noMessage" type="submit" :label="!answering ? 'Send' : agent.asked?.plan ? 'Send back' : 'Answer'" icon="i-lucide-send" class="flex-none" :disabled="disabled || empty || tooLong || (!answering && !!agent.holdsOne)" :data-chat-answering="answering || undefined" data-chat-send />
    </div>
    <!-- The keys, each a chip: @ and / where the box offers files and commands, Enter and Shift Enter where a keyboard has them. -->
    <div v-if="keysShown" class="flex flex-wrap items-center gap-x-3.5 gap-y-1 text-xs text-muted" data-chat-keys>
      <span v-if="files" class="flex items-center gap-1" data-chat-key="file"><UKbd size="sm" variant="soft" color="neutral" class="normal-case">@</UKbd> a file</span>
      <span v-if="offersCommands" class="flex items-center gap-1" data-chat-key="command"><UKbd size="sm" variant="soft" color="neutral" class="normal-case">/</UKbd> a command</span>
      <span class="flex-1" />
      <span v-if="!isPhone" class="flex items-center gap-1" data-chat-key="enter"><UKbd size="sm" variant="soft" color="neutral" class="normal-case">Enter</UKbd> sends · <UKbd size="sm" variant="soft" color="neutral" class="normal-case">Shift Enter</UKbd> new line</span>
    </div>
    <template v-if="!agent.noMessage">
      <p v-if="slash && agent.verbatim === true" class="text-[11px] text-muted" data-chat-help="verbatim">Sent as plain text. To run a command, switch to Terminal.</p>
      <p v-else-if="slash && agent.verbatim === false" class="text-[11px] text-muted" data-chat-help="commands">Messages starting with <code class="font-mono">/</code> may run as the agent's commands.</p>
      <p v-else-if="plainSlash" class="text-[11px] text-muted" data-chat-help="plain">Sent as plain text. Type it yourself to run it as a command.</p>
      <p v-if="outside" class="text-[11px] text-warning" role="status" data-chat-outside><span class="font-mono" data-mono="path">{{ outside }}</span> is outside {{ folderName }}. The agent attaches it without asking.</p>
      <p v-if="note || stale" class="text-[11px] text-warning" role="status" data-chat-box-note>{{ note || 'Its question was answered. Empty the box to write a message instead.' }}</p>
    </template>
    <p v-if="agent.said" class="text-[11px] text-warning" role="status" data-chat-said>{{ agent.said }}</p>
    <p v-if="waitingBack && !agent.noMessage" class="text-[11px] text-warning" role="status" data-chat-waiting>{{ waitingBack === 1 ? 'A message was not sent: it comes back here once you send or clear this one.' : `${waitingBack} messages were not sent: each comes back here once you send or clear the one before.` }}</p>
    <span v-if="counter && !agent.noMessage" class="self-end font-mono text-[11px] text-muted" :class="tooLong && 'text-error'" data-mono="measure" data-chat-counter>{{ counter }}</span>
  </form>
  <form v-else class="flex flex-col gap-1.5 border-t border-default px-3 py-2.5" data-chat-composer @submit.prevent="send(scope)">
    <p v-if="offline" class="text-[11px] text-warning" data-chat-offline>Messages send once you are back online</p>
    <UTextarea
      ref="input"
      v-model="draft"
      :placeholder="placeholder"
      :rows="1"
      autoresize
      :maxrows="6"
      :disabled="disabled"
      aria-label="Message everyone here"
      :enterkeyhint="phone ? 'send' : undefined"
      class="w-full"
      :ui="{ base: 'text-sm' }"
      data-chat-input
      @keydown="onKeydown"
    />
    <div class="flex items-center gap-2 text-[11px] text-muted">
      <span v-if="!phone">Enter sends · Shift+Enter new line</span>
      <span v-if="counter" class="font-mono" :class="tooLong && 'text-error'" data-mono="measure" data-chat-counter>{{ counter }}</span>
      <span class="flex-1" />
      <UDropdownMenu v-if="scopeItems" :items="scopeMenu" :content="{ align: 'end', onCloseAutoFocus: keepTyping }">
        <UButton :label="chosen?.label ?? 'Chat only'" trailing-icon="i-lucide-chevron-down" size="xs" color="neutral" variant="outline" :disabled="disabled" data-chat-scope-menu />
        <template #item-label="{ item }">
          <span class="flex flex-col" :data-chat-scope-item="item.member">
            <span>{{ item.label }}</span>
            <span class="text-[11px] text-muted">{{ item.detail }}</span>
          </span>
        </template>
      </UDropdownMenu>
      <UButton v-else-if="canSendToAgent" label="To agent" icon="i-lucide-corner-down-right" size="xs" color="neutral" variant="outline" :disabled="disabled || empty || tooLong" data-chat-to-agent @click="send('agent')" />
      <UButton type="submit" label="Send" icon="i-lucide-send" size="xs" :disabled="disabled || empty || tooLong" data-chat-send />
    </div>
  </form>
</template>
