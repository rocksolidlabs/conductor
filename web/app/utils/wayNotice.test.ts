import { describe, expect, it } from 'vitest'
import { noticeAfterWay } from './wayNotice'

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
