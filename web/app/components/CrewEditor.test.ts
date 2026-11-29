import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import type { CrewInput } from '../composables/useSessions'
import { MEMBERS_RUN_AS, membersRunAs, membersRunAsLine, toCrewInput, withMembersRunAs } from '../utils/crews'

// The crew editor's "Members run as: Terminal | Chat" (docs/plans/chat-or-terminal.md, design 14). The app's vitest runs in node with no
// component mounted, so the choice is tested through the functions the editor draws it from, and the editor's source is checked for the
// field it draws.

const crew: CrewInput = { name: 'API sweep', goal: '', cwd: '/work', where: 'server', isolation: 'worktree', openAfterLaunch: false, members: [] }

describe('the crew editor', () => {
  it('membersRunAs: Terminal by default, Chat for a crew whose way is chat, the choice saved as the server reads it', () => {
    expect(MEMBERS_RUN_AS.label).toBe('Members run as')
    expect(MEMBERS_RUN_AS.items.map((i) => i.label)).toEqual(['Terminal', 'Chat'])
    expect(membersRunAs(crew)).toBe('terminal')
    const chat = withMembersRunAs(crew, 'chat')
    expect(membersRunAs(chat)).toBe('chat')
    expect(toCrewInput(chat).way).toBe('chat')
    // Back to Terminal, the crew names no way, as every crew saved before the choice: its body is the one it was.
    const back = withMembersRunAs(chat, 'terminal')
    expect('way' in back).toBe(false)
    expect(toCrewInput(back)).toEqual(toCrewInput(crew))
    expect('way' in toCrewInput(crew)).toBe(false)
  })

  it('draws the choice with no line under it', () => {
    const src = readFileSync(new URL('./CrewEditor.vue', import.meta.url), 'utf8')
    expect(src).toContain('<UFormField :label="MEMBERS_RUN_AS.label" name="way">')
    expect(src).toContain('data-crew-way')
    expect('chatLine' in MEMBERS_RUN_AS).toBe(false)
  })

  it("the launch sheet says a Chat crew's members run as Chat, and nothing for a Terminal crew; Dispatch's launch shows nothing of the way", () => {
    expect(membersRunAsLine('chat')).toBe('Members run as: Chat')
    expect(membersRunAsLine(undefined)).toBe('')
    expect(membersRunAsLine('terminal')).toBe('')
    const sheet = readFileSync(new URL('./CrewLaunchSheet.vue', import.meta.url), 'utf8')
    expect(sheet).toContain('v-if="membersRunAsLine(crew.way)"')
    const dispatch = readFileSync(new URL('./DispatchLaunch.vue', import.meta.url), 'utf8')
    expect(dispatch).not.toContain('membersRunAsLine(')
    expect(dispatch).not.toContain('data-launch-way')
    for (const src of [sheet, dispatch]) expect(src).not.toContain('withMembersRunAs')
  })
})
