import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import type { CrewInput } from '../composables/useSessions'
import { MEMBERS_RUN_AS, PLANNED_TERMINAL_LINE, membersRunAs, membersRunAsLine, toCrewInput, withMembersRunAs } from '../utils/crews'

// The crew editor's "Members run as: Terminal | Chat" (docs/plans/chat-or-terminal.md, design 14). The app's vitest runs in node with no
// component mounted, so the choice is tested through the functions the editor draws it from, and the editor's source is checked for the
// field it draws.

const crew: CrewInput = { name: 'API sweep', goal: '', cwd: '/work', where: 'server', isolation: 'worktree', openAfterLaunch: false, members: [] }

describe('the crew editor', () => {
  it('membersRunAs: Terminal by default, Chat for a crew whose way is chat, the choice saved as the server reads it', () => {
    expect(MEMBERS_RUN_AS.label).toBe('Members run as')
    expect(MEMBERS_RUN_AS.items.map((i) => i.label)).toEqual(['Terminal', 'Chat'])
    expect(MEMBERS_RUN_AS.chatLine).toBe("In a chat, members have Conductor's tools only: no other tool servers, the folder's or yours.")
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

  it('draws the choice with its line under it', () => {
    const src = readFileSync(new URL('./CrewEditor.vue', import.meta.url), 'utf8')
    expect(src).toContain(':label="MEMBERS_RUN_AS.label"')
    expect(src).toContain(':help="MEMBERS_RUN_AS.chatLine"')
    expect(src).toContain('data-crew-way')
  })

  it('the launch sheet says how the members run, and Dispatch\'s launch that a planned run is in terminals; neither changes it', () => {
    expect(membersRunAsLine('chat')).toBe('Members run as: Chat')
    expect(membersRunAsLine(undefined)).toBe('Members run as: Terminal')
    const sheet = readFileSync(new URL('./CrewLaunchSheet.vue', import.meta.url), 'utf8')
    expect(sheet).toContain('membersRunAsLine(')
    // A plan carries no way yet: the crew's choice is not shown as the planned run's way.
    const dispatch = readFileSync(new URL('./DispatchLaunch.vue', import.meta.url), 'utf8')
    expect(dispatch).not.toContain('membersRunAsLine(')
    expect(dispatch).toContain('PLANNED_TERMINAL_LINE')
    expect(PLANNED_TERMINAL_LINE).toBe("A run from a ticket's plan runs its members in their terminals for now.")
    for (const src of [sheet, dispatch]) expect(src).not.toContain('withMembersRunAs')
  })
})
