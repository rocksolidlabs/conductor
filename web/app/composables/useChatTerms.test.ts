import { readFileSync } from 'node:fs'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { CHAT_TERMS_KEY, useChatTerms } from './useChatTerms'
import { chatTermsSite } from '../utils/crews'

// The note on the vendor's terms for Chat, once (design 11): a session's first press of Chat and a crew's first choice of
// `Members run as: Chat` share it (useChatTerms): asked for, it is drawn unless this browser or the server's record says it was;
// marked shown once drawn, here and on the server (POST /api/launch/chat-noted), never at the choice. The app's vitest mounts no
// component: the composable is run against a stubbed server and storage, and the two pages' sources are checked for its use.

const editor = readFileSync(new URL('../components/CrewEditor.vue', import.meta.url), 'utf8')
const session = readFileSync(new URL('../components/SessionView.vue', import.meta.url), 'utf8')

let kept: Map<string, string>
let record: { chatNoted?: boolean }
let marks: number
beforeEach(() => {
  kept = new Map()
  record = {}
  marks = 0
  vi.stubGlobal('localStorage', { getItem: (k: string) => kept.get(k) ?? null, setItem: (k: string, v: string) => void kept.set(k, v) })
  vi.stubGlobal('useSessions', () => ({ lastLaunch: async () => record, chatNoted: async () => void marks++ }))
})
afterEach(() => vi.unstubAllGlobals())

describe('useChatTerms', () => {
  it('drawsTheNoteOnce: asked for, it is drawn with an https site alone; marked once drawn, never at the ask', async () => {
    const t = useChatTerms()
    await t.ask('http://example.com/')
    expect(t.note.value).toEqual({ site: undefined, ownServers: false })
    expect(kept.has(CHAT_TERMS_KEY)).toBe(false)
    expect(marks).toBe(0)
    t.dismiss()
    await t.ask('https://example.com/')
    expect(t.note.value).toEqual({ site: 'https://example.com/', ownServers: false })
    t.drawn()
    t.drawn()
    expect(kept.get(CHAT_TERMS_KEY)).toBe('1')
    expect(marks).toBe(1)
    // Drawn once: no page of this browser draws it again.
    const again = useChatTerms()
    await again.ask('https://example.com/')
    expect(again.note.value).toBeNull()
  })

  it("saysTheOwnToolServersStayOutOnlyWhereTheyDo: a chat whose driver loads the person's own tool servers is told so by its protocol, never by its agent's name", async () => {
    const t = useChatTerms()
    await t.ask('https://example.com/', 'codex-app-server')
    expect(t.note.value).toEqual({ site: 'https://example.com/', ownServers: true })
    t.dismiss()
    await t.ask('https://example.com/', 'claude-stream-json')
    expect(t.note.value?.ownServers).toBe(false)
    expect(session).toContain('const noteTerms = () => terms.ask(agentInfo.value?.site, agentInfo.value?.protocol?.name)')
    const note = readFileSync(new URL('../components/ChatNote.vue', import.meta.url), 'utf8')
    expect(note).toMatch(/<p v-if="!ownServers"[^>]*data-chat-terms-second>/)
    const chat = readFileSync(new URL('../components/ChatView.vue', import.meta.url), 'utf8')
    expect(chat.match(/<ChatNote [^>]*:own-servers="note\.ownServers"/g)).toHaveLength(2)
  })

  it("takesTheServersMark: a browser with nothing kept draws nothing the server says was drawn, and keeps that mark", async () => {
    record = { chatNoted: true }
    const t = useChatTerms()
    await t.ask('https://example.com/')
    expect(t.note.value).toBeNull()
    expect(kept.get(CHAT_TERMS_KEY)).toBe('1')
    expect(marks).toBe(0)
  })

  it('isTheOneNote: a crew\'s Setup draws it at the first choice of Chat, under the choice, as the session page does at a press', () => {
    expect(editor).toContain("if (v === 'chat' && runAs.value !== 'chat') void terms.ask(chatTermsSite(crew.value.members, props.agents))")
    expect(editor).toContain('<ChatNote v-if="terms.note.value && runAs === \'chat\'" :site="terms.note.value.site" :host="termsHost" @vue:mounted="terms.drawn()" @dismiss="terms.dismiss()" />')
    expect(session).toContain('const terms = useChatTerms()')
    expect(session).toContain("return terms.drawn()")
    // The mark's key and its route live in the composable alone.
    for (const src of [editor, session]) {
      expect(src).not.toContain(CHAT_TERMS_KEY)
      expect(src).not.toContain('chatNoted()')
    }
  })

  it("linksTheMembersSite: the one site of the members' agents that run as chats, else none", () => {
    const agents = [
      { id: 'claude', site: 'https://claude.example/', protocol: { name: 'claude-stream-json' } },
      { id: 'claude-b', site: 'https://claude.example/', protocol: { name: 'claude-stream-json' } },
      { id: 'other', site: 'https://other.example/', protocol: { name: 'acp-v1' } },
      { id: 'shell', site: 'https://shell.example/' },
    ] as never
    expect(chatTermsSite([{ agentId: 'claude' }, { agentId: 'claude-b' }, { agentId: 'shell' }], agents)).toBe('https://claude.example/')
    expect(chatTermsSite([{ agentId: 'claude' }, { agentId: 'other' }], agents)).toBeUndefined()
    expect(chatTermsSite([{ agentId: 'shell' }], agents)).toBeUndefined()
    expect(chatTermsSite([], agents)).toBeUndefined()
  })
})
