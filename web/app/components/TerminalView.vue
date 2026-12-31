<script setup lang="ts">
import { Terminal, type ILink, type ILinkProvider } from '@xterm/xterm'
import { liveAttention } from '~/utils/attention'
import { holdsBreak, PASTE_BREAKS, PASTE_HELD, PASTE_MOVED, PASTE_OFFLINE, pasteHeld, pasteKeys, startupShown } from '~/utils/terminalPaste'
import { FitAddon } from '@xterm/addon-fit'
import { askOwedFit, scaleFontCap, scaleStep, showsScaled, sizedElsewhere, sizerChip as chipFor, sizesSession, type FontMeasures, type FontSearch, type SizerView } from '~/utils/terminalSizer'
import { clipboardKey, forcesSelection, menuPress, pressClearsSelection, readRightClickPastes, movesKeptFresh, rightClick, RightPress, withholdsMove, writeRightClickPastes } from '~/utils/terminalClipboard'
import { WebLinksAddon } from '@xterm/addon-web-links'
import { WebglAddon } from '@xterm/addon-webgl'
import { findFileLocations } from '~/utils/links'
import { openWebLink, terminalLinkHandler, type LinkTip } from '~/utils/terminalLinks'
import { ALT_PASSTHROUGH_CODES, usePageAltCodes } from '~/composables/useShortcuts'
import { escapeEmission, namedEscape, NEWLINE_IN_PROMPT, newlineChord } from '~/utils/terminalKeys'
import { closeReason, encodeText, KEY_ESCAPE, type ActivityEntry, type Attention, type ChatHistory, type ChatMessage, type ChatPost, type ChatRoster, type ChatSend, type ControlMessage, type FileGetExtra, type FileResponse, type FileWriteOptions, type NvimSwapChoice, type Role, type TranscriptEntry, type TransportKind, type ViewerInfo, type Welcome } from '~/utils/protocol'
import type { CloseInfo, TerminalTransport, TransportState } from '~/utils/transport/types'
import type { LaneWire } from '~/utils/transport/decide'
import type { QuestionReply, ReplyTaken } from '~/utils/reply'
import { useSessionConnection } from '~/composables/useSessionConnection'
import { usePendingLine } from '~/composables/usePendingLine'
import { PendingLines } from '~/utils/pendingLine'
import { BOX_LINES, OwnLines, RowDrafts } from '~/utils/rowDrafts'
import { FIT_DEBOUNCE_MS, helloSize, tileFit, tileScale } from '~/utils/tile'
import { noticeAfterMove, noticeAfterWay, type WayNotice } from '~/utils/wayNotice'
import { TerminalStream } from '~/utils/terminalStream'
import { frameSeam } from '~/utils/transport/frameSeam'

const props = withDefaults(
  defineProps<{
    /** Creates a fresh transport for each (re)connection. */
    createTransport: () => TerminalTransport
    /** No input: keys and pastes reach nothing. How the terminal is sized is the `fit` prop's alone. */
    readOnly?: boolean
    /** Connect on mount. Vue casts absent booleans to false, hence the explicit default. */
    autoConnect?: boolean
    fontSize?: number
    /** Rows of history; never none (TILE_SCROLLBACK says why), so 0 keeps one. */
    scrollback?: number
    /** Tile mode: no frame, overlays or notices, just the terminal. */
    compact?: boolean
    /**
     * How the terminal meets its pane. `fill` (default, the full view) fits
     * the pane and, with control, sizes the session to it. `tile` does the
     * same for a wall or crew tile, at the font size given and with no
     * gutter kept for a scrollbar (tileFit), and scales the screen
     * down to show it whole while another viewer has made the session larger
     * than the tile. `scale` keeps the session's cols × rows and scales the
     * whole terminal into the pane: a view-only tile; its hello asks for no
     * size (0 × 0, follow the session).
     */
    fit?: 'fill' | 'scale' | 'tile'
    /** Focus the terminal once connected (controllers only). */
    autoFocus?: boolean
    /** A chat's (ChatView's): this page is the operator's, and the session's `verbatim` as its listing says. */
    operator?: boolean
    verbatim?: boolean
    /** A chat's file change opens the editor's diff tab (`openChange`): only where the page has the editor and listens. */
    opensChanges?: boolean
    /** A chat's Open the terminal (ChatView's `openTerminal`): the switch's Terminal side, where the page could press it. */
    openTerminal?: (() => void) | null
    /** A chat's rows and box (ChatView's): the agent's name and catalog id, the session whose line the app keeps, and the question the page shows. */
    agentName?: string
    agentId?: string
    draftKey?: string
    asked?: { id?: string; choices: boolean; reply: boolean } | null
  }>(),
  { readOnly: false, autoConnect: true, fontSize: 13, scrollback: 5000, compact: false, fit: 'fill', autoFocus: true, operator: false, verbatim: undefined, opensChanges: false, openTerminal: null, agentName: undefined, agentId: undefined, draftKey: undefined, asked: null },
)

const emit = defineEmits<{
  welcome: [welcome: Welcome]
  status: [status: string, exitCode?: number]
  attention: [msg: { state: string; message?: string; source?: string; kind?: string; options?: Array<{ label: string; input: string }>; id?: string }]
  viewers: [info: { count: number; list?: ViewerInfo[] }]
  activity: [entry: ActivityEntry]
  transport: [info: { kind: TransportKind; state: TransportState; rtt: number | null }]
  closed: [info: CloseInfo]
  openFile: [loc: { path: string; line?: number }]
  /** A web link of the terminal's, opened (a new tab; the desktop app's system browser): the page says where it went. */
  linkOpened: [url: string]
  /** A web link a click over a program that holds the mouse did not open: the page offers it in a note. */
  linkOffered: [url: string]
  /** A chat message, live; the kept chat on each welcome; an error the owner sent about one of this client's posts or sends. */
  chat: [msg: ChatMessage]
  chatHistory: [history: ChatHistory]
  chatRoster: [roster: ChatRoster]
  requestError: [err: { code: string; message: string; requestId: string }]
  /** What the editor's Neovim reports (design round 12, F8). */
  nvim: [ev: NvimEvent]
  /** A decision link's connection: the scope's items changed (the lane's `decisions_changed`; the join page's Needs you tab lists again). */
  decisionsChanged: []
  /** A chat's file change asks for its diff in the editor (ChatView). */
  openChange: [entry: TranscriptEntry]
  /** A line typed in a chat's box as the answer to the page's question (ChatView's `reply`, UX3 R5). */
  reply: [text: string, question: string | undefined, taken: ReplyTaken]
}>()

const host = ref<HTMLDivElement>()
/** The renderer xterm draws with: webgl, or dom when WebGL is not available. */
const renderer = ref<'webgl' | 'dom' | ''>('')
const overlay = ref<{ title: string; detail?: string } | null>(null)
const connecting = ref(false)
const fileView = ref(false)
/**
 * The badge over the pane, with the way it was told for (noticeAfterWay): a move takes away what was told for the way left, and its
 * end what its own refusal told (noticeAfterMove).
 */
const notice = ref<WayNotice | null>(null)
/** Shows text as the badge, told for the way the session runs now; move, a refusal the move under way made. */
function tell(text: string, move = false) {
  notice.value = move ? { text, way: conn.way.value, move } : { text, way: conn.way.value }
}
/** The role the server gave this connection: a view-only one never sizes the session, whatever the page asked for. */
const role = ref<Role | ''>('')
/**
 * A standalone Escape keydown seen by the terminal's key handler (namedEscape), until the terminal's next emission or the end of the
 * keydown's task: its byte, emitted then, goes as a `key` naming it.
 */
let escapeMarked = false
// Who sizes the session (round 14). An owner whose welcome says `sizer` sizes it by one viewer: this view fills its pane and sizes the
// session only while it holds the size; otherwise it shows the session's grid scaled to its pane, and a control viewer gets Fit to my
// window to take the size. An older owner (no `sizer`) takes every controller's size, as before.
const sizerKnown = ref(false)
const sizedBy = ref('')
const subscriberId = ref('')
const roster = ref<ViewerInfo[]>([])
const sessionSize = ref({ cols: 0, rows: 0 })
// grid is the terminal as drawn (xterm's own columns and rows), on the host as data-cols and data-rows: the tests read a cell's
// place from it beside the host's box, since the session's size (the API's) can lag a fit the page just made.
const grid = ref({ cols: 0, rows: 0 })
// The fits this view has made after its pane changed (fitAndResize) and the resizes they asked the session for, on the host as
// data-fit-passes and data-fit-resizes: a test that proves no resize came of a change (the terminal collapsed, #432) waits for the
// pass the change scheduled, past the debounce, and reads both at once.
const fitPasses = ref(0)
const fitResizes = ref(0)
const welcomed = ref(false)
function sizerView(): SizerView {
  return { fit: props.fit, mayFit: mayFit(), welcomed: welcomed.value, sizer: sizerKnown.value, sizedBy: sizedBy.value, me: subscriberId.value, compact: props.compact, ended: ended.value, roster: roster.value, cols: sessionSize.value.cols, rows: sessionSize.value.rows }
}
// Copy and paste (round 15, utils/terminalClipboard.ts): the keys, right-click and the terminal's menu.
const isMac = import.meta.client && /Mac|iPhone|iPad/.test(navigator.platform)
/** The Alt chords the page this terminal is on takes beside the global ones (the Yard's and the Roundhouse's Alt+Q, #312). */
const pageAltCodes = usePageAltCodes()
const hasSelection = ref(false)
const rightClickPastes = ref(true)
/** Whether this connection may type, and so paste. */
function canPaste(): boolean {
  return !props.readOnly && role.value !== 'view'
}
/** Puts text on the clipboard: the async API where the page may use it, else a hidden text area within the gesture (a plain-HTTP origin). */
async function writeClipboard(text: string): Promise<void> {
  if (navigator.clipboard?.writeText && window.isSecureContext) {
    try {
      await navigator.clipboard.writeText(text)
      return
    } catch {
      /* the fallback below */
    }
  }
  const ta = document.createElement('textarea')
  ta.value = text
  ta.setAttribute('readonly', '')
  ta.style.position = 'fixed'
  ta.style.opacity = '0'
  document.body.appendChild(ta)
  ta.select()
  try {
    document.execCommand('copy')
  } finally {
    ta.remove()
    term?.focus()
  }
}
/** Copies the selection, and with clear clears it. */
function copySelection(clear: boolean): void {
  const text = term?.getSelection() ?? ''
  if (!text) return
  void writeClipboard(text)
  if (clear) term?.clearSelection()
}
/** Pastes the clipboard as typed text (bracketed when the program asked), where the page may read it; else says how. */
async function pasteClipboard(): Promise<void> {
  if (!canPaste() || !term) return
  try {
    const text = await navigator.clipboard.readText()
    if (text) term.paste(text)
    term.focus()
  } catch {
    tell('This page cannot read the clipboard: paste with Ctrl+Shift+V')
  }
}
/**
 * The terminal's paste control (#902): a page served over plain http on a LAN is given no clipboard to read, and a phone's own
 * paste does not reach xterm, so a controller's terminal on a touch device offers a field to paste into (the question bar opens it
 * too, on a pointer as on touch: openPaste). Its text is typed into the terminal as one paste (bracketed when the program asked)
 * with every control character taken out (pasteKeys: no Enter, nothing that ends the paste); the person presses Enter. It is tied
 * to the screen as the page was last told of it: while a startup question with choices shows it is not offered and types nothing
 * (pasteHeld), and once the startup question it opened on is no longer the one showing it types nothing and says so. The text is
 * this component's state alone, emptied once handed to the terminal or the field is closed; with no connection it stays, and the
 * field says why.
 */
const touch = ref(false)
const pasteOpen = ref(false)
const pasteText = ref('')
const pasteNote = ref('')
const pasteForm = useId()
/**
 * The attention the session's stream last sent, as sent: never its live form (liveAttention), which reads a question answered in
 * the terminal as none while its screen, still drawn, would take the paste. pasteOpenedOn is the startup question showing as the
 * paste control opened (startupShown).
 */
const shownAttention = ref<Attention>()
let pasteOpenedOn = ''
const pasteBlocked = computed(() => pasteHeld(shownAttention.value))
watch(pasteOpen, (open) => {
  pasteNote.value = ''
  if (open) pasteOpenedOn = startupShown(shownAttention.value)
  else pasteText.value = ''
})
/** Opens the paste control (the question bar's button), where this connection may type. */
function openPaste() {
  if (canPaste() && !props.compact) pasteOpen.value = true
}
function typePaste() {
  // No connection: nothing can be typed, and the text stays in the field until it is typed or the person closes it.
  if (!conn.open()) {
    pasteNote.value = PASTE_OFFLINE
    return
  }
  const now = startupShown(shownAttention.value)
  if (now !== pasteOpenedOn) {
    pasteOpenedOn = now
    pasteNote.value = PASTE_MOVED
    return
  }
  if (pasteBlocked.value) {
    pasteNote.value = PASTE_HELD
    return
  }
  const text = pasteKeys(pasteText.value)
  pasteOpen.value = false
  pasteText.value = ''
  if (text && canPaste() && term) term.paste(text)
}
/** Whether the program running asked for mouse reports. */
function appHoldsMouse(): boolean {
  return !!term && term.modes.mouseTrackingMode !== 'none'
}
/** A right-click is decided by what its press held, not by the moment the menu event comes (RightPress). */
const rightPress = new RightPress()
/**
 * Every press on the page, so one outside the terminal forgets a right press here that brought no menu. A press in the terminal that is
 * the program's clears the selection (pressClearsSelection), where xterm would leave it.
 */
function onAnyMouseDown(e: MouseEvent) {
  const inTerminal = !!host.value?.contains(e.target as Node)
  if (inTerminal && term?.hasSelection() && pressClearsSelection(e, { tracking: term.modes.mouseTrackingMode, mac: isMac })) term.clearSelection()
  if (inTerminal && menuPress(e, isMac)) rightPress.press({ appMouse: appHoldsMouse(), force: forcesSelection(e, isMac) })
  else rightPress.clear()
}
/** The keyboard's menu key, noted as it goes down: its menu event is the keyboard's whatever the browser marks on it. */
function onAnyKeyDown(e: KeyboardEvent) {
  if (e.key === 'ContextMenu') rightPress.menuKey()
}
function onContextMenu(e: MouseEvent) {
  const held = rightPress.take(e as PointerEvent)
  if (held.keyboard) return // the terminal's menu opens
  const force = held.force || forcesSelection(e, isMac)
  const act = rightClick({ hasSelection: !!term?.hasSelection(), canPaste: canPaste(), pastes: rightClickPastes.value, shift: e.shiftKey, appMouse: held.appMouse, force })
  if (act === 'menu') return // the terminal's menu opens
  e.preventDefault()
  e.stopImmediatePropagation()
  if (act === 'app') return // xterm has reported the click to the program
  if (act === 'copy') copySelection(true)
  else void pasteClipboard()
}
/** xterm's screen, where its own listeners find the link under the pointer and set the cursor's style on a move. */
let screenEl: HTMLElement | null = null
/**
 * Whether xterm's report of this move is kept from the program (withholdsMove): while the server says the session can still take a fresh
 * move to Chat (the connection's `fresh`, movesKeptFresh), a pointer's move with no button held is not reported to the program, since the
 * server takes any report for something written and the move would be refused.
 */
function withheld(e: MouseEvent): boolean {
  if (!term) return false
  const fresh = movesKeptFresh({ way: conn.way.value, fresh: conn.fresh.value })
  return withholdsMove(e, { tracking: term.modes.mouseTrackingMode, hasSelection: term.hasSelection(), mac: isMac, fresh })
}
/**
 * A move xterm would report to a program that asks for every move is kept from it while Shift is held or a selection shows (xterm takes
 * the report for typing and clears the selection), and while the session can still take a fresh move to Chat (withheld). xterm reports a
 * move from its element. Over the screen the move stops on its way up
 * there, after xterm's listeners on the screen have seen it (they were added first); elsewhere in the terminal (its padding) no listener
 * of xterm's needs it, and it stops on its way down, at the host. A drag (a button held) is never stopped: xterm's selection follows it
 * from the document.
 */
function onScreenMouseMove(e: MouseEvent) {
  if (withheld(e)) e.stopPropagation()
}
function onHostMouseMove(e: MouseEvent) {
  const target = e.target as Node
  if (term?.element?.contains(target) && !screenEl?.contains(target) && withheld(e)) e.stopPropagation()
}
function setRightClickPastes(on: boolean) {
  rightClickPastes.value = on
  writeRightClickPastes(typeof localStorage === 'undefined' ? null : localStorage, on)
}
const terminalMenu = computed(() => [
  [
    { label: 'Copy', icon: 'i-lucide-copy', kbds: isMac ? ['meta', 'c'] : ['ctrl', 'shift', 'c'], disabled: !hasSelection.value, onSelect: () => copySelection(true) },
    { label: 'Paste', icon: 'i-lucide-clipboard-paste', kbds: isMac ? ['meta', 'v'] : ['ctrl', 'shift', 'v'], disabled: !canPaste(), onSelect: () => void pasteClipboard() },
    { label: 'Select all', icon: 'i-lucide-text-select', onSelect: () => term?.selectAll() },
  ],
  [{ label: 'Right-click pastes', type: 'checkbox' as const, checked: rightClickPastes.value, onUpdateChecked: (on: boolean) => setRightClickPastes(on) }],
])

/** The pane shows the session's grid scaled (a scale view, or a full view that does not size the session). */
const scaledView = ref(props.fit === 'scale')
/** Who sizes it and Fit to my window: on a full view of a controller that does not hold the size. */
const sizerChip = computed(() => chipFor(sizerView()))
/** Where the link the pointer is over goes (#1020), from its parsed address: shown at the foot of the terminal, as a browser shows it, before a click. */
const linkTip = ref<LinkTip | null>(null)
const sizedHere = computed(() => sizedElsewhere(sizerView()))
// The line that says so sits under the grid: the scaled grid is placed in the pane above it (applyScale).
const sizedLine = ref<HTMLElement>()
/** True once the process is gone: the cursor is hidden and stops blinking. */
const ended = ref(false)

let term: Terminal | undefined
/**
 * What this view writes into its terminal beside the session's bytes, in xterm.js's own write queue (utils/terminalStream.ts): a
 * welcome begins the terminal again at its size, `resize` and `ready` act once every byte before them is drawn, each fenced by its
 * terminal, its connection and its welcome; the view's own fits wait while a welcome's replay is read.
 */
const stream = new TerminalStream({
  giveUp: () => disconnect(true),
  fit: (kind) => (kind === 'take' ? takeSize() : fitAndResize(2)),
  ended: () => markEnded(),
})
let fit: FitAddon | undefined
/**
 * The session's connection (useSessionConnection): the transport, its control messages and the requests over it. This view is a
 * consumer of its output and its size; a move between ways (the `way` message) changes the session's way on the same connection.
 */
const conn = useSessionConnection(() => props.createTransport())
/** The way the terminal last drew: a move back to the terminal starts it again empty, with the new process. */
let drawnWay = 'terminal'
/**
 * A move back to the terminal owes this window's fit (askOwed): owed once the terminal has begun again, asked once the move is
 * over too, whichever of the two comes last, since the way message that begins it is sent while the move is still under way. Asked
 * by who holds the size (owedFitAsk): a window that holds it fits; one while nobody does measures without changing its terminal; one
 * that follows another's size asks nothing, its terminal kept at the session's grid, scaled.
 */
let owedFit = false
function askOwed() {
  if (!owedFit || !conn.takesTerminal()) return
  owedFit = false
  if (stream.owe('fit')) return
  askOwedFit(sizerView(), { fit: () => measure(true), measure: measureOwn, send: (cols, rows) => conn.resize(cols, rows) })
}
/**
 * The cell this full view last measured at its own font (fitPane), with what a cell's size depends on: the renderer, the device pixel
 * ratio and the fonts loaded. measureOwn reads it only while all three are as they were.
 */
let ownCell: { width: number; height: number; renderer: string; dpr: number; fonts: number } | undefined
/**
 * The size this full view would ask for, at its own font, read off its pane as the fit addon reads it (the pane less the terminal's
 * padding and the addon's 14 px kept for a scrollbar, over the cell), its terminal left as it is: 0 × 0 when no cell is known.
 */
function measureOwn(): { cols: number; rows: number } {
  const el = term?.element
  const pane = el?.parentElement
  const cell = ownCell
  if (!term || !el || !pane || !cell || cell.renderer !== renderer.value || cell.dpr !== window.devicePixelRatio || cell.fonts !== fontsLoaded) return helloSize(false, 0, 0)
  const ps = getComputedStyle(pane)
  const es = getComputedStyle(el)
  const px = (v: string) => Number.parseInt(v) || 0
  const gutter = term.options.scrollback === 0 ? 0 : 14
  const size = tileFit(
    { width: px(ps.width), height: px(ps.height) },
    { width: px(es.paddingLeft) + px(es.paddingRight) + gutter, height: px(es.paddingTop) + px(es.paddingBottom) },
    cell,
  )
  return size ? helloSize(true, size.cols, size.rows) : helloSize(false, 0, 0)
}
/** A full view leaves its scaled view for the font it would size the session at; an answer that leaves the size elsewhere scales it again. */
function leaveScaled() {
  if (props.fit !== 'fill' || !scaledView.value || !term) return
  scaledView.value = false
  if (term.element) {
    observer?.unobserve(term.element)
    term.element.style.transform = ''
  }
  term.options.fontSize = props.fontSize
}
/** The TRANSCRIPT frames this connection has received, on the host as data-transcript-frames (a chat's, row 7 draws them). */
const transcriptFrames = ref(0)
conn.onOutput((data) => term?.write(data))
conn.onControl(handleControl)
conn.onTranscript(() => transcriptFrames.value++)
/**
 * The session's first line (utils/pendingLine.ts), kept by this window: in the app's store beside the box drafts where the page keeps
 * the session's line (`draftKey`), else in this view's own (a link's page), which its chat's box then keeps its line in too. The full
 * view sends it by itself, once, when the chat is ready, or hands it back to the box (usePendingLine).
 */
const pendingKey = computed(() => props.draftKey ?? '')
const pendingLines: PendingLines = props.draftKey ? usePendingLines() : (reactive(new PendingLines()) as PendingLines)
const viewLines = props.draftKey ? null : { drafts: reactive(new RowDrafts()) as RowDrafts, own: reactive(new OwnLines()) as OwnLines }
if (viewLines) provide(BOX_LINES, viewLines)
if (!props.compact)
  usePendingLine(conn, {
    lines: pendingLines,
    key: () => pendingKey.value,
    mayWrite: () => conn.role.value === 'control' && !props.readOnly && !ended.value,
    ended: () => ended.value,
    drafts: viewLines?.drafts ?? useBoxDrafts(),
    own: viewLines?.own ?? useOwnLines(),
  })
/**
 * A session that opens in Chat (the connection's `opens`), while its terminal is not shown (`opensShown`): the full view draws the chat
 * starting over the terminal's pane, which stays attached, sized as any terminal and inert under it (ChatView's `starting`); and,
 * where this window knows the session opens in Chat (it launched it so, or its connection said so, its terminal shown or not), while
 * the move to its chat that began from there runs, and before its connection's welcome: the window that launched the session so draws
 * the chat from its first paint, never a terminal and its connecting card first (a welcome that says otherwise ends the mark,
 * usePendingLine). A tile shows its terminal meanwhile. A session that ended (its status) is not starting: its terminal, and what its
 * program printed as it ended, is drawn.
 */
const starting = computed(() => !props.compact && !ended.value && ((conn.opens.value && !conn.opensShown.value) || (pendingLines.opening(pendingKey.value) && (!conn.welcome.value || (conn.way.value === 'protocol' && conn.moving.value)))))
/**
 * A chat (the session's way `protocol`) is drawn by ChatView over the terminal's pane, from the same connection (design 11); the
 * terminal stays mounted under it, hidden, with its marks, for the move back. A tile shows the end of the conversation, read-only
 * (ChatView's tile form), never an empty terminal.
 */
const chatShown = computed(() => conn.way.value === 'protocol' || starting.value)
// A move that ended where it began (its chat did not start) leaves the terminal at the size it had: the fit skipped meanwhile is
// asked again. What the move's own refusal told goes with the move.
watch(
  () => conn.moving.value,
  (now, was) => {
    if (!was || now) return
    notice.value = noticeAfterMove(notice.value)
    askOwed()
    if (!chatShown.value) scheduleResize()
  },
)
const chatView = ref<{ showQuestion: () => void; showCode: (id: string) => void } | null>(null)
conn.onClose((info, t) => {
  if (conn.transport.value !== t) return
  connecting.value = false
  overlay.value = { title: info.error?.message || closeReason(info.code, info.reason), detail: info.error ? info.error.code : undefined }
  emit('closed', info)
})
let observer: ResizeObserver | undefined
let resizeTimer: number | undefined
let pingTimer: number | undefined
let stopWatch: (() => void) | undefined
let stopTheme: (() => void) | undefined
const existsCache = new Map<string, Promise<boolean>>()

// Colours follow the workbench palette in both colour modes (see useTerminalTheme).
const theme = useTerminalTheme()

function pathExists(path: string): Promise<boolean> {
  if (!conn.open() || !fileView.value) return Promise.resolve(false)
  let p = existsCache.get(path)
  if (!p) {
    p = conn
      .requestFile(path, true)
      .then((r) => r.header.exists)
      .catch(() => false)
    existsCache.set(path, p)
    if (existsCache.size > 2000) existsCache.clear()
  }
  return p
}

/** Underlines file locations that the session owner confirms exist. */
const fileLinkProvider: ILinkProvider = {
  provideLinks(y, callback) {
    const line = term?.buffer.active.getLine(y - 1)
    if (!line) return callback(undefined)
    const text = line.translateToString(true)
    const locs = findFileLocations(text)
    if (!locs.length) return callback(undefined)
    Promise.all(locs.map((l) => pathExists(l.path).then((ok) => (ok ? l : null)))).then((checked) => {
      const links: ILink[] = []
      for (const loc of checked) {
        if (!loc) continue
        links.push({
          range: { start: { x: loc.start + 1, y }, end: { x: loc.end, y } },
          text: text.slice(loc.start, loc.end),
          decorations: { underline: true, pointerCursor: true },
          activate: () => emit('openFile', { path: loc.path, line: loc.line }),
        })
      }
      callback(links.length ? links : undefined)
    })
  },
}

/**
 * Whether this view may size the session: a full view or a tile that takes input, unless the server said this connection may only
 * watch. A scaled or read-only view follows the session's size instead.
 */
function mayFit(): boolean {
  return props.fit !== 'scale' && !props.readOnly && role.value !== 'view'
}

/** Whether this view sizes the session now: it may, and it holds the size (round 14). */
function sizes(): boolean {
  return sizesSession(sizerView())
}

/** Whether the pane shows the session's grid scaled: a scale view, or once welcomed a full view that does not size the session. */
function scaled(): boolean {
  return showsScaled(sizerView())
}

/** What the fit addon reads of xterm.js's render service, which xterm.js keeps private: the cell's size in CSS pixels. */
type RenderService = { dimensions: { css: { cell: { width: number; height: number } } }; clear(): void }

/**
 * Fits the terminal to its pane: a full view with the fit addon; a tile as the addon does, but with no gutter kept for the scrollbar
 * every pane hides (tileFit), now that a tile keeps a scrollback.
 */
function fitPane() {
  if (!term || !fit) return
  if (props.fit !== 'tile') {
    fit.fit()
    // At its own font, the cell a later measure without a fit reads (measureOwn).
    const cell = (term as unknown as { _core?: { _renderService?: RenderService } })._core?._renderService?.dimensions?.css?.cell
    if (props.fit === 'fill' && term.options.fontSize === props.fontSize && cell?.width && cell.height) {
      ownCell = { width: cell.width, height: cell.height, renderer: renderer.value, dpr: window.devicePixelRatio, fonts: fontsLoaded }
    }
    return
  }
  const el = term.element
  const pane = el?.parentElement
  const render = (term as unknown as { _core?: { _renderService?: RenderService } })._core?._renderService
  const cell = render?.dimensions?.css?.cell
  if (!el || !pane || !render || !cell) return
  const ps = getComputedStyle(pane)
  const es = getComputedStyle(el)
  const px = (v: string) => Number.parseInt(v) || 0
  const size = tileFit(
    { width: px(ps.width), height: px(ps.height) },
    { width: px(es.paddingLeft) + px(es.paddingRight), height: px(es.paddingTop) + px(es.paddingBottom) },
    cell,
  )
  if (!size || (size.cols === term.cols && size.rows === term.rows)) return
  // As the addon does: the whole screen is drawn again at the new size.
  render.clear()
  term.resize(size.cols, size.rows)
}

/**
 * Fits the terminal to its pane when this view sizes the session (or, asking, may: the hello says the size its window would give the
 * session, which the owner decides on), and returns the size to ask for: 0 × 0 (follow) otherwise, or before the pane is laid out.
 */
function measure(asking = false): { cols: number; rows: number } {
  const h = host.value
  if (!(asking ? mayFit() : sizes()) || !term || !fit || !h?.clientWidth || !h.clientHeight) return helloSize(false, 0, 0)
  fitPane()
  return helloSize(true, term.cols, term.rows)
}

/**
 * Fits and resizes the session once this view's own pane has stopped changing size (FIT_DEBOUNCE_MS), as it becomes visible again, or once
 * the font has loaded. Never in answer to another viewer's resize: two views of one session take turns only when one of them attaches or
 * its pane changes (latest controller wins), never back and forth.
 */
function scheduleResize() {
  if (!sizes()) return
  window.clearTimeout(resizeTimer)
  resizeTimer = window.setTimeout(() => fitAndResize(2), FIT_DEBOUNCE_MS)
}

/**
 * Fits, resizes the session, and checks a frame later that the screen fits its pane: xterm may measure its cells again as it renders the
 * new size (the bundled font settling in), and then the fit is done again, `retries` times at most.
 */
function fitAndResize(retries: number) {
  // While a welcome's replay is read the fit waits for its `ready` (the stream makes it then): sized now, the bytes before it would
  // be drawn at a size they were not written for.
  if (stream.owe('fit')) return
  fitPasses.value++
  const { cols, rows } = measure()
  // A chat has no terminal to size: the pane is fitted for the move back, and the session is asked nothing; nor is a session whose
  // move is under way, whoever began it (it may run its chat already, and the switch's line above the pane changes its size as the
  // move begins): conn.resize sends nothing then (takesTerminal).
  if (cols && conn.resize(cols, rows)) fitResizes.value++
  window.requestAnimationFrame(() => {
    if (retries > 0 && cols && overflows()) fitAndResize(retries - 1)
    else scheduleTileScale()
  })
}

/** Whether the terminal's screen, with its padding, is wider or taller than its pane. */
function overflows(): boolean {
  const el = term?.element
  const h = host.value
  const screen = el?.querySelector<HTMLElement>('.xterm-screen')
  if (!el || !h || !screen) return false
  const style = getComputedStyle(el)
  const padX = Number.parseFloat(style.paddingLeft) + Number.parseFloat(style.paddingRight)
  const padY = Number.parseFloat(style.paddingTop) + Number.parseFloat(style.paddingBottom)
  return screen.offsetWidth + padX > h.clientWidth || screen.offsetHeight + padY > h.clientHeight
}

function onVisibility() {
  if (document.visibilityState === 'visible') scheduleResize()
}

// Tile mode's safety net: while another viewer has made the session larger
// than the tile, the screen is scaled down to show it whole; at the tile's own
// size it is not scaled at all.
let tileFrame: number | undefined
function applyTileScale() {
  const el = term?.element
  const h = host.value
  if (props.fit !== 'tile' || !el || !h) return
  const screen = el.querySelector<HTMLElement>('.xterm-screen')
  if (!screen) return
  const style = getComputedStyle(el)
  const padX = Number.parseFloat(style.paddingLeft) + Number.parseFloat(style.paddingRight)
  const padY = Number.parseFloat(style.paddingTop) + Number.parseFloat(style.paddingBottom)
  const s = tileScale({ width: h.clientWidth, height: h.clientHeight }, { width: screen.offsetWidth + padX, height: screen.offsetHeight + padY })
  el.style.transform = s < 1 ? `scale(${s})` : ''
}

function scheduleTileScale() {
  if (props.fit !== 'tile' || tileFrame !== undefined) return
  tileFrame = window.requestAnimationFrame(() => {
    tileFrame = undefined
    applyTileScale()
  })
}

// Scale mode: search for the largest font size whose grid fits the pane (a full
// view: up to its own size; scaleStep), then apply the remaining factor, when it
// shrinks, as a CSS transform so the whole screen stays visible: only where the
// least size does not fit, since xterm.js places a pointer in a shrunk grid as if
// it were not. The font it settled on is on the host as data-scaled-font, for a
// test to read once it has settled.
const scaledAt = ref<number>()
let scaleFrame: number | undefined
/** The search for the font of the grid, pane and cells it is named by (scaleStep): begun again when any of them changes. */
let fontSearch: FontSearch | undefined
/** Each font's measured box for the grid and cells now (scaleStep): a pane that changes is answered from them, with no draw. */
let fontMeasures: FontMeasures | undefined
/** The font changes the scaled view has made, and how many of them drew a size never measured for its grid: for a test to read. */
const scaleChanges = ref(0)
const scaleTries = ref(0)
/** How many times the bundled font has loaded: a font's cells are measured again then. */
let fontsLoaded = 0

function applyScale() {
  const el = term?.element
  const h = host.value
  if (!term || !el || !h || !scaledView.value) return
  const natW = el.offsetWidth
  const natH = el.offsetHeight
  const hw = h.clientWidth
  // A view that cannot take the size keeps the bottom of its pane for the line under the grid that says why (sizedHere).
  const line = sizedHere.value ? sizedLine.value : undefined
  const hh = h.clientHeight - (line ? line.offsetHeight + 12 : 0)
  if (!natW || !natH || !hw || hh <= 0) return
  const k = Math.min(hw / natW, hh / natH)
  const font = term.options.fontSize ?? props.fontSize
  const cap = scaleFontCap(props.fit, props.fontSize)
  const at = { cols: term.cols, rows: term.rows, width: hw, height: hh, cap, dpr: window.devicePixelRatio, renderer: renderer.value, fonts: fontsLoaded }
  const step = scaleStep(fontSearch, fontMeasures, at, font, { width: natW, height: natH })
  fontSearch = step.search
  fontMeasures = step.measures
  if (step.font !== font) {
    scaleChanges.value++
    if (step.tried) scaleTries.value++
    // A try: drawn at about the size the grid has now, so that a size that does not fit shows inside the pane until it is measured.
    const t = Math.min((k * font) / step.font, 1)
    el.style.transform = `translate(${Math.round((hw - (natW * step.font * t) / font) / 2)}px, ${Math.round((hh - (natH * step.font * t) / font) / 2)}px) scale(${t})`
    term.options.fontSize = step.font
    // Measured again on the next frame: xterm.js sizes the element as the font is set, and two sizes with cells as large resize
    // nothing for the observer to see.
    scheduleScale()
    return
  }
  scaledAt.value = font
  const s = Math.min(k, 1)
  const tx = Math.round((hw - natW * s) / 2)
  const ty = Math.round((hh - natH * s) / 2)
  el.style.transform = `translate(${tx}px, ${ty}px) scale(${s})`
}

/**
 * Switches the pane between filling it (this view sizes the session) and showing the session's grid scaled (it does not), as the
 * welcome and every resize say who sizes it.
 */
function applyFitMode() {
  const want = scaled()
  const el = term?.element
  if (want === scaledView.value) {
    if (want) scheduleScale()
    return
  }
  scaledView.value = want
  if (want) {
    fontSearch = undefined
    if (el) observer?.observe(el)
    scheduleScale()
  } else {
    if (el) {
      observer?.unobserve(el)
      el.style.transform = ''
    }
    scaledAt.value = undefined
    if (term) term.options.fontSize = props.fontSize
    scheduleResize()
  }
}

/**
 * Fit to my window (round 14): this window takes the session's size, at its own size. A pane with no size to give (the terminal
 * collapsed under the editor, #432 review round 2) takes nothing: fitted there it would ask a row or none of every viewer.
 */
function takeSize() {
  // A press while a welcome's replay is read takes the size at its `ready`, over any fit of the view's own then owed.
  if (stream.owe('take')) return
  const h = host.value
  // Nothing is taken from a chat or a session whose move is under way (takesTerminal), whatever asks: the menu's Fit to my window too.
  if (!term || !fit || !conn.takesTerminal() || !mayFit() || !h?.clientWidth || !h.clientHeight) return
  const el = term.element
  if (el) el.style.transform = ''
  term.options.fontSize = props.fontSize
  fitPane()
  conn.resize(term.cols, term.rows, true)
  sizedBy.value = subscriberId.value
  applyFitMode()
}

// The line under the grid shown or gone: the grid is placed again around it.
watch(sizedHere, () => {
  if (scaledView.value) scheduleScale()
}, { flush: 'post' })

// Another renderer draws a font's cells otherwise: the search begins again (its name holds the renderer).
watch(renderer, () => {
  if (scaledView.value) scheduleScale()
})

// The device pixel ratio changed (a zoom, another screen): a font's cells may be other widths, and the search begins again (its name
// holds the ratio), whether or not the grid's box changed with it.
let dprQuery: MediaQueryList | undefined
function onDprChange() {
  watchDpr()
  if (scaledView.value) scheduleScale()
}
function watchDpr() {
  dprQuery?.removeEventListener('change', onDprChange)
  dprQuery = window.matchMedia?.(`(resolution: ${window.devicePixelRatio}dppx)`)
  dprQuery?.addEventListener('change', onDprChange)
}

function scheduleScale() {
  if (scaleFrame !== undefined) return
  scaleFrame = window.requestAnimationFrame(() => {
    scaleFrame = undefined
    applyScale()
  })
}

function isEnded(status: string) {
  return status === 'exited' || status === 'stopped'
}

/**
 * A finished process has no cursor. The DECTCEM hide sequence goes through
 * the terminal's own write queue, so it lands after any replayed output.
 */
function markEnded() {
  ended.value = true
  if (!term) return
  term.options.cursorBlink = false
  term.write('\x1b[?25l')
}

function handleControl(msg: ControlMessage) {
  switch (msg.t) {
    case 'welcome':
      drawnWay = msg.way ?? 'terminal'
      role.value = msg.role
      fileView.value = msg.fileView
      subscriberId.value = msg.subscriberId ?? ''
      sizerKnown.value = !!msg.sizer
      sizedBy.value = msg.sizedBy ?? ''
      sessionSize.value = { cols: msg.cols, rows: msg.rows }
      welcomed.value = true
      existsCache.clear()
      // The terminal begins again at the welcome's size, after every byte before it, whatever follows: the state, the raw
      // replay or nothing. A session that already ended is marked so at the replay's `ready`.
      stream.welcome(msg, isEnded(msg.status))
      scheduleTileScale()
      applyFitMode()
      emit('welcome', msg)
      break
    case 'ready':
      stream.ready()
      break
    case 'resize':
      // Another viewer's resize is followed, never answered with one of this view's own. It also says who sizes the session now.
      // Once every byte before it is drawn: the bytes were written at the size before it.
      stream.barrier(() => {
        if (sizerKnown.value) sizedBy.value = msg.by ?? ''
        if (msg.cols && msg.rows) sessionSize.value = { cols: msg.cols, rows: msg.rows }
        if (msg.cols && msg.rows && (term?.cols !== msg.cols || term?.rows !== msg.rows)) term?.resize(msg.cols, msg.rows)
        scheduleTileScale()
        applyFitMode()
      })
      break
    case 'status':
      emit('status', msg.status, msg.exitCode)
      // The end is the page's to say (UX3 R16: the session page's foot, the header's mark): no badge over the terminal's last screen.
      if (isEnded(msg.status)) markEnded()
      break
    case 'attention':
      // A question answered by keys in the terminal reads as none to offer (liveAttention, #258); the paste control keeps it as sent.
      shownAttention.value = { state: msg.state, message: msg.message, source: msg.source, kind: msg.kind, options: msg.options, id: msg.id, answered: msg.answered, plan: msg.plan, decision: msg.decision }
      emit('attention', liveAttention(shownAttention.value))
      break
    case 'viewers':
      roster.value = msg.list ?? []
      emit('viewers', { count: msg.count, list: msg.list })
      break
    case 'activity':
      emit('activity', { at: msg.at, type: msg.type, by: msg.by, byName: msg.byName, message: msg.message, url: msg.url, to: msg.to, tool: msg.tool, op: msg.op, path: msg.path })
      break
    case 'chat':
      emit('chat', msg)
      break
    case 'decisions_changed':
      emit('decisionsChanged')
      break
    case 'way':
      // The session moved between its terminal and its chat on this connection: the terminal starts again empty with the new
      // process (its ring and screens are new on the owner too).
      if (msg.way !== drawnWay) {
        drawnWay = msg.way
        // What was told for the way left goes with it (a refusal of a size sent as the move began).
        notice.value = noticeAfterWay(notice.value, msg.way)
        const way = msg.way
        // Back in the terminal: the new process starts at the size the session had before the chat, which refused every resize
        // meanwhile; this window's fit is asked again, as its connect asks it (the owner takes it from the window that sizes the
        // session, or from one of the owner's own when none does), once the terminal has begun again and the move is over
        // (askOwedFit). The begin reads the session's size as it runs, after the resizes written before it have set it.
        stream.way(() => sessionSize.value, () => {
          owedFit = way === 'terminal'
          askOwed()
        })
      }
      break
    case 'chat_history':
      emit('chatHistory', msg)
      break
    case 'chat_roster':
      emit('chatRoster', msg)
      break
    case 'nvim_event':
      emit('nvim', msg)
      break
    case 'error':
      // An error naming a request (a chat post or send) is that request's, not the terminal's.
      if (msg.requestId) {
        emit('requestError', { code: msg.code, message: msg.message, requestId: msg.requestId })
        break
      }
      if (msg.code === 'read_only') tell('This link is view-only')
      else if (msg.code !== 'bad_frame' && !(msg.code === 'not_terminal' && chatShown.value)) tell(msg.message, conn.moving.value || msg.code === 'moving')
      break
  }
}

async function connect() {
  if (!term || connecting.value) return
  disconnect(false)
  overlay.value = null
  notice.value = null
  connecting.value = true
  // A fresh connection starts live again; its welcome begins the terminal again, which also re-shows the cursor. Its own size is
  // sent as it connects, over a fit a move back owed.
  ended.value = false
  owedFit = false
  term.options.cursorBlink = !props.compact
  // The state of the terminal it keeps, unless a state was cut on its way before (the stream steps down).
  const state = stream.connect(term.options.scrollback ?? props.scrollback)
  try {
    role.value = ''
    welcomed.value = false
    sizerKnown.value = false
    // The hello says the size this window would give the session, at the font it would use: not the scaled one.
    leaveScaled()
    const connected = conn.connect({ ...measure(true), ...(state ? { state } : {}) })
    const t = conn.transport.value!
    stopWatch = watch([t.kind, t.state, t.rtt], ([kind, state, rtt]) => emit('transport', { kind, state, rtt }), { immediate: true })
    await connected
    t.ping()
    // Through the connection's guard: a welcome that says a chat or a move under way is sent no size (takesTerminal); nor is one
    // whose replay is read, which makes the fit at its `ready`.
    if (sizes() && conn.transport.value === t && conn.takesTerminal() && !stream.owe('fit')) {
      const { cols, rows } = measure()
      if (cols) conn.resize(cols, rows)
    }
    // The terminal takes the focus only when nothing else has it: a person who moved to the filter, the chat or a field while it
    // connected keeps their place (the connect used to take it back, and a shortcut pressed meanwhile lost its target).
    if (props.autoFocus && !props.readOnly && !chatShown.value && focusIsFree()) term.focus()
  } catch (e) {
    if (!overlay.value) overlay.value = { title: (e as Error).message }
  } finally {
    connecting.value = false
  }
}

function disconnect(showOverlay = true) {
  stream.disconnect()
  stopWatch?.()
  stopWatch = undefined
  conn.disconnect()
  if (showOverlay && !overlay.value) overlay.value = { title: 'Disconnected' }
}

function writeFile(path: string, data: Uint8Array, opts?: FileWriteOptions): Promise<FileResponse> {
  return conn.writeFile(path, data, opts)
}
function nvimOpen(path: string): Promise<NvimEvent> {
  return conn.nvimOpen(path)
}
function nvimInput(id: string, keys: string, seq?: number): void {
  conn.nvimInput(id, keys, seq)
}
/**
 * Whether nothing holds the focus (the page itself, or this terminal): a terminal that connects may take it then. A dialog that closed
 * holds none, though it keeps it until its closing animation ends: a session it started can be here before that, and asks only once.
 */
function focusIsFree(): boolean {
  if (typeof document === 'undefined') return true
  const el = document.activeElement
  return !el || el === document.body || !!host.value?.contains(el) || !!el.closest('[role="dialog"][data-state="closed"]')
}
function nvimSwap(id: string, choice: NvimSwapChoice): void {
  conn.nvimSwap(id, choice)
}
function nvimClose(id: string, discard?: boolean): void {
  conn.nvimClose(id, discard)
}
function requestFile(path: string, stat = false, extra: FileGetExtra = {}): Promise<FileResponse> {
  return conn.requestFile(path, stat, extra)
}

/** Sends text to the PTY as if typed; false when not sent: not open, a chat, a move under way (the connection's takesTerminal). */
function sendInput(text: string): boolean {
  // A read-only view (a thumbnail, a view link's) types nothing, whatever asks: a chord's newline or a page's call.
  if (props.readOnly) return false
  return conn.sendInput(encodeText(text))
}

/** Submits a line through the session's owner (a paste, then Enter); false when the transport is not open or the line is past the control bound as encoded. */
function submit(text: string): boolean {
  if (props.readOnly) return false
  return conn.submit(text)
}

/**
 * Replies to the agent's question the person was shown (`question`, the attention's id): settles true once the owner took it,
 * false once sent to an older owner that says nothing, and rejects with a ReplyError when it did not go (`question_answered`: the
 * question no longer waits, nothing was sent; `not_connected`).
 */
function answer(reply: QuestionReply, opts: { sent?: () => void } = {}): Promise<boolean> {
  return conn.answer(reply, opts)
}

/**
 * The lane of a decision link's connection (utils/transport/decide.ts): this view's transport while its owner's welcome says
 * `decisions`, null otherwise (no connection, or a link that is no decision link's).
 */
function lane(): LaneWire | null {
  return conn.lane()
}

/** Posts to the chat; false when the transport is not open (the caller queues it). */
function chat(post: ChatPost): boolean {
  return conn.chat(post)
}

/** Types a kept chat message into the agent; false when the transport is not open. */
function chatSend(send: ChatSend): boolean {
  return conn.chatSend(send)
}

/** The screen as text, a line a row (the Roundhouse's thumbnails, #310): what this view shows, from its own connection. */
function snapshot(): string[] | null {
  if (!term) return null
  const b = term.buffer.active
  const lines: string[] = []
  for (let y = 0; y < term.rows; y++) lines.push(b.getLine(b.viewportY + y)?.translateToString(true) ?? '')
  return lines
}
defineExpose({ connection: conn, starting, showQuestion: () => chatView.value?.showQuestion(), showCode: (id: string) => chatView.value?.showCode(id), connect, disconnect, requestFile, writeFile, nvimOpen, nvimInput, nvimClose, nvimSwap, sendInput, submit, answer, chat, chatSend, lane, focus: () => term?.focus(), scrollToBottom: () => term?.scrollToBottom(), takeSize, sizerShown: () => !!sizerChip.value && !chatShown.value, snapshot, openPaste })

onMounted(() => {
  // One handler for the terminal's web links of both kinds, the hyperlinks an agent prints (OSC 8, xterm's linkHandler: without it
  // xterm asked with the page's confirm, #1020) and the addresses in the text (the web-links addon): a plain single click opens a
  // new tab once at the parsed address, a double-click, another button, an Alt+click or a drag that selected text does not, and
  // while the program holds the mouse only Shift+click (⌘+click on a Mac), the press the terminal keeps from it, does, and another
  // click offers it in a note; the pointer over a link shows where it goes; a link to any other scheme is none.
  const links = terminalLinkHandler({
    open: openWebLink,
    opened: (url) => emit('linkOpened', url),
    offer: (url) => emit('linkOffered', url),
    show: (tip) => (linkTip.value = tip),
    selected: () => !!term?.hasSelection(),
    mac: isMac,
    // The program's clicks are the program's only where this page reports them to it: a page that may not type keeps every click.
    appMouse: () => appHoldsMouse() && canPaste(),
  })
  term = new Terminal({
    linkHandler: links,
    cursorBlink: !props.compact,
    scrollback: Math.max(1, props.scrollback),
    allowProposedApi: true,
    disableStdin: !!props.readOnly,
    fontSize: props.fontSize,
    fontFamily: '"JetBrains Mono Variable", ui-monospace, SFMono-Regular, Menlo, Consolas, "Liberation Mono", monospace',
    theme: theme.value,
    convertEol: false,
    // Right-click is copy or paste (round 15), never a word selection first.
    rightClickSelectsWord: false,
  })
  rightClickPastes.value = readRightClickPastes(typeof localStorage === 'undefined' ? null : localStorage)
  touch.value = navigator.maxTouchPoints > 0 || !!window.matchMedia?.('(pointer: coarse)').matches
  term.onSelectionChange(() => (hasSelection.value = !!term?.hasSelection()))
  term.onResize(({ cols, rows }) => (grid.value = { cols, rows }))
  stopTheme = watch(theme, (t) => {
    if (term) term.options.theme = t
  })
  fit = new FitAddon()
  term.loadAddon(fit)
  term.loadAddon(new WebLinksAddon((event, uri) => links.activate(event, uri), { hover: (event, uri) => links.hover(event, uri), leave: () => links.leave() }))
  term.registerLinkProvider(fileLinkProvider)
  // Shift+Enter and Ctrl+Enter are a newline in the agent's prompt, not a
  // submit: the session gets ESC CR instead of xterm's plain CR. Alt+<page
  // shortcut> is for the page, not the agent: xterm skips it and the keydown
  // bubbles to the shortcut handlers. Everything else reaches the PTY.
  term.attachCustomKeyEventHandler((e) => {
    // A standalone Escape on a session that opens in Chat, or that is still fresh in its terminal, is marked here and named as it is
    // emitted (onData); xterm handles the key as always, its composition flushed first and the event's propagation its own.
    const fresh = movesKeptFresh({ way: conn.way.value, fresh: conn.fresh.value })
    if (namedEscape(e, { escapeKey: conn.welcome.value?.escapeKey === true, opens: conn.opens.value, fresh, controls: conn.role.value === 'control', readOnly: props.readOnly })) {
      escapeMarked = true
      setTimeout(() => (escapeMarked = false), 0)
    }
    // Copy and paste (round 15): the page copies; a paste is the browser's own, which reaches xterm's text area.
    const clip = clipboardKey(e, { hasSelection: !!term?.hasSelection(), canPaste: canPaste(), mac: isMac })
    if (clip) {
      if (e.type === 'keydown') {
        if (clip === 'copy' || clip === 'copy-and-clear') {
          e.preventDefault()
          copySelection(clip === 'copy-and-clear')
        } else if (clip === 'swallow') {
          e.preventDefault()
        }
      }
      return false
    }
    if (newlineChord(e)) {
      if (e.type === 'keydown') sendInput(NEWLINE_IN_PROMPT)
      return false
    }
    // The Alt chords the page owns go back to it; so does ⌘K on a Mac (#302), a chord no PTY takes. Ctrl+K stays the shell's.
    if (e.type === 'keydown' && isMac && e.metaKey && !e.ctrlKey && !e.altKey && e.code === 'KeyK') return false
    // Shift is not one of the page's chords: Alt+Shift+anything stays the terminal's (Codex's round on #303).
    return !(e.type === 'keydown' && e.altKey && !e.ctrlKey && !e.metaKey && !e.shiftKey && (ALT_PASSTHROUGH_CODES.has(e.code) || pageAltCodes.has(e.code)))
  })
  term.open(host.value!)
  stream.term = term
  frameSeam?.terminal?.(term)
  grid.value = { cols: term.cols, rows: term.rows }
  // Capture, so a right-click that copies or pastes never reaches the menu's trigger.
  window.addEventListener('mousedown', onAnyMouseDown, true)
  window.addEventListener('keydown', onAnyKeyDown, true)
  host.value!.addEventListener('contextmenu', onContextMenu, true)
  // After term.open, so that xterm's own listeners on its screen see a move before this one.
  screenEl = term.element?.querySelector<HTMLElement>('.xterm-screen') ?? null
  screenEl?.addEventListener('mousemove', onScreenMouseMove)
  host.value!.addEventListener('mousemove', onHostMouseMove, true)
  // Re-measure once the bundled font has loaded so cell metrics are exact.
  document.fonts?.ready.then(() => {
    if (!term) return
    // A font's cells are measured again: the search begins again (its name holds the count).
    fontsLoaded++
    if (scaledView.value) scheduleScale()
    else scheduleResize()
  })
  // The renderer in use, for anyone measuring the tiles (data-renderer on
  // the host): webgl once the addon is up, dom when it is not available or
  // its context is lost.
  renderer.value = 'dom'
  try {
    const webgl = new WebglAddon()
    webgl.onContextLoss(() => {
      webgl.dispose()
      renderer.value = 'dom'
    })
    term.loadAddon(webgl)
    renderer.value = 'webgl'
  } catch {
    /* canvas renderer fallback */
  }
  // A chat takes no keys, nor a session whose move is under way: what the hidden terminal would send (a key, a paste, a report it
  // answers) is sent nothing (the connection's takesTerminal).
  term.onData((data) => {
    // Every emission ends the mark of a standalone Escape; its own byte goes as a `key` naming it, in its turn, anything else as INPUT.
    const emission = escapeEmission(escapeMarked, data)
    escapeMarked = false
    if (emission === 'key') void conn.sendKey(KEY_ESCAPE)
    else void conn.sendInput(encodeText(data))
  })
  term.onBinary((data) => {
    if (!conn.takesTerminal()) return
    const bytes = new Uint8Array(data.length)
    for (let i = 0; i < data.length; i++) bytes[i] = data.charCodeAt(i) & 0xff
    conn.sendInput(bytes)
  })
  if (sizes() && host.value?.clientWidth && host.value.clientHeight) fitPane()
  observer = new ResizeObserver(() => {
    if (scaledView.value) {
      scheduleScale()
    } else {
      scheduleResize()
    }
  })
  observer.observe(host.value!)
  if (scaledView.value && term.element) observer.observe(term.element)
  watchDpr()
  // A tab brought back sizes its session again: the view the person looks at wins.
  document.addEventListener('visibilitychange', onVisibility)
  pingTimer = window.setInterval(() => conn.ping(), 10000)
  if (props.autoConnect) connect()
})

onBeforeUnmount(() => {
  window.removeEventListener('mousedown', onAnyMouseDown, true)
  window.removeEventListener('keydown', onAnyKeyDown, true)
  host.value?.removeEventListener('contextmenu', onContextMenu, true)
  host.value?.removeEventListener('mousemove', onHostMouseMove, true)
  screenEl?.removeEventListener('mousemove', onScreenMouseMove)
  screenEl = null
  observer?.disconnect()
  dprQuery?.removeEventListener('change', onDprChange)
  document.removeEventListener('visibilitychange', onVisibility)
  stopTheme?.()
  if (scaleFrame !== undefined) window.cancelAnimationFrame(scaleFrame)
  if (tileFrame !== undefined) window.cancelAnimationFrame(tileFrame)
  window.clearTimeout(resizeTimer)
  window.clearInterval(pingTimer)
  disconnect(false)
  stream.term = null
  term?.dispose()
  term = undefined
})
</script>

<template>
  <div class="relative h-full w-full overflow-hidden" :class="compact ? '' : 'rounded-lg border border-default'" :data-session-way="conn.way.value" :data-way-noted="conn.noted.value || undefined" :data-opening="starting ? 'starting' : conn.opens.value && !ended ? 'shown' : undefined" :data-welcomed="welcomed || undefined" :data-fresh="conn.fresh.value || undefined" :data-transcript-frames="transcriptFrames">
    <UContextMenu :items="terminalMenu" :disabled="compact">
      <div ref="host" class="terminal-host" :class="{ 'terminal-compact': compact, 'terminal-scale': scaledView, 'terminal-tile': props.fit === 'tile', invisible: chatShown }" :inert="chatShown || undefined" :data-ended="ended ? 'true' : undefined" :data-renderer="renderer" :data-cols="grid.cols || undefined" :data-rows="grid.rows || undefined" :data-scaled-font="scaledAt" :data-scale-changes="scaleChanges" :data-scale-tries="scaleTries" :data-fit-passes="fitPasses" :data-fit-resizes="fitResizes" :aria-label="readOnly ? 'terminal (read-only)' : 'terminal'" role="region" />
    </UContextMenu>

    <!-- A chat, over the terminal's pane: the whole view, or a tile's form (the end of the conversation, read-only). The page's `ask` (the card for a question) goes to the chat,
         which draws it just above its box. -->
    <ChatView v-if="chatShown && !compact" ref="chatView" :connection="conn" :starting="starting" :pending="pendingLines" :pending-key="pendingKey" :read-only="readOnly || ended" :operator="operator" :verbatim="verbatim" :opens-changes="opensChanges" :open-terminal="openTerminal" :agent-name="agentName" :agent-id="agentId" :draft-key="draftKey" :asked="asked" class="absolute inset-0 z-10" @open-diff="emit('openChange', $event)" @reply="(text, question, taken) => emit('reply', text, question, taken)">
      <template v-if="$slots.ask" #ask><slot name="ask" /></template>
    </ChatView>
    <ChatView v-else-if="chatShown" tile :connection="conn" read-only :operator="operator" class="absolute inset-0 z-10" />

    <!-- Where the link under the pointer goes, from its parsed address whatever its words (#1020); text, never markup. The scheme and
         host come first and are never cut (a long one wraps); only the path after them is cut, at its end. A visual aid, as a
         browser's: not a live region. -->
    <p v-if="linkTip" class="pointer-events-none absolute bottom-2 left-2 z-20 flex max-w-[calc(100%-1rem)] min-w-0 flex-wrap rounded-md border border-default bg-default/95 px-2 py-1 text-xs text-default shadow-sm" aria-hidden="true" data-terminal-link-tip>
      <span class="min-w-0 max-w-full font-medium break-all" data-link-tip-origin>{{ linkTip.origin }}</span><span class="min-w-0 max-w-full truncate text-muted" data-link-tip-rest>{{ linkTip.rest }}</span><span v-if="linkTip.hint" class="ml-2 shrink-0 font-medium" data-link-tip-hint>{{ linkTip.hint }}</span>
    </p>

    <div v-if="sizerChip && !chatShown" class="absolute right-2 bottom-2 z-10 flex items-center gap-2 rounded-md border border-default bg-default/90 py-1 pr-1 pl-2.5 text-xs shadow-sm backdrop-blur-sm" data-terminal-sizer :data-sizer-by="sizedBy">
      <UIcon name="i-lucide-scaling" class="size-3.5 text-muted" />
      <span class="text-muted">Sized by <span class="font-medium text-default" data-sizer-name>{{ sizerChip.who }}</span> · <span class="font-mono">{{ sizerChip.cols }} × {{ sizerChip.rows }}</span></span>
      <UButton label="Fit to my window" icon="i-lucide-maximize-2" size="xs" color="neutral" variant="soft" data-fit-mine @click="takeSize" />
    </div>

    <!-- A view that cannot take the size (a view-only link) says why its grid may be small, under it (#906). -->
    <p v-else-if="sizedHere && !chatShown" ref="sizedLine" class="absolute inset-x-0 bottom-2 z-10 mx-auto w-fit max-w-[calc(100%-1rem)] truncate rounded-md border border-default bg-default/90 px-2.5 py-1 text-xs text-muted shadow-sm backdrop-blur-sm" data-terminal-sized-elsewhere>Another window sets this session's size.</p>

    <template v-if="!compact && canPaste() && !chatShown">
      <IconButton v-if="touch && !pasteBlocked" icon="i-lucide-clipboard-paste" size="xs" color="neutral" variant="soft" class="absolute bottom-2 left-2 z-10" label="Paste into the terminal" data-terminal-paste @click="pasteOpen = true" />
      <UModal v-model:open="pasteOpen" title="Paste into the terminal" description="What you paste or type here goes to the terminal as a paste, with no Enter: press Enter in the terminal yourself.">
        <template #body>
          <form :id="pasteForm" class="flex flex-col gap-2" :data-terminal-paste-shown="startupShown(shownAttention)" :data-terminal-paste-answered="shownAttention?.answered || undefined" @submit.prevent="typePaste">
            <UTextarea v-model="pasteText" :rows="3" autofocus autocomplete="off" autocapitalize="off" autocorrect="off" :spellcheck="false" class="w-full" aria-label="Text to type into the terminal" data-terminal-paste-text />
            <p v-if="holdsBreak(pasteText)" class="text-xs text-muted" data-terminal-paste-breaks>{{ PASTE_BREAKS }}</p>
            <p v-if="pasteNote || pasteBlocked" class="text-xs text-warning" role="status" data-terminal-paste-note>{{ pasteNote || PASTE_HELD }}</p>
          </form>
        </template>
        <template #footer>
          <div class="flex w-full justify-end gap-2">
            <UButton label="Cancel" color="neutral" variant="outline" @click="pasteOpen = false" />
            <UButton type="submit" :form="pasteForm" label="Type it" icon="i-lucide-keyboard" :disabled="!pasteText" data-terminal-paste-send />
          </div>
        </template>
      </UModal>
    </template>

    <div v-if="notice && !compact" class="absolute top-2 right-2 z-10">
      <UBadge :label="notice.text" color="warning" variant="solid" size="sm" class="cursor-pointer" data-terminal-notice @click="notice = null" />
    </div>

    <div v-if="compact && overlay" class="absolute inset-0 z-20 flex items-center justify-center bg-black/60 text-[10px] text-white">{{ overlay.title }}</div>
    <!-- While the chat is drawn starting the connection is made under it: no connecting card over it (a failure's card still shows);
         nor once the welcome is read, while the connect's last step ends. -->
    <div v-else-if="overlay || (connecting && !welcomed && !starting)" class="absolute inset-0 z-20 flex items-center justify-center bg-black/60 backdrop-blur-[1px]">
      <div class="flex flex-col items-center gap-3 rounded-lg bg-default/95 px-6 py-5 text-center shadow-lg border border-default max-w-sm">
        <template v-if="connecting && !overlay">
          <UIcon name="i-lucide-loader-circle" class="size-6 animate-spin text-primary" />
          <p class="text-sm">Connecting…</p>
        </template>
        <template v-else-if="overlay">
          <UIcon name="i-lucide-plug-zap" class="size-6 text-warning" />
          <p class="text-sm font-medium">{{ overlay.title }}</p>
          <p v-if="overlay.detail" class="text-xs text-muted font-mono">{{ overlay.detail }}</p>
          <UButton label="Reconnect" icon="i-lucide-refresh-cw" size="sm" @click="connect" />
        </template>
      </div>
    </div>
  </div>
</template>
