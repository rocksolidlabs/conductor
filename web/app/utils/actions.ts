import type { DropdownMenuItem } from '@nuxt/ui'
import type { SessionInfo } from '~/composables/useSessions'
import { ATTEMPT_REASON, hostedReason } from './clone'

/**
 * The one action system (#302, principle 2): what a row of the sidebar, a
 * row of the command palette, the account menu and a page offer is one
 * descriptor each, rendered by whoever shows it. The sidebar's menus are
 * `toMenuItems` over these; the palette renders the same descriptors as
 * row actions, and runs them with their keys.
 */
export type ActionKind = 'session' | 'run' | 'shared' | 'account' | 'page' | 'global'

/**
 * The question a destructive row asks before it runs (#1075): its title and detail, and its two buttons' words, made where the question
 * is: `confirm` does it, `keep` leaves things as they are. They are never the same word, and they are the words the action's own dialog
 * elsewhere says (a task's Cancel: Keep it / Cancel the task), so a question in the palette reads as the one in the row's menu.
 */
export interface Ask {
  title: string
  detail: string
  confirm: string
  keep: string
}

export interface Action {
  /** Stable within its kind: `open`, `share`, `stop`… The palette keys frecency by kind, id and target. */
  id: string
  label: string
  icon?: string
  /** The keys that run it where its list has the focus, as UKbd values. */
  kbds?: string[]
  kind: ActionKind
  /** What it is about: a session, run or shared link id. */
  target?: string
  /** A destructive action asks this in the row before it runs. */
  ask?: Ask
  color?: 'error'
  disabled?: boolean
  /** Why it is disabled, said beside it. */
  reason?: string
  /** The palette stays open as it runs (Find this elsewhere sets the palette's rows). */
  keepOpen?: boolean
  run: () => void
}

/** The actions as Nuxt UI menu items, grouped as given. */
export function toMenuItems(groups: readonly (readonly Action[])[]): DropdownMenuItem[][] {
  return groups.map((g) =>
    g.map((a) => {
      const item: DropdownMenuItem = { label: a.label, onSelect: a.run }
      if (a.icon) item.icon = a.icon
      if (a.kbds) item.kbds = a.kbds
      if (a.disabled !== undefined) item.disabled = a.disabled
      if (a.reason) item.description = a.reason
      if (a.color) item.color = a.color
      return item
    }),
  )
}

/**
 * What a row of the sidebar offers without opening it (design 3c): the same
 * list behind More, the right-click menu, a long press on a phone, and the
 * keys. A session: Open, Open the run (a member), Share…, Show in the Yard,
 * Rename… (a server session, #318), Clone… and Clone with options… (#434), Stop…; a run's header: Open run, Share
 * run, Stop run…; a link shared with you: Open, Forget.
 */
export interface RowActionTarget {
  kind: 'session' | 'run' | 'shared'
  name: string
  /** Running or starting: it can be stopped, and shared. */
  live: boolean
  /** A session that is a run's member: its run can be opened. */
  inRun?: boolean
  /** A server session, running or ended: it can be renamed here (a hosted one's host names it). */
  renamable?: boolean
  /** A hosted session, on this machine: Conductor cannot start one there, so it is not cloned (#434). */
  hosted?: boolean
  machine?: string
  /** A Yardmaster attempt (its run's task set): Clone… is not offered, Clone with options… is, with a warning (#434). */
  attempt?: boolean
  /** The session's, run's or entry's id, named on the descriptors. */
  id?: string
  /** A session pinned to the top of the sidebar: its menu offers Unpin, else Pin to top (where the menu takes them). */
  pinned?: boolean
}

/** A session's row as the menus read it: the sidebar's row, its sheet and the palette's row alike. */
export function sessionTarget(s: SessionInfo, live: boolean): RowActionTarget {
  return { kind: 'session', name: s.name, live, inRun: !!s.crew, renamable: s.kind === 'server', hosted: s.kind === 'hosted', machine: s.hostName, attempt: !!s.crew?.task, id: s.id }
}

export interface RowActionHandlers {
  open: () => void
  openRun?: () => void
  share?: () => void
  yard?: () => void
  rename?: () => void
  clone?: () => void
  cloneWithOptions?: () => void
  stop?: () => void
  forget?: () => void
  /** Pin to top and Unpin: offered only where given (the sidebar's row). */
  pin?: () => void
  unpin?: () => void
}

const none = () => {}

export function rowActions(t: RowActionTarget, on: RowActionHandlers): Action[][] {
  const kind = t.kind
  const target = t.id
  const a = (id: string, label: string, run: (() => void) | undefined, rest: Partial<Action> = {}): Action => ({ id, label, kind, target, run: run ?? none, ...rest })
  if (kind === 'shared') {
    return [[a('open', 'Open', on.open, { icon: 'i-lucide-external-link', kbds: ['enter'] })], [a('forget', 'Forget', on.forget, { icon: 'i-lucide-x' })]]
  }
  if (kind === 'run') {
    return [
      [a('open', 'Open run', on.open, { icon: 'i-lucide-play', kbds: ['enter'] })],
      [a('share', 'Share run', on.share, { icon: 'i-lucide-share-2', kbds: ['S'], disabled: !t.live })],
      [a('stop', 'Stop run…', on.stop, { icon: 'i-lucide-square', kbds: ['X'], color: 'error', disabled: !t.live, ask: stopQuestion(t) })],
    ]
  }
  const first = [a('open', 'Open', on.open, { icon: 'i-lucide-terminal', kbds: ['enter'] })]
  if (t.inRun) first.push(a('open-run', 'Open the run', on.openRun, { icon: 'i-lucide-play', kbds: ['R'] }))
  return [
    first,
    [
      a('share', 'Share…', on.share, { icon: 'i-lucide-share-2', kbds: ['S'], disabled: !t.live }),
      a('yard', 'Show in the Yard', on.yard, { icon: 'i-lucide-layout-grid' }),
      ...(t.pinned && on.unpin ? [a('unpin', 'Unpin', on.unpin, { icon: 'i-lucide-pin-off' })] : []),
      ...(!t.pinned && on.pin ? [a('pin', 'Pin to top', on.pin, { icon: 'i-lucide-pin' })] : []),
    ],
    ...(t.renamable ? [[a('rename', 'Rename…', on.rename, { icon: 'i-lucide-pencil' })]] : []),
    cloneGroup(t, on, a),
    [a('stop', 'Stop…', on.stop, { icon: 'i-lucide-square', kbds: ['X'], color: 'error', disabled: !t.live, ask: stopQuestion(t) })],
  ]
}

/** Clone… and Clone with options… (#434): a hosted session's both disabled, an attempt's Clone… disabled, each with its reason. */
function cloneGroup(t: RowActionTarget, on: RowActionHandlers, a: (id: string, label: string, run: (() => void) | undefined, rest?: Partial<Action>) => Action): Action[] {
  const hosted = t.hosted ? { disabled: true, reason: hostedReason(t.machine) } : {}
  const quick = t.attempt && !t.hosted ? { disabled: true, reason: ATTEMPT_REASON } : hosted
  return [a('clone', 'Clone…', on.clone, { icon: 'i-lucide-copy', ...quick }), a('clone-options', 'Clone with options…', on.cloneWithOptions, { icon: 'i-lucide-copy-plus', ...hosted })]
}

/** What stopping a run does, said before it is done: in the question Stop asks, and as the tooltip of a Stop that does not ask (#1270). */
export const RUN_STOP_WORDS = "Every member's terminal closes. The worktrees and their branches stay, and the run can be resumed as a new run."

/** The question a row asks before it stops something, in the row itself, with the sidebar row's own buttons (Cancel, Stop). */
export function stopQuestion(t: Pick<RowActionTarget, 'kind' | 'name'>): Ask {
  if (t.kind === 'run') return { title: `Stop ${t.name}?`, detail: RUN_STOP_WORDS, confirm: 'Stop', keep: 'Cancel' }
  return { title: `Stop ${t.name}?`, detail: 'Its terminal closes. Resume brings the conversation back from Exited.', confirm: 'Stop', keep: 'Cancel' }
}

/** The run page's Stop run…: the run header's own dialog's buttons (Cancel, Stop the run). */
export function stopRunPageQuestion(name: string): Ask {
  return { ...stopQuestion({ kind: 'run', name }), confirm: 'Stop the run' }
}

/** Stop every finished session: the sessions named, each stopped. */
export function stopFinishedQuestion(names: readonly string[]): Ask {
  return { title: `Stop ${names.length} finished ${names.length === 1 ? 'session' : 'sessions'}?`, detail: names.join(', '), confirm: 'Stop them', keep: 'Cancel' }
}

/** What a server's restart stops: its `n` running agents (every running or starting session of this machine, a shell's too). */
function agentsStop(n: number): string {
  return n ? `${n} running ${n === 1 ? 'agent stops' : 'agents stop'}.` : 'No agent is running.'
}

/** Restart server (the desktop app's), asked while agents run: Settings' row in The app asks the same, with its own Restart server (UX3 R57). */
export function restartQuestion(n: number): Ask {
  return { title: 'Restart the server?', detail: agentsStop(n), confirm: 'Restart server', keep: 'Keep it running' }
}

/** Settings' Save when what changed takes a restart and agents run: the save bar asks the same, with its own Save and restart (UX3 R56). */
export function saveRestartQuestion(n: number): Ask {
  return { title: 'Restart the server now?', detail: agentsStop(n), confirm: 'Save and restart', keep: 'Keep editing' }
}

/** A session's link revoked: the Share dialog's own button says Revoke. */
export function revokeQuestion(label: string | undefined): Ask {
  return { title: `Revoke ${label || 'the link'}?`, detail: 'Viewers using it are disconnected.', confirm: 'Revoke', keep: 'Cancel' }
}

/** A session found in History resumed: its record's page asks with Keep it and Resume. */
export function resumeQuestion(title: string): Ask {
  return { title: `Resume ${title}?`, detail: "A new session takes up its agent's own conversation.", confirm: 'Resume', keep: 'Keep it' }
}

/** What the account menu beside the sidebar's name offers (design 3b): your name, the shortcuts, the theme, the workbench token. */
export interface AccountHandlers {
  name: () => void
  shortcuts: () => void
  theme: () => void
  token: () => void
  forget: () => void
  /** Open on your phone: offered only where it is given (the sidebar's menu; the phone's More is on the phone already). */
  phone?: () => void
}

export function accountActions(hasToken: boolean, on: AccountHandlers): Action[][] {
  const a = (id: string, label: string, run: () => void, rest: Partial<Action> = {}): Action => ({ id, label, kind: 'account', run, ...rest })
  const token = [a('token', hasToken ? 'Workbench token…' : 'Set workbench token…', on.token, { icon: hasToken ? 'i-lucide-key-round' : 'i-lucide-lock' })]
  if (hasToken) token.push(a('forget-token', 'Forget token', on.forget, { icon: 'i-lucide-log-out', color: 'error' }))
  const tools = [a('shortcuts', 'Keyboard shortcuts', on.shortcuts, { icon: 'i-lucide-keyboard', kbds: ['?'] }), a('theme', 'Toggle theme', on.theme, { icon: 'i-lucide-sun-moon' })]
  if (on.phone) tools.push(a('phone', 'Open on your phone', on.phone, { icon: 'i-lucide-smartphone' }))
  return [[a('name', 'Your name…', on.name, { icon: 'i-lucide-user-round' })], tools, token]
}
