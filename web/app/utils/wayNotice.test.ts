import { describe, expect, it } from 'vitest'
import { noticeAfterMove, noticeAfterWay } from './wayNotice'

describe('a notice told for one way', () => {
  it('goes as the session moves to the other, and stays while it runs the way it was told for', () => {
    const chat = { text: 'This session is a chat: it has no terminal.', way: 'terminal' as const }
    // Told as the session ran its terminal (a size sent as it moved): gone once it is a chat, and once it is back too.
    expect(noticeAfterWay(chat, 'protocol')).toBeNull()
    expect(noticeAfterWay({ text: 'This link is view-only', way: 'protocol' }, 'terminal')).toBeNull()
    expect(noticeAfterWay(chat, 'terminal')).toBe(chat)
    expect(noticeAfterWay(null, 'terminal')).toBeNull()
  })
})

describe("a notice the move's own refusal told", () => {
  it('goes as the move ends, and every other notice stays', () => {
    const moving = { text: 'The session is moving; try again in a moment.', way: 'terminal' as const, move: true }
    const other = { text: 'This link is view-only', way: 'terminal' as const }
    expect(noticeAfterMove(moving)).toBeNull()
    expect(noticeAfterMove(other)).toBe(other)
    expect(noticeAfterMove(null)).toBeNull()
  })
})
