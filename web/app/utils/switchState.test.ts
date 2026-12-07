import { describe, expect, it } from 'vitest'
import { AFTER_FIRST_REPLY, AFTER_NEXT_REPLY, ENDS_CHAT_WORK, ENDS_TERMINAL_WORK, MEMBER_CHAT, MEMBER_IN_TERMINAL, MEMBER_TERMINAL, MOVES_TO_CHAT, MOVES_TO_TERMINAL, MOVING, MOVING_TO_CHAT, MOVING_TO_TERMINAL, NOT_QUALIFIED, firstReplyOf, movesOnceReady, opensLineShown, pressFor, refusalStands, sidePress, switchState, wayLineOf, type Refusal, type SwitchFacts } from './switchState'

const at = (f: Partial<SwitchFacts>): SwitchFacts => ({
  hasProtocol: true, way: 'terminal', noted: '', why: '', canMove: true, firstReply: true, qualified: true, inTurn: false, moving: false, ...f,
})

describe('switchState: which sentence the switch shows', () => {
  it('shows no switch for an agent with no protocol', () => {
    expect(switchState(at({ hasProtocol: false })).shown).toBe(false)
  })
  it('before the first reply: Chat is not dimmed and may be pressed (the route answers: a fresh move, a refusal, or the move noted)', () => {
    const s = switchState(at({ firstReply: false }))
    expect(s).toMatchObject({ shown: true, selected: 'terminal', pressable: true, held: '' })
    expect(pressFor(s, 'protocol')).toBe('protocol')
    expect(sidePress(s, 'protocol')).toEqual({ move: 'protocol' })
    // During its first turn too, with nothing said until a press.
    expect(switchState(at({ firstReply: false, inTurn: true }))).toMatchObject({ pressable: true, line: '', held: '' })
    // A move to Chat noted at the launch says it moves, and Terminal may be pressed to take it back: nothing held.
    expect(switchState(at({ firstReply: false, noted: 'protocol' }))).toMatchObject({ pressable: true, held: '' })
    // The old refusal's words are said in no state.
    for (const f of [{ firstReply: false }, { firstReply: false, inTurn: true }, { firstReply: false, way: 'protocol' as const }]) {
      const st = switchState(at(f))
      expect([st.line, st.held, st.restTip].join(' ')).not.toContain("Chat opens after the agent's first reply.")
    }
  })
  it('an unqualified version stays in its terminal', () => {
    expect(switchState(at({ qualified: false })).line).toBe(NOT_QUALIFIED)
    expect(switchState(at({ qualified: false })).pressable).toBe(false)
  })
  it('during a turn: the other side may be pressed, and nothing is said until it is (the noted move says it)', () => {
    expect(switchState(at({ inTurn: true }))).toMatchObject({ pressable: true, line: '' })
    expect(switchState(at({ way: 'protocol', inTurn: true })).line).toBe('')
    expect(switchState(at({ way: 'protocol', inTurn: true, noted: 'terminal' })).line).toBe(MOVES_TO_TERMINAL)
    expect(MOVES_TO_CHAT).toBe('Moves to Chat when this turn ends.')
  })
  it('noted: the way message sentence, else the move words', () => {
    expect(switchState(at({ inTurn: true, noted: 'protocol' }))).toMatchObject({ noted: 'protocol', line: MOVES_TO_CHAT })
    // A move to Chat noted while no turn shows waits for the next reply; before the first reply, for that one.
    expect(AFTER_NEXT_REPLY).toBe("Moves to Chat after the agent's next reply.")
    expect(switchState(at({ noted: 'protocol' }))).toMatchObject({ noted: 'protocol', line: AFTER_NEXT_REPLY })
    expect(switchState(at({ noted: 'protocol', firstReply: false })).line).toBe(AFTER_FIRST_REPLY)
    expect(switchState(at({ noted: 'protocol', why: AFTER_NEXT_REPLY, inTurn: true })).line).toBe(AFTER_NEXT_REPLY)
    expect(switchState(at({ way: 'protocol', noted: 'terminal' })).line).toBe(MOVES_TO_TERMINAL)
    expect(switchState(at({ way: 'protocol', noted: 'terminal', why: 'Background work is still running.' })).line).toBe('Background work is still running.')
  })
  it('refused: the route words, over the rest', () => {
    expect(switchState(at({ refused: 'Crew members stay in their terminals.', inTurn: true })).line).toBe('Crew members stay in their terminals.')
  })
  it('back the way it came: the start failure sentence', () => {
    expect(switchState(at({ why: 'Claude Code did not start a chat.' })).line).toBe('Claude Code did not start a chat.')
  })
  it('moving: nothing pressable, and the line says where the session goes, never that something was refused', () => {
    expect(MOVING_TO_CHAT).toBe('Moving to Chat\u2026')
    expect(MOVING_TO_TERMINAL).toBe('Moving to the terminal\u2026')
    // The direction the move began with, whichever way the session runs meanwhile.
    expect(switchState(at({ moving: true, movingTo: 'protocol' }))).toMatchObject({ pressable: false, line: MOVING_TO_CHAT })
    expect(switchState(at({ moving: true, way: 'protocol', movingTo: 'protocol' })).line).toBe(MOVING_TO_CHAT)
    expect(switchState(at({ way: 'protocol', moving: true, movingTo: 'terminal' }))).toMatchObject({ pressable: false, line: MOVING_TO_TERMINAL })
    expect(switchState(at({ moving: true, movingTo: 'terminal' })).line).toBe(MOVING_TO_TERMINAL)
    // None told (a window welcomed during the move): no direction said.
    expect(MOVING).toBe('Moving\u2026')
    expect(switchState(at({ moving: true })).line).toBe(MOVING)
    expect(switchState(at({ way: 'protocol', moving: true, movingTo: '' })).line).toBe(MOVING)
    // Over a refusal the page holds, and over a noted move's sentence.
    expect(switchState(at({ moving: true, movingTo: 'protocol', refused: 'The session is moving; try again in a moment.' })).line).toBe(MOVING_TO_CHAT)
    expect(switchState(at({ moving: true, movingTo: 'protocol', why: MOVES_TO_CHAT })).line).toBe(MOVING_TO_CHAT)
  })
  it("a link's viewer: a label of the way, no action, no line", () => {
    expect(switchState(at({ canMove: false, way: 'protocol', noted: 'terminal' }))).toMatchObject({ shown: true, selected: 'protocol', pressable: false, line: '', noted: '' })
  })
  it("a crew's member (UX3 R13): both sides shown, its way selected, the other held with why, no line, no press", () => {
    for (const f of [{}, { firstReply: false }, { inTurn: true }, { noted: 'protocol' as const }, { why: 'Claude Code did not start a chat.' }]) {
      const s = switchState(at({ member: true, ...f }))
      expect(s).toMatchObject({ shown: true, selected: 'terminal', pressable: false, line: '', noted: '', held: MEMBER_TERMINAL })
      expect(pressFor(s, 'protocol')).toBeNull()
      expect(pressFor(s, 'terminal')).toBeNull()
    }
    expect(MEMBER_TERMINAL).toBe("This crew's members run in their terminals.")
    // An ended member is a label of its way, as any ended session; one of an agent with no protocol has no switch.
    expect(switchState(at({ member: true, canMove: false }))).toMatchObject({ shown: true, pressable: false, held: '' })
    expect(switchState(at({ member: true, hasProtocol: false })).shown).toBe(false)
    // Any other session holds nothing.
    expect(switchState(at({})).held).toBe('')
  })
  it("a member of a crew whose members run as Chat (UX3 R13b): Chat selected, Terminal held with the crew's way, no line, no press", () => {
    for (const f of [{}, { inTurn: true }, { noted: 'terminal' as const }, { why: 'Runs as a chat for its run.' }, { refused: 'No.' }]) {
      const s = switchState(at({ member: true, way: 'protocol', firstReply: true, ...f }))
      expect(s).toMatchObject({ shown: true, selected: 'protocol', pressable: false, line: '', noted: '', held: MEMBER_CHAT })
      expect(pressFor(s, 'terminal')).toBeNull()
      expect(pressFor(s, 'protocol')).toBeNull()
    }
    expect(MEMBER_CHAT).toBe("This crew's members run as Chat.")
    // Ended, it is a label of its way.
    expect(switchState(at({ member: true, way: 'protocol', canMove: false }))).toMatchObject({ shown: true, selected: 'protocol', pressable: false, held: '' })
  })
  it("a member of a crew whose members run as Chat, in its terminal: Terminal selected, Chat held with the member's own way, no line, no press", () => {
    for (const f of [{}, { firstReply: false }, { inTurn: true }, { why: 'Claude Code did not start a chat.' }]) {
      const s = switchState(at({ member: true, memberChat: true, ...f }))
      expect(s).toMatchObject({ shown: true, selected: 'terminal', pressable: false, line: '', noted: '', held: MEMBER_IN_TERMINAL })
      expect(pressFor(s, 'protocol')).toBeNull()
    }
    expect(MEMBER_IN_TERMINAL).toBe('This member runs in its terminal.')
    // In its chat it says its crew's way, as any Chat crew's member; a Terminal crew's member says its crew's.
    expect(switchState(at({ member: true, memberChat: true, way: 'protocol' })).held).toBe(MEMBER_CHAT)
    expect(switchState(at({ member: true, memberChat: false })).held).toBe(MEMBER_TERMINAL)
  })
  it('at rest after a turn, to Chat: pressable, and the line says what the move ends', () => {
    expect(switchState(at({}))).toMatchObject({ pressable: true, line: ENDS_TERMINAL_WORK })
    expect(switchState(at({ way: 'protocol' }))).toMatchObject({ pressable: true, line: '' })
  })
  it('a chat at rest: what a move to the terminal ends is the Terminal side\'s tooltip alone, never a line; none during a turn', () => {
    expect(ENDS_CHAT_WORK).toBe('Moving to the terminal stops what the agent left running in Chat.')
    expect(switchState(at({ way: 'protocol' }))).toMatchObject({ line: '', restTip: ENDS_CHAT_WORK })
    expect(switchState(at({ way: 'protocol', inTurn: true })).restTip).toBe('')
    expect(switchState(at({ way: 'protocol', moving: true })).restTip).toBe('')
    expect(switchState(at({}))).toMatchObject({ line: ENDS_TERMINAL_WORK, restTip: '' })
  })
})

describe('pressFor: what a press of each side sends', () => {
  it('the other side moves; the selected side sends nothing while nothing is noted', () => {
    const s = switchState(at({}))
    expect(pressFor(s, 'protocol')).toBe('protocol')
    expect(pressFor(s, 'terminal')).toBeNull()
  })
  it('the selected side takes a noted move back', () => {
    const s = switchState(at({ inTurn: true, noted: 'protocol' }))
    expect(pressFor(s, 'terminal')).toBe('terminal')
    expect(pressFor(switchState(at({ way: 'protocol', noted: 'terminal' })), 'protocol')).toBe('protocol')
  })
  it('nothing while moving, or for a link viewer; before the first reply Chat is sent', () => {
    expect(pressFor(switchState(at({ moving: true, noted: 'protocol' })), 'terminal')).toBeNull()
    expect(pressFor(switchState(at({ firstReply: false })), 'protocol')).toBe('protocol')
    expect(pressFor(switchState(at({ canMove: false })), 'protocol')).toBeNull()
  })
})

describe('firstReplyOf: the offer is the route\'s own fact', () => {
  it('a first line entered (the conversation resumable) is not the first reply ended; Chat may be pressed all the same', () => {
    const entered = { agentSession: { resumable: true } }
    expect(firstReplyOf(entered, 'terminal')).toBe(false)
    expect(switchState(at({ firstReply: firstReplyOf(entered, 'terminal'), inTurn: true }))).toMatchObject({ pressable: true, line: '', held: '' })
  })
  it('the first turn ended: Chat offered at rest, the sentence gone', () => {
    const ended = { firstTurn: true, agentSession: { resumable: true } }
    expect(firstReplyOf(ended, 'terminal')).toBe(true)
    expect(switchState(at({ firstReply: firstReplyOf(ended, 'terminal') }))).toMatchObject({ pressable: true, line: ENDS_TERMINAL_WORK, held: '' })
  })
  it('an older server sends no firstTurn: a press is sent, and its route answers it', () => {
    expect(firstReplyOf({}, 'terminal')).toBe(false)
    expect(firstReplyOf(undefined, 'terminal')).toBe(false)
    expect(switchState(at({ firstReply: firstReplyOf({}, 'terminal') }))).toMatchObject({ shown: true, pressable: true, held: '' })
  })
  it('a chat is past its first reply', () => {
    expect(firstReplyOf({}, 'protocol')).toBe(true)
  })
})

describe('refusalStands: a refusal says what is true now', () => {
  const basis = { way: 'terminal' as const, firstReply: false, resumable: true }
  const first: Refusal = { words: "Its terminal does not show the agent's prompt.", basis }
  it('stands while what it was judged on stands', () => {
    expect(refusalStands(first, { ...basis })).toBe(true)
    expect(refusalStands(null, basis)).toBe(false)
  })
  it('the first reply ended: the refusal goes, and the line with it', () => {
    expect(refusalStands(first, { ...basis, firstReply: true })).toBe(false)
    expect(switchState(at({ firstReply: true, refused: refusalStands(first, { ...basis, firstReply: true }) ? first.words : undefined })).line).toBe(ENDS_TERMINAL_WORK)
  })
  it('the conversation became known, or the way changed: it goes', () => {
    const unknown: Refusal = { words: 'This agent cannot move its conversation yet.', basis: { ...basis, firstReply: true, resumable: false } }
    expect(refusalStands(unknown, { ...unknown.basis, resumable: true })).toBe(false)
    expect(refusalStands(first, { ...basis, way: 'protocol' })).toBe(false)
  })
  it('one true for the session\'s life stays while nothing it was judged on changes', () => {
    const folder: Refusal = { words: 'Sessions launched with an added folder stay in their terminal.', basis: { ...basis, firstReply: true } }
    expect(refusalStands(folder, { ...basis, firstReply: true })).toBe(true)
  })
})

describe("sidePress: what a press of a side does, the switch's and a chat's Open the terminal alike", () => {
  it('moves a chat to its terminal where the switch lets that side be pressed, at rest and during a turn', () => {
    expect(sidePress(switchState(at({ way: 'protocol' })), 'terminal')).toEqual({ move: 'terminal' })
    expect(sidePress(switchState(at({ way: 'protocol', inTurn: true })), 'terminal')).toEqual({ move: 'terminal' })
    // The selected side does nothing, unless a noted move is taken back.
    expect(sidePress(switchState(at({ way: 'protocol' })), 'protocol')).toBeNull()
  })
  it("says why a held side cannot be taken (a crew's member runs as its crew runs it), and does nothing while a move is under way", () => {
    expect(sidePress(switchState(at({ way: 'protocol', member: true, memberChat: true })), 'terminal')).toEqual({ held: switchState(at({ way: 'protocol', member: true, memberChat: true })).held })
    expect(sidePress(switchState(at({ way: 'protocol', moving: true, movingTo: 'protocol' })), 'terminal')).toBeNull()
  })
})

describe('switchState: a session that opens in Chat', () => {
  const opening = (f: Partial<SwitchFacts> = {}) => at({ firstReply: false, opens: true, agent: 'Claude Code', ...f })
  it('the chat drawn starting: Chat selected, no line, Terminal may be pressed (it ends the opening)', () => {
    const s = switchState(opening({ starting: true }))
    expect(s).toMatchObject({ shown: true, selected: 'protocol', pressable: true, line: '', held: '', noted: '' })
    expect(pressFor(s, 'terminal')).toBe('terminal')
    expect(pressFor(s, 'protocol')).toBeNull()
    // A link's viewer sees Chat too, with no action.
    expect(switchState(opening({ starting: true, canMove: false }))).toMatchObject({ selected: 'protocol', pressable: false, line: '' })
    // Its own move under way, the chat's way told already: nothing to press, and no line (the move's own line is not drawn).
    expect(switchState(opening({ starting: true, moving: true }))).toMatchObject({ pressable: false, line: '' })
    expect(switchState(at({ starting: true, way: 'protocol', moving: true, movingTo: 'protocol' }))).toMatchObject({ selected: 'protocol', pressable: false, line: '' })
  })
  it('its terminal shown: Terminal selected, and the line says the move to come over every other', () => {
    const line = movesOnceReady('Claude Code')
    expect(line).toBe('Moves to Chat once Claude Code is ready.')
    for (const f of [{}, { refused: "Its terminal does not show the agent's prompt." }, { why: 'Claude Code did not start a chat.' }, { inTurn: true }, { moving: true, movingTo: 'protocol' as const }]) {
      const s = switchState(opening({ opensShown: true, ...f }))
      expect(s).toMatchObject({ selected: 'terminal', line, held: '', noted: '' })
    }
    // Chat may be pressed; the route answers it (nothing, while the session still opens).
    expect(pressFor(switchState(opening({ opensShown: true })), 'protocol')).toBe('protocol')
    // Terminal, selected, is sent all the same: it ends the opening, and the session stays in its terminal.
    const shown = switchState(opening({ opensShown: true }))
    expect(pressFor(shown, 'terminal')).toBe('terminal')
    expect(sidePress(shown, 'terminal')).toEqual({ move: 'terminal' })
    // Not while its move runs, and not for a link's viewer.
    expect(pressFor(switchState(opening({ opensShown: true, moving: true })), 'terminal')).toBeNull()
    expect(pressFor(switchState(opening({ opensShown: true, canMove: false })), 'terminal')).toBeNull()
    // A terminal that does not open in Chat sends nothing for its selected side.
    expect(pressFor(switchState(at({})), 'terminal')).toBeNull()
  })
  it('the opening over (the way message without opens): the switch as on any terminal, the noted move said', () => {
    expect(switchState(at({ firstReply: false, noted: 'protocol' })).line).toBe(AFTER_FIRST_REPLY)
    expect(switchState(at({ way: 'protocol' })).selected).toBe('protocol')
  })
})

describe('wayLineOf: the line above the pane', () => {
  it('the move to come stands over a press held a moment and over a refusal', () => {
    const f = at({ firstReply: false, opens: true, opensShown: true, agent: 'Claude Code', refused: "Its terminal does not show the agent's prompt." })
    expect(wayLineOf(f, switchState(f), "This crew's members run in their terminals.")).toBe('Moves to Chat once Claude Code is ready.')
  })
  it('otherwise a press held a moment, else the switch\'s line, the at-rest line never drawn', () => {
    const f = at({ refused: 'No.' })
    expect(wayLineOf(f, switchState(f), 'Held.')).toBe('Held.')
    expect(wayLineOf(f, switchState(f), '')).toBe('No.')
    expect(wayLineOf(at({}), switchState(at({})), '')).toBe('')
    // The chat drawn starting draws no line.
    const starting = at({ starting: true, opens: true, firstReply: false })
    expect(wayLineOf(starting, switchState(starting), '')).toBe('')
  })
  it('opensLineShown: true exactly while the line says the move to come, the task drawn under it', () => {
    const shown = at({ firstReply: false, opens: true, opensShown: true, agent: 'Claude Code' })
    expect(opensLineShown(shown, switchState(shown))).toBe(true)
    // Its move to the chat under way: still the terminal, the line and the task with it.
    const moving = { ...shown, moving: true, movingTo: 'protocol' as const }
    expect(opensLineShown(moving, switchState(moving))).toBe(true)
    for (const f of [
      { ...shown, starting: true },
      { ...shown, opensShown: false },
      { ...shown, opens: false },
      { ...shown, way: 'protocol' as const },
    ]) expect(opensLineShown(f, switchState(f))).toBe(false)
  })
})
