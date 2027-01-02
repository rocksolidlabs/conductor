import { describe, expect, it } from 'vitest'
import type { PlanBody } from '~/composables/useDispatch'
import { beforeWords, ciWords, planWith, startChoices, startMembers, startPair, vendorWords } from './ticketStart'

// Start on a ticket (#1333): who builds and who checks, and what a changed choice proposes.

const crew = {
  members: [
    { name: 'judge', agentId: 'codex' },
    { name: 'lead', agentId: 'claude' },
  ],
  tasks: [
    { id: 'build', member: 'lead', kind: 'work' as const },
    { id: 'docs', member: 'lead', kind: 'work' as const },
    { id: 'look', member: 'judge', kind: 'review' as const, needs: ['build'] },
  ],
}
const agents = [
  { id: 'shell', name: 'Shell' },
  { id: 'gone', name: 'Gone', vendor: 'Gone Inc', available: false },
  { id: 'claude', name: 'Claude Code', vendor: 'Anthropic', available: true },
  { id: 'claude-2', name: 'Claude two', vendor: 'Anthropic', available: true },
  { id: 'codex', name: 'Codex CLI', vendor: 'OpenAI', available: true },
  { id: 'mine', name: 'Mine' },
]

describe('who builds and who checks', () => {
  it("are the members of the plan's work and of its reviews, whatever they are called", () => {
    expect(startPair(crew)).toEqual({ builder: 'claude', checker: 'codex' })
  })
  it('are not one pair in a crew of several builders, of none who checks, or of one who does both', () => {
    const third = { members: [...crew.members, { name: 'x', agentId: 'mine' }], tasks: [...crew.tasks, { id: 'x', member: 'x', kind: 'work' as const }] }
    expect(startPair(third)).toBeNull()
    expect(startMembers(third)).toEqual({ builders: ['lead', 'x'], checkers: ['judge'] })
    expect(startPair({ members: [crew.members[1]!], tasks: [crew.tasks[0]!] })).toBeNull()
    expect(startPair({ members: [crew.members[1]!], tasks: [crew.tasks[0]!, { id: 'r', member: 'lead', kind: 'review' }] })).toBeNull()
  })
  it('may be any agent but the shell; one not installed is shown and not picked', () => {
    expect(startChoices(agents, ['claude', 'removed'])).toEqual([
      { label: 'Claude Code · Anthropic', value: 'claude', disabled: false },
      { label: 'Claude two · Anthropic', value: 'claude-2', disabled: false },
      { label: 'Codex CLI · OpenAI', value: 'codex', disabled: false },
      { label: 'Mine', value: 'mine', disabled: false },
      { label: 'Gone · not installed', value: 'gone', disabled: true },
      { label: 'removed · not in the catalog', value: 'removed', disabled: true },
    ])
  })
  it("say when the checker is not another vendor's, and why when there is no other", () => {
    expect(vendorWords({ builder: 'claude', checker: 'codex' }, agents, false)).toBe('')
    expect(vendorWords({ builder: 'claude', checker: 'claude' }, agents, true)).toBe('A fresh session of Claude Code checks the work: no agent of another vendor is installed and signed in on this server.')
    expect(vendorWords({ builder: 'claude', checker: 'claude' }, agents, false)).toBe('A fresh session of Claude Code checks the work.')
    expect(vendorWords({ builder: 'claude', checker: 'claude-2' }, agents, false)).toBe("Claude Code and Claude two are both Anthropic's.")
    expect(vendorWords({ builder: 'mine', checker: 'codex' }, agents, false)).toBe('')
  })
})

describe('another agent chosen for an approved plan', () => {
  it('proposes the same plan, from the same commit, with all it hands over', () => {
    const body = {
      base: 'b'.repeat(40),
      crew: { id: 'c', name: 'C', ...crew },
      agents: [],
      references: [{ path: 'a.go', start: 2, end: 4, note: 'here', object: 'o', kind: 'blob' }, { path: 'docs', object: 'o', kind: 'tree' }],
      attachments: ['f1'],
      comments: [{ id: 'c1', sha256: 's' }],
      constraints: 'No new dependency.',
      decisions: [{ id: 'd1', question: 'Ship?', kind: 'approval', before: ['build'], for: 'person:Ana' }],
      note: 'why',
      source: { evidence: ['l1'] },
    } as unknown as PlanBody
    expect(planWith({ id: 'p1', base: body.base }, body, { builder: 'codex', checker: 'claude' })).toEqual({
      ready: { builder: 'codex', checker: 'claude' },
      base: body.base,
      basedOn: 'p1',
      references: [{ path: 'a.go', start: 2, end: 4, note: 'here' }, { path: 'docs' }],
      attachments: ['f1'],
      comments: ['c1'],
      constraints: 'No new dependency.',
      decisions: [{ id: 'd1', question: 'Ship?', kind: 'approval', before: ['build'], for: 'person:Ana' }],
      note: 'why',
      source: { evidence: ['l1'] },
    })
  })
  it('has the commands a person corrected in place of its own, and says where there are none', () => {
    const body = { crew, references: [], attachments: [], comments: [], constraints: 'As before.', decisions: [], note: '' } as unknown as PlanBody
    const pair = { builder: 'codex', checker: 'claude' }
    const checks = [{ id: 'test', argv: ['mix', 'test'] }]
    expect(planWith({ id: 'p1', base: 'b' }, body, pair, { checks })).toEqual({ ready: { ...pair, setup: [], builds: [], checks, files: [], ci: [] }, base: 'b', basedOn: 'p1', constraints: 'As before.' })
    expect(planWith({ id: 'p1', base: 'b' }, body, pair, null).ready).toEqual(pair)
  })
  it('leaves out what the plan has none of', () => {
    const body = { crew, references: [], attachments: [], comments: [], constraints: '', decisions: [], note: '' } as unknown as PlanBody
    expect(planWith({ id: 'p1', base: 'b' }, body, { builder: 'codex', checker: 'claude' })).toEqual({ ready: { builder: 'codex', checker: 'claude' }, base: 'b', basedOn: 'p1' })
  })
})

describe("the project's commands, shown once", () => {
  const c = [{ id: 'a', argv: ['make'] }]
  it('are named by the ticket that had them, with no tests said so', () => {
    expect(beforeWords({ ticket: 'SHOP-4', setup: c, builds: c, checks: c, files: ['.env'] })).toBe('Setup, build, tests and files, as in SHOP-4.')
    expect(beforeWords({ ticket: 'SHOP-4', checks: c, ci: ['the browser tests', 'the load test'] })).toBe('Tests, as in SHOP-4. Left to your CI: the browser tests; the load test.')
    expect(beforeWords({ ticket: 'SHOP-4', setup: c })).toBe('Setup, as in SHOP-4, which has no tests run here.')
    expect(beforeWords({ ticket: 'SHOP-4' })).toBe('Nothing to run, as in SHOP-4.')
  })
  it('never say that what is left to the CI passed', () => {
    expect(ciWords(['the browser tests', 'the load test'])).toBe("Left to the project's CI, not run here: the browser tests; the load test.")
  })
})
