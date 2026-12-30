import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import { RUN_AS_KEPT, RUN_AS_KEY, RUN_AS_SIDES, launchTask, offersRunAs, readRunAs, sideForKey, writeRunAs } from './launchWay'
import { AFTER_FIRST_REPLY, MOVES_TO_CHAT, pressFor, switchState, type SwitchFacts } from './switchState'

// The Launch agent dialog's Run as: Terminal | Chat (issue 1174). The app's vitest mounts no component: the choice's keys and what it
// remembers are this file's functions, and the component's source is checked for the bindings that draw them; what a browser shows is
// launch-chat.spec.ts's.

const choice = readFileSync(new URL('../components/RunAsChoice.vue', import.meta.url), 'utf8')
const modal = readFileSync(new URL('../components/LaunchSessionModal.vue', import.meta.url), 'utf8')
const work = readFileSync(new URL('../composables/useNewWork.ts', import.meta.url), 'utf8')
const header = readFileSync(new URL('../components/WaySwitch.vue', import.meta.url), 'utf8')

/** A browser's storage of its own, as localStorage holds it. */
function store(init: Record<string, string> = {}) {
  const m = new Map(Object.entries(init))
  return {
    getItem: (k: string) => m.get(k) ?? null,
    setItem: (k: string, v: string) => void m.set(k, v),
    raw: () => m.get(RUN_AS_KEY),
  }
}

describe('Run as', () => {
  it('has the two sides in the header switch’s order, Terminal first', () => {
    expect(RUN_AS_SIDES.map((s) => s.label)).toEqual(['Terminal', 'Chat'])
    expect(RUN_AS_SIDES.map((s) => s.way)).toEqual(['terminal', 'protocol'])
    expect(header).toContain("{ way: 'terminal', label: 'Terminal' },\n  { way: 'protocol', label: 'Chat' },")
  })

  it('is offered only for an agent whose catalog entry has a protocol', () => {
    expect(offersRunAs({ protocol: { name: 'claude-stream-json' } })).toBe(true)
    expect(offersRunAs({ protocol: {} })).toBe(false)
    expect(offersRunAs({})).toBe(false)
    expect(offersRunAs(undefined)).toBe(false)
  })

  it('keys: every arrow moves to the other side, Home and End to the first and the last, anything else nothing', () => {
    for (const key of ['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown']) {
      expect(sideForKey('terminal', key)).toBe('protocol')
      expect(sideForKey('protocol', key)).toBe('terminal')
    }
    expect(sideForKey('protocol', 'Home')).toBe('terminal')
    expect(sideForKey('terminal', 'End')).toBe('protocol')
    expect(sideForKey('terminal', 'Enter')).toBeNull()
    expect(sideForKey('terminal', 'Tab')).toBeNull()
    expect(sideForKey('terminal', 'a')).toBeNull()
  })

  it('remembers the side per agent, Terminal the first time', () => {
    const s = store()
    expect(readRunAs(s, 'claude')).toBe('terminal')
    writeRunAs(s, 'claude', 'protocol')
    expect(readRunAs(s, 'claude')).toBe('protocol')
    // Another agent keeps its own.
    expect(readRunAs(s, 'claude-work')).toBe('terminal')
    writeRunAs(s, 'claude-work', 'terminal')
    expect(readRunAs(s, 'claude')).toBe('protocol')
    writeRunAs(s, 'claude', 'terminal')
    expect(readRunAs(s, 'claude')).toBe('terminal')
  })

  it('reads nothing it did not write, keeps a bounded count, and survives a browser that keeps nothing', () => {
    expect(readRunAs(store({ [RUN_AS_KEY]: 'not json' }), 'claude')).toBe('terminal')
    expect(readRunAs(store({ [RUN_AS_KEY]: '["protocol"]' }), 'claude')).toBe('terminal')
    expect(readRunAs(store({ [RUN_AS_KEY]: '{"claude":"chat"}' }), 'claude')).toBe('terminal')
    expect(readRunAs(null, 'claude')).toBe('terminal')
    const refusing = { getItem: () => null, setItem: () => { throw new Error('quota') } }
    expect(() => writeRunAs(refusing, 'claude', 'protocol')).not.toThrow()
    const s = store()
    for (let i = 0; i <= RUN_AS_KEPT; i++) writeRunAs(s, `agent-${i}`, 'protocol')
    const kept = Object.keys(JSON.parse(s.raw() ?? '{}'))
    expect(kept).toHaveLength(RUN_AS_KEPT)
    expect(kept).not.toContain('agent-0')
    expect(readRunAs(s, `agent-${RUN_AS_KEPT}`)).toBe('protocol')
  })

  it('the component: the label and the sides as radios moved by the keys, and nothing else: no line under them for either side', () => {
    expect(choice).toContain('<UFormField label="Run as"')
    expect(choice).toMatch(/role="radiogroup"[^>]*@keydown="onKey"/)
    expect(choice).toContain('v-for="side in RUN_AS_SIDES"')
    expect(choice).toContain('role="radio"')
    expect(choice).toContain(':aria-checked="side.way === way"')
    expect(choice).toContain(":variant=\"side.way === way ? 'soft' : 'ghost'\"")
    expect(choice).toContain('const next = sideForKey(way.value, e.key)')
    // The dialog shows the choice alone: the picked side, with no words of how it is carried out, so it does not grow with Chat.
    expect(choice).not.toMatch(/<p\b/)
    expect(choice).not.toContain("v-if=\"way === 'protocol'\"")
    expect(choice.match(/<template>[\s\S]*<\/template>/)?.[0].match(/\{\{/g) ?? []).toHaveLength(0)
  })

  it('the dialog: shown for an agent that runs as a chat on this server, never a clone; read at each opening and pick; written at Launch', () => {
    expect(work).toContain("const showsRunAs = computed(() => !cloning.value && state.runsOn === 'server' && offersRunAs(selected.value))")
    // On the face at the right end of the More options row, open or closed (UX3 R26).
    expect(modal).toMatch(/<MoreOptions [^>]*>\s*<template v-if="showsRunAs" #end><RunAsChoice v-model="runAs" [^>]*\/><\/template>/)
    // And where the fold holds nothing (Name is on the face, #1227) and is not drawn, at the right end of a row of its own.
    expect(modal).toMatch(/<\/MoreOptions>\s*<div v-else-if="showsRunAs" class="flex min-w-0 justify-end">\s*<!--[^>]*-->\s*<RunAsChoice v-model="runAs" [^>]*\/>\s*<\/div>/)
    expect(modal.match(/<RunAsChoice /g)).toHaveLength(2)
    expect(work).toContain("if (v) runAs.value = agentId ? wayOf(agentId) : 'terminal'")
    // The server's record of each agent's way wins over this browser's, which outlasts no start of the desktop app.
    expect(work).toContain('const wayOf = (agentId: string): SessionWay => keptWays.get(agentId) ?? readRunAs(browserStorage(), agentId)')
    expect(work).toContain('for (const [id, w] of recordWays(recorded)) keptWays.set(id, w)')
    // Written after the launch's answer, in submit alone: a side pressed and the dialog cancelled is not kept.
    expect(work.match(/writeRunAs\(/g)).toHaveLength(1)
    // The way as Launch was pressed, sent for a chat alone, and kept as it was sent.
    expect(work).toContain('const asRunAs = showsRunAs.value')
    expect(work).toContain("const way: SessionWay = asRunAs ? runAs.value : 'terminal'")
    expect(work).toContain("way: way === 'protocol' ? 'protocol' : undefined,")
    expect(work).toMatch(/const session = await api\.create\(body\)\n(?: {6}[^\n]*\n){0,12} {6}if \(asRunAs\) writeRunAs\(browserStorage\(\), body\.agentId, way\)/)
  })
})

describe("the header's switch on a session launched as a chat", () => {
  const facts: SwitchFacts = { hasProtocol: true, way: 'terminal', noted: 'protocol', why: '', canMove: true, firstReply: false, qualified: true, inTurn: false, moving: false }

  it('says it moves to Chat after the first reply, from a welcome that carries the noted move alone', () => {
    expect(AFTER_FIRST_REPLY).toBe("Moves to Chat after the agent's first reply.")
    expect(switchState(facts).line).toBe(AFTER_FIRST_REPLY)
    expect(switchState({ ...facts, inTurn: true }).line).toBe(AFTER_FIRST_REPLY)
    // After the first reply a noted move waits for its turn, in the plan's words; a `way` message's sentence comes first.
    expect(switchState({ ...facts, firstReply: true, inTurn: true }).line).toBe(MOVES_TO_CHAT)
    expect(switchState({ ...facts, why: 'A request is waiting for an answer.' }).line).toBe('A request is waiting for an answer.')
  })

  it('lets a person press Terminal to keep it where it is', () => {
    const s = switchState(facts)
    expect(s.selected).toBe('terminal')
    expect(s.noted).toBe('protocol')
    expect(pressFor(s, 'terminal')).toBe('terminal')
  })
})

describe('launchTask: what a launch does with the task (the opening in Chat)', () => {
  const task = 'Add a /health route to the API, and a test for it.'
  it('Chat, of an agent the listing says opens in Chat: no first message; the task is the session\'s first line', () => {
    expect(launchTask({ takesMessage: true, message: task, way: 'protocol', opensChat: true })).toEqual({ firstLine: task, opens: true })
  })
  it('every other case sends what it sends today: the listing\'s word absent (an older server, Codex), Terminal chosen', () => {
    expect(launchTask({ takesMessage: true, message: task, way: 'protocol' })).toEqual({ message: task, opens: false })
    expect(launchTask({ takesMessage: true, message: task, way: 'terminal', opensChat: true })).toEqual({ message: task, opens: false })
    expect(launchTask({ takesMessage: true, message: task, way: 'terminal' })).toEqual({ message: task, opens: false })
    // Never inferred from anything but a true word.
    expect(launchTask({ takesMessage: true, message: task, way: 'protocol', opensChat: 'yes' as unknown as boolean })).toEqual({ message: task, opens: false })
  })
  it('no task, or an agent that takes none: no line; the session opens in Chat all the same where the listing says so', () => {
    expect(launchTask({ takesMessage: true, message: '  ', way: 'protocol', opensChat: true })).toEqual({ opens: true })
    expect(launchTask({ takesMessage: false, message: task, way: 'protocol', opensChat: true })).toEqual({ opens: true })
    expect(launchTask({ takesMessage: true, message: '', way: 'terminal', opensChat: true })).toEqual({ opens: false })
  })
  it('the dialog keeps the withheld task in the app\'s store before it goes to the session, the person\'s own when they typed it, and names the session from it', () => {
    expect(work).toContain('const task = launchTask({ takesMessage: takesMessage.value, message: message.value, way, opensChat: selected.value?.opensChat })')
    expect(work).toContain('message: task.message,')
    expect(work).toContain('name: state.name || (task.firstLine ? namePreview(task.firstLine) || undefined : undefined),')
    expect(work).toContain("const ownFirst = !!task.firstLine && ownTask.is('', message.value)")
    // Kept only while the window's credentials are the ones the launch was sent with (an answer after a change keeps nothing).
    expect(work).toMatch(/const session = await api\.create\(body\)\n(?: {6}\/\/[^\n]*\n)* {6}const same = firstLines\.era === era\n {6}if \(task\.opens && same\) firstLines\.open\(session\.id\)\n {6}if \(task\.firstLine\) \{\n {8}if \(same\) firstLines\.put\(session\.id, task\.firstLine, ownFirst\)/)
    expect(work).toContain('if (task.opens && same) firstLines.open(session.id)')
    expect(work.indexOf('firstLines.put(')).toBeLessThan(work.indexOf("emit('launched', session)\n      if (openings !== sentFrom)"))
    expect(modal).toContain('data-launch-message-input @input="onTaskInput"')
    // No task: the empty chat's box takes the cursor, and the closing dialog does not hand it back to the Launch button.
    expect(work).toMatch(/else if \(task\.opens\) \{\n\s+if \(same\) firstLines\.wantCursor\(session\.id\)\n\s+keepCursorAway\(\)/)
    expect(modal).toContain('keepCursorAway: () => (keepCursorAway = true)')
    expect(modal).toContain(':content="{ onOpenAutoFocus: onOpenFocus, onCloseAutoFocus: onCloseFocus }"')
  })
})
