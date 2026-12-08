import type { SessionWay } from './protocol'

// The header's switch, Chat | Terminal (docs/plans/chat-or-terminal.md, designs 9, 11 and 13): which side is selected, whether it
// may be pressed, and the one line it shows. Its words are the plan's, exactly. The page mounts it in row 7; this is its state.

export const NOT_QUALIFIED = 'This version of Claude Code can only run in its terminal.'
export const MOVES_TO_CHAT = 'Moves to Chat when this turn ends.'
export const MOVES_TO_TERMINAL = 'Moves to the terminal when this turn ends.'
/** A move to Chat noted at the launch (the Launch agent dialog's Run as Chat, issue 1174), before the agent's first reply has ended. */
export const AFTER_FIRST_REPLY = "Moves to Chat after the agent's first reply."
/** A move to Chat noted on a terminal that shows no turn under way and no turn's end reported: made at the next reply's end. */
export const AFTER_NEXT_REPLY = "Moves to Chat after the agent's next reply."
/** The line while a move runs, whoever or whatever began it (a press, a launch as a chat, a move made at a turn's end). */
export const MOVING_TO_CHAT = 'Moving to Chat…'
export const MOVING_TO_TERMINAL = 'Moving to the terminal…'
/** The line of a window welcomed while a move runs, told no direction (`movingTo` empty). */
export const MOVING = 'Moving…'
/** A move to Chat at rest ends what the agent left running in its terminal (the move's notice says it was ended). */
export const ENDS_TERMINAL_WORK = 'Moving to Chat stops what the agent left running in its terminal.'
/** A move to the terminal at rest ends the chat's process and what the agent left running in it: the Terminal side's tooltip. */
export const ENDS_CHAT_WORK = 'Moving to the terminal stops what the agent left running in Chat.'
/** The line above the pane while a session that opens in Chat shows its terminal, its agent's own program asking first. */
export function movesOnceReady(agent: string): string {
  return `Moves to Chat once ${agent || 'the agent'} is ready.`
}
/** A member of a crew whose members run in their terminals (UX3 R13): its Chat side is drawn dimmed, and says this on hover, on focus and at a press. */
export const MEMBER_TERMINAL = "This crew's members run in their terminals."
/** A member of a crew whose members run as Chat, in its chat (UX3 R13b): its Terminal side is drawn dimmed, and says this. */
export const MEMBER_CHAT = "This crew's members run as Chat."
/** A member of a crew whose members run as Chat that runs in its terminal (kept there, or gone back): its Chat side says this. */
export const MEMBER_IN_TERMINAL = 'This member runs in its terminal.'

/** What the switch is drawn from: the session's way and its noted move (the welcome, the `way` message), and the page's facts. */
export interface SwitchFacts {
  /** The session's agent has a protocol (AgentInfo.protocol): with none, no switch. */
  hasProtocol: boolean
  way: SessionWay
  noted: SessionWay | ''
  /** The `way` message's sentence: why a noted move waits, or why the session is back the way it came from. */
  why: string
  /** This viewer may move the session (the operator's own connection); a link's viewer sees a label of the way. */
  canMove: boolean
  /**
   * The agent's first reply has ended: the session's `firstTurn`, the one fact the move's route judges a move to Chat by (absent from
   * an older server: no move offered), or a chat already.
   */
  firstReply: boolean
  /** The probed version of the agent may run its chat. */
  qualified: boolean
  /** A turn runs now. */
  inTurn: boolean
  /** A move under way. */
  moving: boolean
  /** The way the move under way goes to (the connection's `movingTo`); '' or absent: not told (a window welcomed during the move). */
  movingTo?: SessionWay | ''
  /** The route's refusal of the last press (move_refused's words), while what it was judged on stands (`refusalStands`). */
  refused?: string
  /** The session is a crew's member: it runs the way its crew runs it, and its other side cannot be taken. */
  member?: boolean
  /** The member's run runs its members as chats (its crew reference's `way`), whichever way the member itself runs now. */
  memberChat?: boolean
  /**
   * The session opens in Chat: its chat is drawn starting (TerminalView's `starting`, through the move to the chat that began from
   * there), or its terminal is shown meanwhile (the connection's `opens` and `opensShown`). Chat is selected while the chat is drawn
   * starting, with no line; Terminal while the terminal is shown, its line saying the move to come (`agent`, the agent's name).
   */
  starting?: boolean
  opens?: boolean
  opensShown?: boolean
  agent?: string
}

export interface SwitchState {
  shown: boolean
  /** The side the session runs, selected. */
  selected: SessionWay
  /** The other side may be pressed. */
  pressable: boolean
  /** The switch's one line, '' for none. */
  line: string
  /** The side a noted move goes to, '' for none. */
  noted: SessionWay | ''
  /**
   * Why the other side cannot be taken, '' for none: that side is drawn dimmed (aria-disabled, so that its tooltip still shows), its
   * tooltip says this, and a press of it shows it for a moment as the line, sending nothing.
   */
  held: string
  /** What a press of the other side at rest ends, said as that side's tooltip alone (never a line), '' for none. */
  restTip: string
  /**
   * A press of the selected side is sent too: a session that opens in Chat, its terminal shown, selects Terminal, and a press of it
   * ends the opening (the route's press of the way the session runs), so that it stays in its terminal.
   */
  withdraws?: boolean
}

/** The words of a move to `to` pressed during a turn. */
export function movesWhenTurnEnds(to: SessionWay): string {
  return to === 'protocol' ? MOVES_TO_CHAT : MOVES_TO_TERMINAL
}

/**
 * The words of a noted move to `to` that its `way` message gave no sentence for (a welcome carries `noted` alone): before the first
 * reply has ended, a move to Chat can only have been noted at the launch, and waits for that reply; a move to Chat while no turn
 * shows waits for the next reply; else it waits for the turn's end.
 */
export function notedWords(to: SessionWay, firstReply: boolean, inTurn: boolean): string {
  if (to === 'protocol' && !firstReply) return AFTER_FIRST_REPLY
  if (to === 'protocol' && !inTurn) return AFTER_NEXT_REPLY
  return movesWhenTurnEnds(to)
}

/** The switch's state from its facts. */
export function switchState(f: SwitchFacts): SwitchState {
  const off: SwitchState = { shown: false, selected: f.way, pressable: false, line: '', noted: '', held: '', restTip: '' }
  if (!f.hasProtocol) return off
  // Opening in Chat, the chat drawn starting: Chat is the side shown, for a link's viewer too.
  const s: SwitchState = { shown: true, selected: f.starting ? 'protocol' : f.way, pressable: f.canMove && !f.moving, line: '', noted: f.noted, held: '', restTip: '' }
  if (!f.canMove) return { ...s, noted: '' }
  // A crew's member: both sides drawn as on any agent, the other dimmed with why; no line stands, and no press is sent.
  if (f.member) return { ...s, pressable: false, noted: '', held: f.way !== 'terminal' ? MEMBER_CHAT : f.memberChat ? MEMBER_IN_TERMINAL : MEMBER_TERMINAL }
  // Opening in Chat: the chat drawn starting selects Chat, no line (Terminal ends the opening; nothing while its move runs); the
  // terminal shown selects Terminal, its line the move to come, over every other line.
  if (f.starting) return { ...s, noted: '' }
  if (f.opens && f.opensShown && f.way === 'terminal') return { ...s, noted: '', line: movesOnceReady(f.agent ?? ''), withdraws: s.pressable }
  const other: SessionWay = f.way === 'terminal' ? 'protocol' : 'terminal'
  if (f.moving) s.line = f.movingTo === 'terminal' ? MOVING_TO_TERMINAL : f.movingTo === 'protocol' ? MOVING_TO_CHAT : MOVING
  else if (f.refused) s.line = f.refused
  else if (f.noted) s.line = f.why || notedWords(f.noted, f.firstReply, f.inTurn)
  else if (f.why) s.line = f.why
  else if (other === 'protocol' && !f.qualified) s.line = NOT_QUALIFIED
  // During a turn nothing is said until a move is pressed (its `way` message says it is noted, with its sentence); at rest, what a
  // move to Chat ends.
  else if (other === 'protocol' && !f.inTurn) s.line = ENDS_TERMINAL_WORK
  // A chat at rest: what a move to the terminal ends, on the Terminal side alone.
  else if (other === 'terminal' && !f.inTurn) s.restTip = ENDS_CHAT_WORK
  if (other === 'protocol' && !f.qualified && !f.noted) s.pressable = false
  return s
}

/** The terminal of a session that opens in Chat is shown, the line above it saying the move to come (movesOnceReady). */
export function opensLineShown(f: SwitchFacts, s: SwitchState): boolean {
  return s.shown && !f.starting && !!f.opens && !!f.opensShown && f.way === 'terminal'
}

/**
 * The line above the pane: while the terminal of a session that opens in Chat is shown, the move to come, which no other words hide;
 * else the words of a press of a side that cannot be taken (`held`, shown a moment), else the switch's own line, the at-rest line
 * being the Chat side's tooltip alone.
 */
export function wayLineOf(f: SwitchFacts, s: SwitchState, held: string): string {
  if (opensLineShown(f, s)) return s.line
  return held || (s.shown && s.line !== ENDS_TERMINAL_WORK ? s.line : '')
}

/**
 * What a press of `side` sends (the way to move to), or null for none: the other side while it may be pressed; the selected side while
 * a move is noted, which takes the noted move back, or while a session opens in Chat with its terminal shown, which ends the opening
 * (the route's press of the way the session runs).
 */
export function pressFor(s: SwitchState, side: SessionWay): SessionWay | null {
  if (!s.shown || !s.pressable) return null
  if (side !== s.selected) return side
  return s.noted || s.withdraws ? side : null
}

/** What a press of a side does (the switch's, and a chat's Open the terminal): say why it is held, move the session, or nothing. */
export type SidePress = { held: string } | { move: SessionWay } | null

/** A press of `side`: the other side held says why; a side the switch lets be pressed moves the session; any other does nothing. */
export function sidePress(s: SwitchState, side: SessionWay): SidePress {
  if (side !== s.selected && s.held) return { held: s.held }
  const to = pressFor(s, side)
  return to ? { move: to } : null
}

/**
 * The switch's first-reply fact from a session as it is listed: its `firstTurn` (the route's own fact), or a chat already. Nothing
 * else stands for it: the conversation turns resumable as the first line is entered, before its reply has ended.
 */
export function firstReplyOf(s: { firstTurn?: boolean; agentSession?: { resumable?: boolean } } | null | undefined, way: SessionWay): boolean {
  return !!s?.firstTurn || way === 'protocol'
}

/** What a refusal of the move was judged on, of what the page knows: the way, the first reply's end, the conversation known. */
export interface RefusalBasis {
  way: SessionWay
  firstReply: boolean
  resumable: boolean
}

/** A refusal the route answered a press with, and what it was judged on. */
export interface Refusal {
  words: string
  basis: RefusalBasis
}

/**
 * Whether the refusal r still says what is true: while every fact it was judged on is as it was. The first reply ended, the
 * conversation known, the way changed: the line goes, and a press asks the route again. A refusal true for the session's life (an
 * added folder, a crew member's, a hosted session's) stands as long as they do.
 */
export function refusalStands(r: Refusal | null, now: RefusalBasis): boolean {
  if (!r) return false
  return r.basis.way === now.way && r.basis.firstReply === now.firstReply && r.basis.resumable === now.resumable
}
