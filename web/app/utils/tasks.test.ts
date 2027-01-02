import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'
import type { ResultTest, RunStep, RunTask } from '~/composables/useSessions'
import type { RoomTurn } from './protocol'
import { holdsWords, openDecisions, taskAnswer, neverRuns } from './tasks'
import {
  checkAsks,
  CommandRefused,
  commandBody,
  commandWords,
  mintCommandId,
  prerequisitesRefused,
  sendCommand,
  stepCommand,
  stepDuration,
  stepHasLog,
  stepManifest,
  stepPorts,
  stepWhere,
  stepWords,
  taskActions,
  taskBadges,
  taskCounts,
  taskRow,
  taskWords,
  testWords,
  type CommandBody,
  type Receipt,
  type TaskCommand,
} from './tasks'

const task = (p: Partial<RunTask>): RunTask => ({ id: 'build', member: 'lead', kind: 'work', state: 'ready', attempts: 0, ...p })

describe('taskCounts and taskBadges', () => {
  const tasks = [
    task({ id: 'a', state: 'succeeded' }),
    task({ id: 'b', state: 'failed' }),
    task({ id: 'c', state: 'running' }),
    task({ id: 'd', state: 'verifying' }),
    task({ id: 'e', state: 'blocked' }),
    task({ id: 'f', state: 'ready' }),
    task({ id: 'g', state: 'cancelled' }),
  ]
  it('counts every state', () => {
    expect(taskCounts(tasks)).toEqual({ total: 7, done: 1, failed: 1, cancelled: 1, running: 1, checking: 1, waiting: 2 })
    expect(taskCounts(undefined).total).toBe(0)
  })
  it('says the counts as badges, the wrong and the moving ones only when there are any, neutral but for what waits on a person and what failed', () => {
    expect(taskBadges({ tasks, paused: true })).toEqual([
      { label: '1/7 tasks', color: 'neutral' },
      { label: '1 failed', color: 'error' },
      { label: '1 cancelled', color: 'neutral' },
      { label: '1 running', color: 'neutral' },
      { label: '1 checking', color: 'neutral' },
      { label: 'paused', color: 'warning', title: 'Paused by a person' },
    ])
    // Green is for a live agent alone: a run's done tasks are counted in neutral ink.
    expect(taskBadges({ tasks: [task({ state: 'succeeded' })], outcome: 'succeeded' })).toEqual([{ label: '1/1 tasks', color: 'neutral' }])
  })
  it("titles a pause the run made itself with its words, and says cleaning up while trees are being ended (EN1)", () => {
    const why = 'the prerequisite node failed: exited 127: node: not found'
    expect(taskBadges({ tasks: [task({})], paused: true, pausedWhy: why })).toContainEqual({ label: 'paused', color: 'warning', title: `Paused: ${why}` })
    expect(taskBadges({ tasks: [task({ state: 'succeeded' })], outcome: 'succeeded', cleaning: 2 })).toEqual([
      { label: '1/1 tasks', color: 'neutral' },
      { label: 'cleaning up', color: 'neutral', title: '2 trees are being ended: services stopped, cleanup steps run' },
    ])
    expect(taskBadges({ tasks: [], cleaning: 1 }).at(-1)?.title).toBe('1 tree is being ended: services stopped, cleanup steps run')
    expect(taskBadges({ tasks: [], cleaning: 0 }).map((b) => b.label)).toEqual(['0/0 tasks'])
  })
})

describe('a task that will never run', () => {
  const doomed = task({ state: 'blocked', needs: ['build'], reason: 'needs build, which will not succeed', blockedForGood: true, commands: ['cancel'] })
  it('says it will not run, with the reason, never that it waits', () => {
    expect(neverRuns(doomed, {})).toBe(true)
    expect(taskWords(doomed, {})).toEqual({ text: 'will not run: needs build, which will not succeed', tone: 'muted' })
    expect(taskRow(doomed, {}).words).toBe('will not run: needs build, which will not succeed')
    // Blocked for now: as before.
    const waiting = task({ state: 'blocked', needs: ['build'], reason: 'needs build', commands: ['cancel'] })
    expect(neverRuns(waiting, {})).toBe(false)
    expect(taskWords(waiting, {}).text).toBe('needs build')
    // A run that ended: a task never started, blocked or ready, will not run; one that ran keeps its words.
    expect(taskWords(task({ state: 'ready' }), { outcome: 'failed' }).text).toBe('will not run: the run ended before it started')
    expect(taskWords(task({ state: 'blocked', needs: ['build'], reason: 'needs build' }), { outcome: 'cancelled' }).text).toBe('will not run: needs build')
    expect(neverRuns(task({ state: 'failed' }), { outcome: 'failed' })).toBe(false)
  })
  it('is offered what the server names on it, Cancel among them (the engine takes it), and what reads', () => {
    const withAttempt = { ...doomed, attempts: 1, attempt: { n: 1, state: 'failed' as const, sessionId: 's1', branch: 'crew/r/build.1' } }
    expect(taskActions(withAttempt, {})).toMatchObject({ retry: false, accept: false, cancel: true, open: true, copyBranch: true })
    expect(taskRow(withAttempt, {}).menu).toContain('cancel')
    // Named nothing, offered nothing: the server's commands decide, as for any task.
    expect(taskActions({ ...withAttempt, commands: undefined }, {}).cancel).toBe(false)
    // A run that ended: a task never started is offered the Cancel the server names on it, its words saying it will not run.
    const ended = task({ state: 'blocked', needs: ['build'], reason: 'needs build, which will not succeed', commands: ['cancel'] })
    expect(taskActions(ended, { outcome: 'cancelled' } as Parameters<typeof taskActions>[1]).cancel).toBe(true)
    expect(taskRow(ended, { outcome: 'cancelled' } as Parameters<typeof taskRow>[1])).toMatchObject({ words: 'will not run: needs build, which will not succeed', menu: ['cancel'] })
  })
})

describe('taskWords', () => {
  const run = {}
  const turn = (o: Partial<RoomTurn> = {}): RoomTurn => ({ run: 'r-1', task: 'build', attempt: 1, what: 'npm test', since: '', ...o })
  it('says that a task of a run that has not begun waits for room', () => {
    const t = task({ state: 'ready', reason: 'waits for room on this machine' })
    expect(taskWords(t, { waits: '1 GB of memory free, less than 2 GB' }).text).toBe('waits for room on this machine: 1 GB of memory free, less than 2 GB')
    expect(taskWords(t, { waits: '1 GB of memory free, less than 2 GB', stoppedAt: 'x' }).text).toBe('waits for room on this machine; ready, the run is stopped')
  })
  it.each([
    [task({ state: 'blocked', needs: ['build'], reason: 'needs build' }), 'needs build', 'muted'],
    [task({ state: 'blocked', needs: ['build'], reason: 'needs build, which will not succeed' }), 'needs build, which will not succeed', 'error'],
    [task({ state: 'ready' }), 'ready to start', 'default'],
    [task({ state: 'ready', reason: 'attempt 1 failed at check go: exited 1' }), 'attempt 1 failed at check go: exited 1; ready to start', 'default'],
    [task({ state: 'ready', waits: 'waits for lead, at work on docs' }), 'waits for lead, at work on docs', 'default'],
    [task({ state: 'ready', waits: 'waits for lead, at work on docs', reason: 'attempt 1 failed at check go: exited 1' }), 'attempt 1 failed at check go: exited 1; waits for lead, at work on docs', 'default'],
    [task({ state: 'ready', waits: 'waits for a free session place: all 32 are in use', reason: 'waits for a free session place: all 32 are in use' }), 'waits for a free session place: all 32 are in use', 'default'],
    [task({ state: 'running', attempts: 2, attempt: { n: 2, state: 'running' } }), 'attempt 2 running', 'default'],
    [task({ state: 'running', attempts: 2, attempt: { n: 2, state: 'running' }, waits: 'lead ended its turn without a result' }), 'attempt 2: lead ended its turn without a result', 'warning'],
    [task({ state: 'running', attempts: 1, attempt: { n: 1, state: 'running' }, blocker: { reason: 'no token', by: 'lead', at: '' } }), 'attempt 1 blocked by lead: no token', 'warning'],
    [task({ state: 'running', attempts: 1, attempt: { n: 1, state: 'running', turn: turn({ waits: true }) } }), 'attempt 1 waits in line: npm test', 'default'],
    [task({ state: 'running', attempts: 1, attempt: { n: 1, state: 'running', turn: turn() } }), 'attempt 1 runs npm test', 'default'],
    [task({ state: 'verifying', attempts: 1, attempt: { n: 1, state: 'verifying' } }), 'attempt 1: checking the result', 'default'],
    [task({ state: 'verifying', attempts: 1, attempt: { n: 1, state: 'verifying', turn: turn({ waits: true }) } }), 'attempt 1: checking the result, waits in line: npm test', 'default'],
    [task({ state: 'verifying', kind: 'review', attempts: 1, attempt: { n: 1, state: 'verifying' }, waits: 'waits for the tests: unit' }), 'attempt 1 waits for the tests: unit', 'default'],
    [task({ state: 'succeeded', result: { attempt: 2, commit: 'abc', summary: 'built it', at: '' } }), 'succeeded by attempt 2: built it', 'success'],
    [task({ state: 'succeeded', attempts: 1, attempt: { n: 1, state: 'succeeded', turn: turn() }, result: { attempt: 1, commit: 'abc', summary: 'built it', at: '' } }), 'succeeded by attempt 1, runs npm test: built it', 'success'],
    [task({ state: 'succeeded', kind: 'review', result: { attempt: 1, verdict: 'approved', at: '' } }), 'approved', 'success'],
    [task({ state: 'succeeded', kind: 'review', result: { attempt: 1, verdict: 'approved', doneLines: [{ n: 1, met: true, how: 'a' }, { n: 2, met: false, how: 'b' }], at: '' } }), 'approved, 1 of 2 done lines met', 'success'],
    [task({ state: 'succeeded', kind: 'review', result: { attempt: 1, verdict: 'needs_changes', findings: [{ severity: 'major', message: 'x' }], at: '' } }), 'asked for changes (1 finding)', 'success'],
    [task({ state: 'succeeded', kind: 'review', result: { attempt: 1, verdict: 'needs_changes', findings: [{ severity: 'major', message: 'x' }, { severity: 'minor', message: 'y' }], at: '' } }), 'asked for changes (2 findings)', 'success'],
    [task({ state: 'succeeded', kind: 'review', reason: 'taken as it is by Nate', result: { attempt: 2, verdict: 'needs_changes', findings: [{ severity: 'major', message: 'x' }], at: '' } }), 'taken as it is by Nate: asked for changes (1 finding)', 'success'],
    [task({ state: 'succeeded', kind: 'review', result: { attempt: 1, verdict: 'approved', findings: [{ severity: 'nit', message: 'x' }], at: '' } }), 'approved with 1 note', 'success'],
    [task({ state: 'succeeded', kind: 'review', result: { attempt: 1, verdict: 'approved', findings: [{ severity: 'nit', message: 'x' }, { severity: 'nit', message: 'y' }, { severity: 'minor', message: 'z' }], at: '' } }), 'approved with 3 notes', 'success'],
    [task({ state: 'failed', reason: 'attempt 3 failed at check go: exited 1' }), 'attempt 3 failed at check go: exited 1', 'error'],
    [task({ state: 'cancelled' }), 'cancelled', 'muted'],
    [task({ state: 'cancelled', reason: 'cancelled' }), 'cancelled', 'muted'],
    [task({ state: 'cancelled', reason: 'rejected in dr-4 by Nate: not this week' }), 'cancelled: rejected in dr-4 by Nate: not this week', 'muted'],
  ] as const)('%o → %s', (t, text, tone) => {
    expect(taskWords(t, run)).toEqual({ text, tone })
  })
  it('says why a ready task does not start, and what a continuation takes up', () => {
    expect(taskWords(task({ state: 'ready' }), { paused: true })).toEqual({ text: 'ready, scheduling is paused', tone: 'warning' })
    expect(taskWords(task({ state: 'ready' }), { stoppedAt: 'x' })).toEqual({ text: 'ready, the run is stopped', tone: 'muted' })
    expect(taskWords(task({ state: 'ready', reason: 'attempt 2 was interrupted by the server\'s end: the run continues it' }), { state: 'interrupted' })).toEqual({
      text: "attempt 2 was interrupted by the server's end: the run continues it; taken up when the run is continued",
      tone: 'warning',
    })
    expect(taskWords(task({ state: 'succeeded', importedFrom: 'r-1/build/1', result: { attempt: 1, commit: 'abc', summary: 'built', at: '' } }), {})).toEqual({ text: 'succeeded by attempt 1 (kept from the run continued): built', tone: 'success' })
  })
  it("says a continued run's task it did not end is its continuation's, and keeps the words of one it ended", () => {
    const continued = { stoppedAt: 'x', state: 'stopped', resumedBy: 'ship-0000000b' }
    for (const state of ['blocked', 'ready', 'running', 'verifying', 'failed'] as const) {
      expect(taskWords(task({ state, reason: 'attempt 1 failed at check go: exited 1' }), continued), state).toEqual({ text: 'taken up by its continuation', tone: 'muted' })
    }
    expect(taskWords(task({ state: 'ready' }), { ...continued, state: 'interrupted' }).text).toBe('taken up by its continuation')
    expect(taskWords(task({ state: 'succeeded', result: { attempt: 1, commit: 'abc', summary: 'built', at: '' } }), continued)).toEqual({ text: 'succeeded by attempt 1: built', tone: 'success' })
    expect(taskWords(task({ state: 'cancelled' }), continued)).toEqual({ text: 'cancelled', tone: 'muted' })
  })
  it("says the dispatch is paused over the task's own reason when the run paused itself (EN1), and as before for a person's pause", () => {
    const why = 'attempt 1 could not be made usable at setup deps: exited 1: npm ERR! network'
    expect(taskWords(task({ state: 'ready', reason: why }), { paused: true, pausedWhy: why })).toEqual({ text: `ready, the dispatch is paused: ${why}`, tone: 'warning' })
    // A person paused: the reason stays first, the pause after it.
    expect(taskWords(task({ state: 'ready', reason: why }), { paused: true })).toEqual({ text: `${why}; ready, scheduling is paused`, tone: 'warning' })
    // The run paused itself over another task: this one has no reason of its own.
    expect(taskWords(task({ state: 'ready' }), { paused: true, pausedWhy: why })).toEqual({ text: 'ready, scheduling is paused', tone: 'warning' })
    // Unpaused, the reason reads as it did.
    expect(taskWords(task({ state: 'ready', reason: why }), { pausedWhy: '' })).toEqual({ text: `${why}; ready to start`, tone: 'default' })
  })
  it("never presents a reason that is not the pause's as its cause (the reviews of #502)", () => {
    // A continuation's task keeps the reason its interrupted attempt left; the continuation's prerequisites then fail.
    const kept = "attempt 2 was interrupted by the server's end: the run continues it"
    const prereq = 'the prerequisite tool failed: exited 1'
    expect(taskWords(task({ state: 'ready', reason: kept }), { paused: true, pausedWhy: prereq })).toEqual({ text: `${kept}; ready, scheduling is paused`, tone: 'warning' })
    // B's setup paused the run; A's attempt then could not be made usable either: A's words are its own, the pause B's.
    const b = 'attempt 1 could not be made usable at setup deps: exited 1: npm ERR! network'
    const a = 'attempt 1 could not be made usable at setup lint: exited 2'
    expect(taskWords(task({ id: 'a', state: 'ready', reason: a }), { paused: true, pausedWhy: b })).toEqual({ text: `${a}; ready, scheduling is paused`, tone: 'warning' })
    expect(taskWords(task({ id: 'b', state: 'ready', reason: b }), { paused: true, pausedWhy: b })).toEqual({ text: `ready, the dispatch is paused: ${b}`, tone: 'warning' })
  })
})

describe('a test that ran beside the check', () => {
  it('says how it went, and that what failed before the change is none of its faults', () => {
    const t = (state: ResultTest['state'], words?: string) => testWords({ phase: 'check', id: 'unit', state, words })
    expect(t('waits')).toEqual({ text: 'not run yet', tone: 'muted' })
    expect(t('runs')).toEqual({ text: 'running', tone: 'default' })
    expect(t('passed')).toEqual({ text: 'passed', tone: 'success' })
    expect(t('passed', 'passed when run once more')).toEqual({ text: 'passed when run once more', tone: 'success' })
    expect(t('failed', 'exited 1: X is broken')).toEqual({ text: 'fails: exited 1: X is broken', tone: 'error' })
    expect(t('before', 'Y is broken')).toEqual({ text: 'fails without the change too', tone: 'muted' })
    expect(t('compare', 'Y is broken')).toEqual({ text: 'fails without the change too; the check says what of it is new', tone: 'muted' })
  })
})

describe('taskActions', () => {
  const live = {}
  /** A run whose read carries its project manifest: the server serves its candidates' previews. */
  const served = { manifest: { source: 'crew' as const, revision: 1 } }
  // The fixture the engine's TaskCommands and the decision inbox are held to (internal/crew/testdata/task-commands.json, read by
  // TestTaskCommandsFollowTheFixture, which also holds the run's read to name each row's commands on its task): the run page offers
  // what the run's read names, as it names it, and nothing on a run no longer the engine's.
  const fixture = JSON.parse(readFileSync(fileURLToPath(new URL('../../../internal/crew/testdata/task-commands.json', import.meta.url)), 'utf8')) as {
    rows: Array<{ name: string; state: RunTask['state']; kind: RunTask['kind']; attempts: Array<{ commit: string }>; withdrawn: number; run: string; commands: TaskCommand[]; accept?: number }>
  }
  it.each(fixture.rows.map((r) => [r.name, r] as const))('offers what the engine takes: %s', (_, row) => {
    const n = row.attempts.length
    const t = task({ state: row.state, kind: row.kind, attempts: n, ...(n ? { attempt: { n, state: 'failed', result: row.attempts[n - 1]!.commit || undefined } } : {}), ...(row.commands.length ? { commands: row.commands } : {}) })
    const run = { live: {}, stopped: { stoppedAt: '2026-11-06T00:00:00Z' }, continued: { resumedBy: 'next-00000000' }, launching: {}, legacy: {} }[row.run]!
    const a = taskActions(t, run)
    expect((['retry', 'accept', 'cancel'] as const).filter((c) => a[c])).toEqual(row.commands)
  })
  it('offers no Retry and no Accept anyway on a provider\'s run past its time limit, and keeps Cancel', () => {
    const t = task({ state: 'failed', attempts: 1, attempt: { n: 1, state: 'failed', result: 'abc' }, commands: ['retry', 'accept', 'cancel'] })
    const deadline = '2026-11-18T10:00:00Z'
    const origin = { provider: 'example', ref: 'example:42', label: 'Nightly', deadline }
    const before = taskActions(t, { origin }, Date.parse(deadline) - 1000)
    expect([before.retry, before.accept, before.cancel]).toEqual([true, true, true])
    const after = taskActions(t, { origin }, Date.parse(deadline))
    expect([after.retry, after.accept, after.cancel]).toEqual([false, false, true])
    // A run with no limit offers them whenever.
    const none = taskActions(t, { origin: { provider: 'example', ref: 'example:42', label: 'Nightly' } }, Date.parse(deadline) + 1e12)
    expect([none.retry, none.accept]).toEqual([true, true])
  })
  it('offers Accept anyway as the engine names it, whatever the latest attempt and the kind: the run page used to judge from the latest work attempt alone', () => {
    // The latest attempt submitted nothing, an earlier kept one did: the engine takes it.
    expect(taskActions(task({ state: 'failed', attempts: 3, attempt: { n: 3, state: 'failed' }, commands: ['retry', 'accept'] }), live).accept).toBe(true)
    // A review that submitted a commit.
    expect(taskActions(task({ state: 'failed', kind: 'review', attempt: { n: 1, state: 'failed', result: 'abc' }, commands: ['retry', 'accept'] }), live).accept).toBe(true)
    // A commit a withdrawal took back: the engine names no Accept, and the page offers none though the latest attempt has a result.
    expect(taskActions(task({ state: 'failed', attempt: { n: 2, state: 'failed', result: 'abc' }, commands: ['retry'] }), live).accept).toBe(false)
  })
  it('offers retry and accept on a failed task the engine names them on, cancel on a live one, open and copy with an attempt', () => {
    expect(taskActions(task({ state: 'failed', attempt: { n: 3, state: 'failed', result: 'abc', sessionId: 's', branch: 'crew/r/build.3' }, commands: ['retry', 'accept'] }), served)).toEqual({ retry: true, accept: true, cancel: false, open: true, copyBranch: true, showResult: false, preview: '', previewStarts: false, inConductor: false, candidate: true, previewing: null, askWhy: true })
    expect(taskActions(task({ state: 'failed', attempt: { n: 3, state: 'failed' } }), live).accept).toBe(false)
    expect(taskActions(task({ state: 'cancelled', commands: ['retry'] }), live)).toMatchObject({ retry: true, accept: false, cancel: false })
    expect(taskActions(task({ state: 'running', attempt: { n: 1, state: 'running', sessionId: 's' }, commands: ['cancel'] }), live)).toMatchObject({ retry: false, cancel: true, open: true })
    expect(taskActions(task({ state: 'succeeded', result: { attempt: 1, at: '' } }), live)).toMatchObject({ retry: false, cancel: false, showResult: true })
  })
  it('offers Ask Brakeman why on a task that failed, was cancelled or is blocked, or whose attempt reports a blocker', () => {
    expect(taskActions(task({ state: 'failed' }), live).askWhy).toBe(true)
    expect(taskActions(task({ state: 'cancelled' }), live).askWhy).toBe(true)
    expect(taskActions(task({ state: 'blocked' }), live).askWhy).toBe(true)
    expect(taskActions(task({ state: 'running', blocker: { reason: 'needs_decision', by: 'builder', at: '' } }), live).askWhy).toBe(true)
    expect(taskActions(task({ state: 'running' }), live).askWhy).toBe(false)
    expect(taskActions(task({ state: 'succeeded' }), live).askWhy).toBe(false)
    // A record's task too: asking reads, it changes nothing.
    expect(taskActions(task({ state: 'failed' }), { record: true }).askWhy).toBe(true)
  })
  it('offers nothing that changes a record or a run continued, whatever its tasks carry', () => {
    expect(taskActions(task({ state: 'running', commands: ['cancel'] }), { record: true })).toMatchObject({ cancel: false })
    // A finished run, continued: its continuation owns its tasks.
    expect(taskActions(task({ state: 'failed', attempt: { n: 1, state: 'failed', result: 'abc', sessionId: 's' }, commands: ['retry', 'accept'] }), { resumedBy: 'next' })).toMatchObject({ retry: false, accept: false, cancel: false, open: true })
  })
  it('offers Preview this candidate only on a run whose read carries its project manifest: the server refuses one without (409 no_manifest)', () => {
    const submitted = task({ state: 'succeeded', attempts: 1, attempt: { n: 1, state: 'succeeded', result: 'c0ffee' }, result: { attempt: 1, commit: 'c0ffee', at: '' } })
    expect(taskActions(submitted, served).candidate).toBe(true)
    expect(taskActions(submitted, { manifest: { source: 'file' as const, digest: 'b10b' } }).candidate).toBe(true)
    // No manifest on the run's read: not offered, as on a failed task's last commit.
    expect(taskActions(submitted, live).candidate).toBe(false)
    expect(taskActions(task({ state: 'failed', attempt: { n: 3, state: 'failed', result: 'abc' }, commands: ['retry', 'accept'] }), live).candidate).toBe(false)
    // A manifest offers nothing an attempt without a commit cannot preview.
    expect(taskActions(task({ state: 'running', attempt: { n: 1, state: 'running' } }), served).candidate).toBe(false)
  })
  it("offers Open preview by the attempt's preview alone (EN1): the server sets it at tree.ready and clears it at the close", () => {
    const url = 'http://127.0.0.1:41234/'
    expect(taskActions(task({ state: 'running', attempt: { n: 1, state: 'running', preview: url } }), live).preview).toBe(url)
    expect(taskActions(task({ state: 'verifying', attempt: { n: 1, state: 'verifying', preview: url } }), live).preview).toBe(url)
    // No preview on the attempt: none offered, whatever the task's state.
    expect(taskActions(task({ state: 'running', attempt: { n: 1, state: 'running' } }), live).preview).toBe('')
    expect(taskActions(task({ state: 'succeeded', attempt: { n: 1, state: 'succeeded' }, result: { attempt: 1, at: '' } }), live).preview).toBe('')
    expect(taskActions(task({ state: 'ready' }), live).preview).toBe('')
    // Nor is it second-guessed: the run's other fields do not take it away or add it.
    expect(taskActions(task({ state: 'running', attempt: { n: 1, state: 'running', preview: url } }), { stoppedAt: 'x', record: true, resumedBy: 'n' }).preview).toBe(url)
  })
  it('sends Open preview to the preview page until its app runs: that page starts it, and nothing answers before', () => {
    const preview = 'http://127.0.0.1:41234/'
    const starts = (a: Partial<RunAttempt>) => taskActions(task({ state: 'running', attempt: { n: 1, state: 'running', ...a } }), live).previewStarts
    expect([starts({ preview, app: 'stopped' }), starts({ preview, app: 'starting' }), starts({ preview, app: 'running' })]).toEqual([true, true, false])
    // No services to start, or no preview: as it was.
    expect([starts({ preview }), starts({ app: 'stopped' })]).toEqual([false, false])
  })
})

describe('stepWords and the receipt helpers (EN1)', () => {
  const at = '2026-10-31T10:00:00Z'
  const now = Date.parse('2026-10-31T10:02:30Z')
  const step = (p: Partial<RunStep>): RunStep => ({ phase: 'setup', id: 'deps', k: 1, state: 'finished', tries: 1, startedAt: at, logBytes: 10, where: 'native', ...p })
  it.each([
    [step({ exit: 0, duration: 4200 }), 'exited 0 in 4.2 s', 'success'],
    [step({ exit: 1, duration: 3000, error: 'exited 1: npm ERR!' }), 'exited 1 in 3.0 s', 'error'],
    [step({ exit: -1, timedOut: true, duration: 60_040 }), 'timed out after 60 s', 'error'],
    [step({ phase: 'check', id: 'unit', exit: 0, duration: 125_000 }), 'exited 0 in 2 min 5 s', 'success'],
    [step({ phase: 'prerequisite', id: 'node', exit: 127, duration: 12 }), 'exited 127 in 0.0 s', 'error'],
    [step({ exit: -1, error: 'could not start: no such file' }), 'failed after 0.0 s', 'error'],
    // A command a signal ended after it ran a while and wrote output (Codex round 3 on #502): it ran, so never "did not run".
    [step({ exit: -1, duration: 8300, logBytes: 2048, logSha256: 'ab'.repeat(32), error: 'setup deps was ended by a signal (killed)' }), 'failed after 8.3 s', 'error'],
    [step({ phase: 'check', id: 'unit', exit: -1, duration: 61_000, error: 'ended by a signal (terminated)' }), 'failed after 61 s', 'error'],
    [step({ phase: 'ready', id: 'up', exit: 0, tries: 3, duration: 4000 }), 'ready after 3 tries', 'success'],
    [step({ phase: 'ready', id: 'up', exit: 0, tries: 1, duration: 10 }), 'ready after 1 try', 'success'],
    [step({ phase: 'ready', id: 'up', exit: 7, tries: 30, timedOut: true, duration: 60_000 }), 'not ready after 30 tries', 'error'],
    // A command probe that exited 0 and failed (Codex round 2 on #502): a child it left holding its output.
    [step({ phase: 'ready', id: 'up', exit: 0, tries: 1, duration: 10, error: 'try 1: the command left a process holding its output' }), 'not ready after 1 try', 'error'],
    [step({ phase: 'ready', id: 'up', exit: -1, tries: 0 }), 'never tried', 'error'],
    [step({ phase: 'service', id: 'web', exit: -1, duration: 12_000 }), 'ended after 12 s', 'muted'],
    [step({ phase: 'service', id: 'web', exit: 0, duration: 2000, error: 'exited 0 before the tree was ready: a service must stay in the foreground' }), 'exited 0 after 2.0 s', 'error'],
    // A receipt that exited 0 and failed (the reviews of #502): a check or verify step, or a setup step in a result's checkout,
    // that changed tracked files.
    [step({ phase: 'check', id: 'unit', exit: 0, duration: 3000, error: 'changed tracked files: go.sum' }), 'failed in 3.0 s (exited 0)', 'error'],
    [step({ phase: 'verify', id: 'fmt', exit: 0, duration: 1500, error: 'changed tracked files: main.go' }), 'failed in 1.5 s (exited 0)', 'error'],
    [step({ phase: 'setup', id: 'deps', exit: 0, duration: 4200, error: 'setup deps changed tracked files: package-lock.json' }), 'failed in 4.2 s (exited 0)', 'error'],
    [step({ state: 'running' }), 'running since 2m ago', 'default'],
    [step({ phase: 'service', id: 'web', state: 'running' }), 'running since 2m ago', 'default'],
    [step({ state: 'started' }), 'waiting to start', 'muted'],
    [step({ phase: 'cleanup', id: 'db', state: 'interrupted' }), 'interrupted', 'warning'],
  ] as const)('%o → %s', (s, text, tone) => {
    expect(stepWords(s, now)).toEqual({ text, tone })
  })
  it("says why the prerequisites failed when no receipt can: the run's pause words for a refused env name, none else", () => {
    const env = 'the prerequisites failed: the host has no NPM_TOKEN: set it where the server starts, start it again and continue the run'
    expect(prerequisitesRefused({ paused: true, pausedWhy: env })).toBe(env)
    expect(prerequisitesRefused({ paused: true, pausedWhy: "the prerequisites failed: NPM_TOKEN is not in the server's envPassthrough" })).toMatch(/envPassthrough$/)
    // A prerequisite command that failed has its receipt; a task's pause is not the prerequisites'; unpaused, nothing.
    expect(prerequisitesRefused({ paused: true, pausedWhy: 'the prerequisite tool failed: exited 1' })).toBe('')
    expect(prerequisitesRefused({ paused: true, pausedWhy: 'attempt 1 could not be made usable at setup deps: exited 1' })).toBe('')
    expect(prerequisitesRefused({ paused: false, pausedWhy: env })).toBe('')
    expect(prerequisitesRefused({ paused: true })).toBe('')
  })
  it('offers Log for a log kept, an empty one among them, and for one dropped; none for a receipt without one (Codex round 2 on #502)', () => {
    const empty = 'e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855'
    expect(stepHasLog(step({ exit: 0, logBytes: 0, logSha256: empty })), 'a quiet command: its empty log kept').toBe(true)
    expect(stepHasLog(step({ exit: 0, logBytes: 12, logSha256: 'ab'.repeat(32) }))).toBe(true)
    expect(stepHasLog(step({ exit: 0, logBytes: 2_000_000, logDropped: true, logSha256: 'cd'.repeat(32) })), 'dropped: Log says so').toBe(true)
    expect(stepHasLog(step({ phase: 'cleanup', id: 'db', state: 'interrupted', logBytes: 4, logSha256: 'ef'.repeat(32) }))).toBe(true)
    expect(stepHasLog(step({ phase: 'check', id: 'unit', state: 'interrupted', exit: -1, logBytes: 0, logSha256: undefined })), 'no log: the route answers 404').toBe(false)
    expect(stepHasLog(step({ state: 'running', logBytes: 0, logSha256: undefined }))).toBe(false)
    expect(stepHasLog(step({ state: 'started', logBytes: 0, logSha256: undefined }))).toBe(false)
  })
  it('says a duration in seconds, then minutes', () => {
    expect([stepDuration(0), stepDuration(9_949), stepDuration(10_000), stepDuration(119_400), stepDuration(120_000), stepDuration(3_605_000)]).toEqual(['0.0 s', '9.9 s', '10 s', '119 s', '2 min', '60 min 5 s'])
  })
  it('says the command: a probe over HTTP as GET and its URL, an argv with the words that need it quoted', () => {
    expect(stepCommand({ url: 'http://127.0.0.1:41234/health' })).toBe('GET http://127.0.0.1:41234/health')
    expect(stepCommand({ argv: ['npm', 'ci'] })).toBe('npm ci')
    expect(stepCommand({ argv: ['sh', '-c', 'echo "hi" > x', ''] })).toBe('sh -c "echo \\"hi\\" > x" ""')
    expect(stepCommand({})).toBe('')
  })
  it('names the manifest, where the step ran and its ports', () => {
    expect(stepManifest('crew:3')).toBe('crew:3')
    expect(stepManifest('file:0123456789abcdef0123456789abcdef01234567')).toBe('file: 0123456789ab')
    expect(stepManifest(undefined)).toBe('')
    const a = { worktree: '/r/.conductor/worktrees/run/build.1' }
    expect(stepWhere({ dir: '/r/.conductor/worktrees/run/build.1' }, a)).toBe('worktree')
    expect(stepWhere({ dir: '/r/.conductor/worktrees/run/build.1/app' }, a)).toBe('worktree')
    expect(stepWhere({ dir: '/r/.conductor/worktrees/run/build.1.check' }, a)).toBe('checkout')
    expect(stepWhere({ dir: '/r/.conductor/worktrees/run/build.1.check/app' }, a)).toBe('checkout')
    expect(stepWhere({ dir: '/r/.conductor/worktrees/run/build.1.base' }, a)).toBe('without the change')
    expect(stepWhere({ dir: '/r/.conductor/worktrees/run/build.10' }, a)).toBe('/r/.conductor/worktrees/run/build.10')
    expect(stepWhere({ dir: '/home/ann/src/app' })).toBe('~/src/app')
    expect(stepPorts({ web: 41234, db: 40112 })).toBe('web 41234, db 40112')
    expect(stepPorts(undefined)).toBe('')
  })
})

describe('commands with receipts', () => {
  const receipt = (p: Partial<Receipt>): Receipt => ({ commandId: 'x', intent: 'cancel', revision: 3, status: 'done', ...p })
  it('mints 16 hex characters, different each time', () => {
    const a = mintCommandId()
    const b = mintCommandId()
    expect(a).toMatch(/^[0-9a-f]{16}$/)
    expect(b).not.toBe(a)
  })
  it("mints a command's body: its id, and the revision it expects only when one is given", () => {
    const body = commandBody(7)
    expect(body.commandId).toMatch(/^[0-9a-f]{16}$/)
    expect(body.expectedRevision).toBe(7)
    expect(commandBody()).not.toHaveProperty('expectedRevision')
    expect(commandBody(0)).not.toHaveProperty('expectedRevision')
    expect(commandBody().commandId).not.toBe(body.commandId)
  })
  it('sends one id, carries the expected revision, and retries a lost reply once with the same id', async () => {
    const ids: string[] = []
    let calls = 0
    const r = await sendCommand(async (body: CommandBody) => {
      ids.push(body.commandId)
      expect(body.expectedRevision).toBe(7)
      if (++calls === 1) throw Object.assign(new Error('Cannot reach the server'), { status: 0 })
      return { receipt: receipt({ commandId: body.commandId, repeat: true }) }
    }, commandBody(7))
    expect(calls).toBe(2)
    expect(ids[0]).toBe(ids[1])
    expect(r.receipt.repeat).toBe(true)
    expect(r.receipt.commandId).toBe(ids[0])
  })
  it('gives up after a second lost reply, and leaves other errors as they are', async () => {
    await expect(sendCommand(async () => Promise.reject(Object.assign(new Error('Cannot reach the server'), { status: 0 })), commandBody())).rejects.toThrow('Cannot reach the server')
    await expect(sendCommand(async () => Promise.reject(Object.assign(new Error('stale'), { status: 409, code: 'stale_revision' })), commandBody())).rejects.toThrow('stale')
  })
  it('turns a refusal with a receipt into its words', async () => {
    const failed = receipt({ status: 'failed', error: 'the task is not in a state for that: it is running', refusal: 'task_state' })
    const err = await sendCommand(async () => Promise.reject(Object.assign(new Error('refused'), { status: 409, body: { error: { code: 'task_state', message: failed.error }, receipt: failed } })), commandBody()).catch((e: unknown) => e)
    expect(err).toBeInstanceOf(CommandRefused)
    expect((err as CommandRefused).message).toBe('the task is not in a state for that: it is running')
    expect((err as CommandRefused).receipt.refusal).toBe('task_state')
  })
})

// The same sender takes a Dispatch operation's body (docs/plans/dispatch.md, useDispatchOps.ts): the op id it carries, its expected
// revision and display name sent as they are, the whole reply (the receipt and the entity) handed back, a lost reply asked for once
// more with the same op id, and a refusal (a 409, or a 404 not_found, carrying the receipt) read from the receipt.
describe('a Dispatch operation sent as a command', () => {
  /** A Dispatch operation's body and receipt (docs/protocol.md, Dispatch operations). */
  interface OpBody {
    opId: string
    expectedRev?: number
    byName?: string
  }
  interface DispatchReceipt {
    opId: string
    intent: string
    status: 'done' | 'failed'
    rev?: number
    error?: string
    refusal?: string
    repeat?: boolean
    missing?: string[]
  }
  const op = (p: Partial<DispatchReceipt>): DispatchReceipt => ({ opId: 'op1', intent: 'ticket.edit', status: 'done', rev: 4, ...p })
  it('sends the op body as it is, retries a lost reply with the same op id, and hands back the whole reply', async () => {
    const sent: OpBody[] = []
    const body: OpBody = { opId: mintCommandId(), expectedRev: 3, byName: 'Nate' }
    const reply = await sendCommand(async (b: OpBody) => {
      sent.push({ ...b })
      if (sent.length === 1) throw Object.assign(new Error('Cannot reach the server'), { status: 0 })
      return { receipt: op({ opId: b.opId, repeat: true }), ticket: { key: 'CND-12', rev: 4 } }
    }, body)
    expect(sent).toHaveLength(2)
    expect(sent[0]).toEqual(body)
    expect(sent[1]).toEqual(body)
    expect(reply.receipt.opId).toBe(body.opId)
    expect(reply.receipt.repeat).toBe(true)
    expect(reply.ticket).toEqual({ key: 'CND-12', rev: 4 })
  })
  it("reads a refusal from the operation's receipt, a 404 not_found's among them", async () => {
    for (const [status, refusal, words] of [
      [409, 'stale_revision', 'CND-12 is at revision 5, not 3'],
      [409, 'close_policy', "CND-12 lacks the owner's acceptance"],
      [404, 'not_found', 'CND-12 is deleted'],
    ] as const) {
      const failed = op({ status: 'failed', refusal, error: words, rev: undefined, missing: refusal === 'close_policy' ? ['acceptance'] : undefined })
      const err = await sendCommand(async () => Promise.reject(Object.assign(new Error('refused'), { status, body: { error: { code: refusal, message: words }, receipt: failed } })), { opId: 'op1' } as OpBody).catch((e: unknown) => e)
      expect(err).toBeInstanceOf(CommandRefused)
      expect((err as CommandRefused<DispatchReceipt>).message).toBe(words)
      expect((err as CommandRefused<DispatchReceipt>).receipt.refusal).toBe(refusal)
    }
  })
})

describe('a task a durable decision holds (Program item DR1)', () => {
  const hold = (id: string, state: 'open' | 'answered' | 'applied' | 'cancelled' = 'open') => ({ id, type: 'approval' as const, state, question: `May it go, ${id}?` })
  it("says what its attempt waits for, a gate's held task what it waits for instead of ready to start", () => {
    expect(taskWords(task({ state: 'running', attempts: 1, attempt: { n: 1, state: 'running' }, holds: [hold('dr-1')] }), {})).toEqual({ text: 'attempt 1 waits for decision dr-1', tone: 'warning' })
    expect(taskWords(task({ state: 'ready', reason: 'waits for decision dr-4', holds: [hold('dr-4')] }), {})).toEqual({ text: 'waits for decision dr-4', tone: 'warning' })
    expect(taskWords(task({ state: 'ready', holds: [hold('dr-3'), hold('dr-4', 'answered')] }), {}).text).toBe('waits for decisions dr-3, dr-4')
    expect(taskWords(task({ state: 'ready', holds: [hold('dr-4')] }), { state: 'interrupted' }).text).toBe('waits for decision dr-4; taken up when the run is continued')
    expect(taskWords(task({ state: 'blocked', needs: ['build'], holds: [hold('dr-4')] }), {}).text).toBe('waits for decision dr-4')
    // A hold applied or ended holds nothing: the task reads as before.
    expect(taskWords(task({ state: 'ready', holds: [hold('dr-4', 'applied')] }), {}).text).toBe('ready to start')
    expect(holdsWords(task({ holds: [hold('dr-2', 'cancelled')] }))).toBe('')
  })
  it('offers Answer on the decision still open, none once it is answered (Yardmaster applies it) or for no hold', () => {
    expect(taskAnswer(task({ holds: [hold('dr-1', 'answered'), hold('dr-2')] }))).toBe('dr-2')
    expect(taskAnswer(task({ holds: [hold('dr-1', 'answered')] }))).toBeUndefined()
    expect(taskAnswer(task({}))).toBeUndefined()
  })
  it("counts each open decision once in the header, held by two tasks or one", () => {
    const tasks = [task({ id: 'a', holds: [hold('dr-1')] }), task({ id: 'b', holds: [hold('dr-1'), hold('dr-2')] }), task({ id: 'c', holds: [hold('dr-3', 'answered')] })]
    expect(openDecisions(tasks)).toBe(2)
    expect(taskBadges({ tasks: [task({ state: 'running', holds: [hold('dr-1')] })] }).map((b) => b.label)).toEqual(['0/1 tasks', '1 running', '1 decision open'])
    expect(taskBadges({ tasks }).map((b) => b.label)).toContain('2 decisions open')
    expect(taskBadges({ tasks: [task({})] }).map((b) => b.label)).not.toContain('1 decision open')
  })
  // Codex's round 3 on #719: a plan's gate with `before: []` stays open while the run executes and holds no task; counted from the
  // run's open decision records, with the holds (a record the store's list left out is still counted by its hold), each once.
  it('counts an open decision that holds no task, from the run\'s records', () => {
    const tasks = [task({ id: 'a', state: 'running' }), task({ id: 'b', holds: [hold('dr-1')] })]
    expect(taskBadges({ tasks: [task({ state: 'running' })] }, ['dr-4']).map((b) => b.label)).toEqual(['0/1 tasks', '1 running', '1 decision open'])
    expect(openDecisions(tasks, ['dr-4'])).toBe(2)
    expect(openDecisions(tasks, ['dr-1', 'dr-4'])).toBe(2)
    expect(openDecisions(tasks, [])).toBe(1)
    expect(taskBadges({ tasks }, ['dr-1', 'dr-4']).map((b) => b.label)).toContain('2 decisions open')
  })
})

describe("taskWords without the attempt (the task table's words)", () => {
  const hold = (id: string) => ({ id, type: 'approval', state: 'open', question: 'May it?' }) as unknown as NonNullable<RunTask['holds']>[number]
  it.each([
    [task({ state: 'running', attempts: 2, attempt: { n: 2, state: 'running' } }), 'attempt 2 running', 'running'],
    [task({ state: 'running', attempts: 1, attempt: { n: 1, state: 'running' }, holds: [hold('dr-7')] }), 'attempt 1 waits for decision dr-7', 'waits for decision dr-7'],
    [task({ state: 'verifying', attempts: 2, attempt: { n: 2, state: 'verifying' } }), 'attempt 2: checking the result', 'checking the result'],
    [task({ state: 'running', attempts: 1, attempt: { n: 1, state: 'running' }, blocker: { reason: 'no token', by: 'core', at: '' } }), 'attempt 1 blocked by core: no token', 'blocked by core: no token'],
  ] as const)('%#: "%s" becomes "%s", and the default is unchanged', (t, whole, without) => {
    expect(taskWords(t, {}).text).toBe(whole)
    expect(taskWords(t, {}, { attempt: false }).text).toBe(without)
  })
  it("says that an agent rests without a result, and not while the agent's own question is what it waits for", () => {
    const rests = task({ state: 'running', attempts: 2, attempt: { n: 2, state: 'running' }, waits: 'bo ended its turn without a result' })
    expect([taskWords(rests, {}).text, taskRow(rests, {}).words]).toEqual(['attempt 2: bo ended its turn without a result', 'bo ended its turn without a result'])
    expect([taskWords(rests, {}, { asks: true }).text, taskRow(rests, {}, { asks: true }).words]).toEqual(['attempt 2 running', 'running'])
  })
})

describe('a check that asks for changes again after the fix', () => {
  const reason = '1 of 3 done lines not met, 1 finding after the fix'
  const asks = task({ state: 'failed', kind: 'review', attempts: 2, commands: ['retry', 'accept'], reason, result: { attempt: 2, commit: 'abc', at: '', verdict: 'needs_changes' } })

  it('offers its answers in their own words, and says why it asks as a question, not as a failure', () => {
    expect(checkAsks(asks)).toBe(true)
    expect(commandWords(asks)).toEqual({ retry: 'Once more', accept: 'Take it as it is' })
    expect(taskWords(asks, {})).toEqual({ text: reason, tone: 'warning' })
    expect(taskRow(asks, {}).shown).toEqual(['retry', 'accept'])
  })
  it('is no check that gave no verdict, and no work task: those are out of attempts, with Retry and Accept anyway', () => {
    for (const t of [task({ ...asks, result: undefined }), task({ ...asks, kind: 'work' }), task({ ...asks, state: 'succeeded' })]) {
      expect(checkAsks(t)).toBe(false)
      expect(commandWords(t)).toEqual({ retry: 'Retry', accept: 'Accept anyway…' })
    }
  })
})

describe('taskRow: a task as the table draws it, each part said once', () => {
  const live = {}
  /** A run whose read carries its project manifest: the server serves its candidates' previews. */
  const served = { manifest: { source: 'crew' as const, revision: 1 } }
  const hold = (id: string) => ({ id, type: 'approval', state: 'open', question: 'May it?' }) as unknown as NonNullable<RunTask['holds']>[number]
  const attempt = (n: number, over: Partial<NonNullable<RunTask['attempt']>> = {}) => ({ n, state: 'running' as const, sessionId: `s${n}`, branch: `crew/r/build.${n}`, ...over })
  /** The attempt said in the row's two places at once, which taskRow never does. */
  const twice = (r: ReturnType<typeof taskRow>) => !!r.attempt && r.words.includes(r.attempt)
  it('says the attempt once: in the who column past the first, never where the words say it', () => {
    const running2 = taskRow(task({ state: 'running', attempts: 2, attempt: attempt(2) }), live)
    expect([running2.attempt, running2.words]).toEqual(['attempt 2', 'running'])
    expect(taskRow(task({ state: 'running', attempts: 1, attempt: attempt(1) }), live).attempt).toBe('')
    const succeeded = taskRow(task({ state: 'succeeded', attempts: 2, attempt: attempt(2, { state: 'succeeded' }), result: { attempt: 2, commit: 'abc', at: '' } }), live)
    expect([succeeded.attempt, succeeded.words]).toEqual(['', 'succeeded by attempt 2'])
    const failed = taskRow(task({ state: 'failed', attempts: 3, attempt: attempt(3, { state: 'failed' }), reason: 'attempt 3 failed at check never: exited 1' }), live)
    expect(failed.attempt).toBe('')
    expect(taskRow(task({ state: 'ready', attempts: 3, attempt: attempt(3, { state: 'failed' }), reason: 'attempt 3 failed at check never' }), live).attempt).toBe('')
    expect(taskRow(task({ state: 'ready', attempts: 3 }), live).attempt).toBe('attempt 3')
    for (const r of [running2, succeeded, failed]) expect(twice(r)).toBe(false)
  })
  it("names the owner only when the task names one: the acceptance owner is the header's", () => {
    expect(taskRow(task({ owner: 'nate', ownerFrom: 'task' }), live).owner).toBe('owner nate')
    expect(taskRow(task({ owner: 'ana', ownerFrom: 'acceptance' }), live).owner).toBe('')
    expect(taskRow(task({}), live).owner).toBe('')
  })
  it('keeps in the row what a waiting state asks for, and the rest behind the menu', () => {
    const held = taskRow(task({ state: 'running', attempts: 1, attempt: attempt(1), holds: [hold('dr-7')], commands: ['cancel'] }), live)
    expect([held.shown, held.menu]).toEqual([['answer', 'open'], ['cancel', 'copyBranch']])
    const out = task({ state: 'failed', attempts: 3, attempt: attempt(3, { state: 'failed', sessionId: undefined }), commands: ['retry', 'accept'], reason: 'attempt 3 failed at check never' })
    expect(taskRow(out, live, { brakeman: true })).toMatchObject({ shown: ['retry', 'accept'], menu: ['copyBranch', 'askWhy'] })
    expect(taskRow(out, live).menu).toEqual(['copyBranch'])
    // A record offers no command: no Retry, Accept anyway or Cancel.
    const record = taskRow({ ...out, commands: ['retry', 'accept', 'cancel'] }, { record: true }, { brakeman: true })
    expect(record.shown).toEqual([])
    expect(record.menu).toEqual(['copyBranch', 'askWhy'])
    // Cancel is never in the row.
    for (const r of [held, record, taskRow(out, live)]) expect(r.shown).not.toContain('cancel')
  })

  it("offers Open in Conductor in the menu while the attempt's preview is offered, and never without it", () => {
    const previewing = taskRow(task({ state: 'running', attempts: 1, attempt: attempt(1, { preview: 'http://127.0.0.1:41234/' }), commands: ['cancel'] }), live)
    expect([previewing.shown, previewing.menu]).toEqual([['open', 'preview'], ['inConductor', 'cancel', 'copyBranch']])
    expect(taskRow(task({ state: 'running', attempts: 1, attempt: attempt(1) }), live).menu).not.toContain('inConductor')
  })

  it("offers Preview this candidate on an attempt that submitted a commit, and Open and Close while its checkout is open", () => {
    const submitted = task({ state: 'succeeded', attempts: 1, attempt: attempt(1, { state: 'succeeded', result: 'c0ffee', sessionId: undefined }), result: { attempt: 1, commit: 'c0ffee', at: '' } })
    expect(taskRow(submitted, served).menu).toEqual(['previewCandidate', 'copyBranch'])
    const open = { ...submitted, attempt: { ...submitted.attempt!, previewing: { seq: 2, state: 'ready' as const } } }
    expect(taskRow(open, served).menu).toEqual(['candidateOpen', 'candidateClose', 'copyBranch'])
    expect(taskActions(open, served).previewing).toEqual({ seq: 2, state: 'ready' })
    // One ending is no longer offered, and Preview this candidate waits for its end.
    const ending = { ...submitted, attempt: { ...submitted.attempt!, previewing: { seq: 2, state: 'ending' as const } } }
    expect(taskRow(ending, served).menu).toEqual(['copyBranch'])
    // Nothing submitted, a continuation owning the run, or a run without a project manifest: none.
    expect(taskRow(task({ state: 'running', attempts: 1, attempt: attempt(1) }), served).menu).not.toContain('previewCandidate')
    expect(taskRow(submitted, { ...served, resumedBy: 'next' }).menu).not.toContain('previewCandidate')
    expect(taskRow(submitted, live).menu).toEqual(['copyBranch'])
  })
})
