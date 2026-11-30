import { describe, expect, it } from 'vitest'
import { CommandRefused } from './tasks'
import {
  allEndedWords,
  endedWords,
  endNotSeen,
  resumeAllRows,
  resumeAllShown,
  resumeAskWords,
  resumedWords,
  resumeEach,
  runsAgain,
  welcomeResumeRows,
  type SessionSummary,
  activeFilters,
  clearedQuery,
  withoutFilter,
  availabilityWords,
  byAnchor,
  classBadge,
  cutWords,
  HISTORY_MAX_RANKED,
  HISTORY_MAX_SCANNED,
  outcomeChips,
  REJECTING_KINDS,
  REJECTING_OUTCOMES,
  resumeFailure,
  filterOf,
  historyIcon,
  historySession,
  historyTarget,
  indexingWords,
  isReceipt,
  machineOf,
  withFilter,
  historyDetail,
  historyNoneWords,
  historyDetailParts,
  historyQuestions,
  linkLine,
  lostQuestion,
  hostUnreported,
  recordEnding,
  recordEntryWords,
  recordWhere,
  repeatWords,
  resumeDestination,
  resumeQuestion,
  resumeReceiptWords,
  type HistoryItem,
  type SessionRecord,
} from './history'

// A row's words (Program item HS1, PR-6): the detail line's six fields in their order, each left out when the entry has none; the
// badges, a ✓ only on a check that passed; the link line; repeats; the four questions' queries; availability; a record's words.

const now = Date.parse('2026-11-05T16:03:11Z')

function entry(p: Partial<HistoryItem> = {}): HistoryItem {
  return {
    key: 'check:todo-3f2a91c0/build/1/unit/1',
    kind: 'check',
    class: 'checked',
    outcome: 'failed',
    title: 'unit on build #1',
    at: '2026-11-05T14:03:11Z',
    source: { store: 'ledger', label: 'check receipt', ref: 'check:todo-3f2a91c0/build/1/unit/1' },
    host: { name: 'lab-box', where: 'native' },
    project: { key: 'CND', repo: '/home/nate/code/todo/.git' },
    revision: { label: 'abc1234', commit: 'abc1234def' },
    anchor: { ref: 'task:todo-3f2a91c0/build', label: 'build · todo-3f2a91c0' },
    url: '/runs/todo-3f2a91c0?view=tasks&task=build&attempt=1&step=check/unit/1',
    repeats: { count: 1, anchors: 1 },
    links: [],
    availability: { state: 'log', words: 'log kept' },
    ...p,
  }
}

describe('historyNoneWords', () => {
  it('says none is kept with nothing typed, and that nothing matches a query', () => {
    expect(historyNoneWords('')).toBe('No session is kept yet.')
    expect(historyNoneWords('  ')).toBe('No session is kept yet.')
    expect(historyNoneWords('zzz')).toBe('Nothing in the history matches.')
    // A filter in the query: the filters are why, and the page offers Clear all beside it.
    expect(historyNoneWords('class:said')).toBe('Nothing matches these filters.')
    expect(historyNoneWords('zzz agent:claude')).toBe('Nothing matches these filters.')
    // A name the filters do not take is a word.
    expect(historyNoneWords('http://x')).toBe('Nothing in the history matches.')
  })
})

describe('historyDetail', () => {
  it('says the six fields in their order: source, host, project, revision, when, availability', () => {
    expect(historyDetail(entry(), now)).toBe('check receipt · lab-box · CND · abc1234 · 2h ago · log kept')
    expect(historyDetailParts(entry(), now).map((p) => p.field)).toEqual(['source', 'host', 'project', 'revision', 'when', 'availability'])
  })

  it('keeps the exact time and the full commit for the hover', () => {
    const parts = historyDetailParts(entry(), now)
    expect(parts.find((p) => p.field === 'when')?.title).toBe('2026-11-05T14:03:11Z')
    expect(parts.find((p) => p.field === 'revision')?.title).toBe('abc1234def')
  })

  it('leaves out each field the entry has none of, the order of the rest kept', () => {
    const e = entry({ host: {}, revision: {}, availability: { state: '', words: '' } })
    expect(historyDetail(e, now)).toBe('check receipt · CND · 2h ago')
    expect(historyDetail(entry({ project: {}, at: '' }), now)).toBe('check receipt · lab-box · abc1234 · log kept')
  })

  it("names a project by its repository's folder when no Dispatch project holds it", () => {
    expect(historyDetail(entry({ project: { repo: '/home/nate/code/todo/.git' } }), now)).toContain(' · todo · ')
    // A linked worktree's entry (a crew attempt's) is named as its repository, never as the attempt's folder.
    const linked = historyDetail(entry({ project: { repo: '/home/nate/code/todo/.git', tree: '/home/nate/code/todo/.conductor/worktrees/r/build.1' } }), now)
    expect([linked.includes(' · todo · '), linked.includes('build.1')]).toEqual([true, false])
    expect(historyDetail(entry({ project: { tree: '/home/nate/code/todo' } }), now)).toContain(' · todo · ')
  })

  it('says a hosted host with its user, through conductor host', () => {
    expect(historyDetail(entry({ host: { name: 'mac', user: 'nate', hosted: true } }), now)).toContain('nate@mac via conductor host')
  })
})

describe('classBadge', () => {
  it('draws Conversation, Decision, Checked ✓ and Checked ✗, and nothing for a record', () => {
    expect(classBadge({ class: 'said' })).toEqual({ label: 'Conversation', color: 'neutral' })
    expect(classBadge({ class: 'decided' })).toEqual({ label: 'Decision', color: 'primary' })
    expect(classBadge({ class: 'checked', outcome: 'passed' })).toEqual({ label: 'Checked ✓', color: 'success' })
    expect(classBadge({ class: 'checked', outcome: 'failed' })).toEqual({ label: 'Checked ✗', color: 'error' })
    expect(classBadge({ class: 'record' })).toBeNull()
  })

  it('never draws a ✓ on what was said or decided, whatever its outcome says, nor on a receipt that did not pass', () => {
    for (const outcome of ['passed', 'answered', 'approved', 'failed', 'withdrawn', undefined]) {
      expect(classBadge({ class: 'said', outcome })?.label).not.toContain('✓')
      expect(classBadge({ class: 'decided', outcome })?.label).not.toContain('✓')
    }
    expect(classBadge({ class: 'checked', outcome: 'interrupted' })).toEqual({ label: 'Checked: interrupted', color: 'warning' })
    expect(classBadge({ class: 'checked' })?.label).not.toContain('✓')
  })
})

describe('linkLine', () => {
  it('says who investigated a failure and where it passed after', () => {
    const e = entry({
      links: [
        { rel: 'handed', dir: 'out', ref: 'attempt:todo-3f2a91c0/build/2', label: 'build #2', class: 'record' },
        { rel: 'passed_after', dir: 'out', ref: 'check:todo-3f2a91c0/build/2/unit/1', label: 'unit on build #2', class: 'checked', outcome: 'passed' },
      ],
    })
    expect(linkLine(e)).toBe('Investigated by build #2 · passed on build #2')
  })

  it('says what an attempt was handed, a reopening and a resume, and nothing with no link it knows', () => {
    expect(linkLine({ links: [{ rel: 'handed', dir: 'in', ref: 'check:r/build/1/unit/1', label: 'unit on build #1' }] })).toBe('Handed unit on build #1')
    expect(linkLine({ links: [{ rel: 'reopened', dir: 'out', ref: 'attempt:r/build/3', label: 'build #3' }] })).toBe('Reopened as build #3')
    expect(linkLine({ links: [{ rel: 'resumed_from', dir: 'out', ref: 'session:aa', label: 'session aa' }] })).toBe('Resumed from session aa')
    expect(linkLine({ links: [{ rel: 'cites', dir: 'out', ref: 'run:r', label: 'r' }] })).toBe('')
    expect(linkLine({ links: [] })).toBe('')
  })
})

describe('repeatWords', () => {
  it('says a sentence said in several places, and stays silent for one', () => {
    expect(repeatWords({ class: 'said', repeats: { count: 3, anchors: 3 } })).toBe('said in 3 places')
    expect(repeatWords({ class: 'said', repeats: { count: 2, anchors: 1 } })).toBe('said 2 times')
    expect(repeatWords({ class: 'said', repeats: { count: 1, anchors: 1 } })).toBe('')
    expect(repeatWords({ class: 'checked', repeats: { count: 4, anchors: 2 } })).toBe('in 2 places')
  })

  // Codex's round 3 on #731: Conversation's anchors are sessions, tickets' comments, runs' messages and briefings' items, and `repeats`
  // counts them without saying which. The same comment on three tickets, or said once in a session and twice on tickets, is in places.
  it('never calls the places sessions: not for tickets\' comments, nor for a mix', () => {
    const rows = [
      entry({ class: 'said', kind: 'ticket.comment', anchor: { ref: 'ticket:CND-1', label: 'CND-1 comment #2' }, repeats: { count: 3, anchors: 3 } }),
      entry({ class: 'said', kind: 'session.typed', anchor: { ref: 'session:0123456789abcdef', label: 'fix-tests' }, repeats: { count: 3, anchors: 3 } }),
    ]
    for (const r of rows) expect(repeatWords(r)).toBe('said in 3 places')
    expect(rows.map(repeatWords).join(' ')).not.toMatch(/session/)
  })
})

describe("an RV1 review's rows (PR-10)", () => {
  it('draws a batch as a Decision, a finding as Conversation whatever its state, and its verified resolution as Checked ✓', () => {
    expect(classBadge({ class: 'decided', outcome: 'request_changes' })).toEqual({ label: 'Decision', color: 'primary' })
    expect(classBadge({ class: 'decided', outcome: 'approve' })).toEqual({ label: 'Decision', color: 'primary' })
    for (const outcome of ['open', 'resolved', 'withdrawn']) expect(classBadge({ class: 'said', outcome })).toEqual({ label: 'Conversation', color: 'neutral' })
    expect(classBadge({ class: 'checked', outcome: 'resolved' })).toEqual({ label: 'Checked ✓', color: 'success' })
  })

  it("asks for a batch that requested changes among the rejected designs", () => {
    expect(REJECTING_KINDS).toContain('review.batch')
    expect(REJECTING_OUTCOMES).toContain('request_changes')
  })

  it("leaves a finding the reviewer withdrew out of the Rejected chip: its outcome is its own, never a plan's withdrawal", () => {
    const rejected = outcomeChips().find((c) => c.label === 'Rejected')!.value.split(',')
    expect(rejected).not.toContain('finding_withdrawn')
    expect(rejected).toEqual([...REJECTING_OUTCOMES])
    expect(REJECTING_KINDS).not.toContain('review.finding')
  })
})

describe('the Rejected designs question (PR-9)', () => {
  it("asks for a DR1 gate's rejected decision beside a plan's withdrawal or supersession and a review's needs_changes", () => {
    expect(REJECTING_KINDS).toContain('decision.response')
    expect(REJECTING_OUTCOMES).toContain('rejected')
    expect(historyQuestions().find((q) => q.id === 'rejected')?.query).toBe(`kind:${REJECTING_KINDS.join(',')} outcome:${REJECTING_OUTCOMES.join(',')}`)
  })
})

describe('historyQuestions', () => {
  it('asks the four questions as ready queries', () => {
    expect(historyQuestions({ project: 'CND', host: 'lab-box' }).map((q) => [q.id, q.query])).toEqual([
      ['failures', 'class:checked outcome:failed'],
      ['rejected', 'kind:plan.withdrawn,plan.superseded,review.verdict,decision.response,review.batch outcome:withdrawn,superseded,needs_changes,rejected,request_changes'],
      ['verified', 'class:checked outcome:passed project:CND'],
      ['sessions', 'host:lab-box kind:session'],
    ])
  })

  it('leaves a filter out with no value, or one that is no single token', () => {
    const q = historyQuestions({ host: 'my box' })
    expect(q.find((x) => x.id === 'verified')?.query).toBe('class:checked outcome:passed')
    expect(q.find((x) => x.id === 'sessions')?.query).toBe('kind:session')
    expect(historyQuestions().find((x) => x.id === 'sessions')?.query).toBe('kind:session')
  })
})

describe('availabilityWords', () => {
  it("says the server's words, else its state's", () => {
    expect(availabilityWords({ state: 'log', words: 'log kept (14,822 bytes)' })).toBe('log kept (14,822 bytes)')
    expect(availabilityWords({ state: 'listed', words: '' })).toBe('ended, listed')
    expect(availabilityWords({ state: 'record', words: '' })).toBe('record only')
    expect(availabilityWords({ state: 'host_away', words: '' })).toBe('host away')
    expect(availabilityWords({ state: 'worktree_gone', words: '' })).toBe('worktree removed')
    expect(availabilityWords({ state: 'something_new', words: '' })).toBe('something_new')
    expect(availabilityWords(undefined)).toBe('')
  })
})

function record(p: Partial<SessionRecord> = {}): SessionRecord {
  return {
    v: 1,
    id: '0123456789abcdef',
    seq: 4,
    name: 'resume me',
    kind: 'server',
    agent: { id: 'claude', name: 'Claude Code', version: '2.1.318', session: { id: 'u-1', resumable: true } },
    host: { name: 'lab-box' },
    where: 'native',
    cwd: '/home/nate/code/todo',
    startedAt: '2026-11-05T14:00:00Z',
    entries: [],
    ...p,
  }
}

describe('a record in words', () => {
  it('says how it ended, a lost one as not known', () => {
    expect(recordEnding(record({ endedAt: '2026-11-05T15:00:00Z', ending: 'exited (exit 0)' }))).toBe('exited (exit 0)')
    expect(recordEnding(record({ lostAt: '2026-11-05T15:00:00Z', ending: 'lost' }))).toBe('not observed since 2026-11-05T15:00:00Z; whether its process ended is not known')
    expect(recordEnding(record(), true)).toBe('running')
  })

  it('says an answer as the record keeps it: a typed one and keys in the terminal never with their words', () => {
    expect(recordEntryWords({ seq: 1, at: '', kind: 'answer', outcome: 'answered', message: 'Yes', byName: 'ana' })).toMatchObject({ label: 'Answered by ana', text: 'Yes' })
    expect(recordEntryWords({ seq: 1, at: '', kind: 'answer', outcome: 'answered' }).text).toBe('a line typed (its words are never kept)')
    expect(recordEntryWords({ seq: 1, at: '', kind: 'answer', outcome: 'answered_in_terminal' }).label).toBe('Answered in the terminal')
    expect(recordEntryWords({ seq: 1, at: '', kind: 'answer', outcome: 'withdrawn' }).label).toBe('Withdrawn')
    expect(recordEntryWords({ seq: 1, at: '', kind: 'report', event: 'progress', message: 'tests pass' })).toMatchObject({ label: 'Progress (reported by its agent)', text: 'tests pass' })
  })

  it("says a resume's receipt", () => {
    expect(resumeReceiptWords({ commandId: 'c', state: 'started', session: 'fedcba9876543210', at: '' })).toBe('started session fedcba9876543210')
    expect(resumeReceiptWords({ commandId: 'c', state: 'failed', code: 'env_not_kept', error: 'its launch had FOO', at: '' })).toBe('refused (env_not_kept): its launch had FOO')
    expect(resumeReceiptWords({ commandId: 'c', state: 'uncertain', at: '' })).toContain('may have started')
  })

  it("names the launch's variables and resumes without them; a lost record asks a second time", () => {
    const q = resumeQuestion(record({ launch: { argCount: 0, argsKept: true, envNames: ['API_URL', 'TOKEN'], envCount: 2 } }))
    expect([q.env, q.withoutEnv, q.lost]).toEqual([['API_URL', 'TOKEN'], true, false])
    expect(q.detail).toContain('API_URL, TOKEN')
    expect(resumeQuestion(record({ launch: { argCount: 0, argsKept: true } })).withoutEnv).toBe(false)
    // The route resumes a still-listed session with its own launch, its variables among it: the words say so and no withoutEnv is sent.
    const vars = { launch: { argCount: 0, argsKept: true, envNames: ['API_URL', 'TOKEN'], envCount: 2 } }
    const listed = resumeQuestion(record(vars), true)
    expect(listed.withoutEnv).toBe(false)
    expect(listed.detail).toContain('its session is still listed, so it resumes with its own launch, its variables among it')
    expect(listed.detail).not.toContain('without them')
    // A record alone resumes without them, said plainly; while the page does not know which, both are said.
    const alone = resumeQuestion(record(vars), false)
    expect([alone.withoutEnv, alone.detail.includes('so it resumes without them.'), alone.detail.includes('still listed')]).toEqual([true, true, false])
    const unsure = resumeQuestion(record(vars))
    expect([unsure.withoutEnv, unsure.detail.includes('unless its session is still listed')]).toEqual([true, true])
    expect(resumeQuestion(record({ lostAt: '2026-11-05T15:00:00Z' })).lost).toBe(true)
    expect(lostQuestion(record({ lostAt: '2026-11-05T15:00:00Z' })).detail).toContain('whether its process ended is not known')
  })
})

describe('resumeDestination', () => {
  it("opens the new session while it is listed, and its record when only the receipt names it", () => {
    const receipt = { commandId: 'c1', state: 'started' as const, session: 'fedcba9876543210', at: '' }
    expect(resumeDestination({ session: { id: 'fedcba9876543210' }, receipt })).toEqual({ to: '/sessions/fedcba9876543210', listed: true })
    // A command id sent again is answered from its receipt; the session is in the reply only while the registry lists it.
    expect(resumeDestination({ receipt })).toEqual({ to: '/history/sessions/fedcba9876543210', listed: false })
    expect(resumeDestination({ receipt: { ...receipt, session: undefined } })).toBeNull()
  })
})

// ---- PR-7: the search's words, where a row opens, its grouping, and the filters the History page's chips write.

describe("a row's destination (PR-7)", () => {
  it('opens the page of its evidence, never an API route: the anchor when its own is one', () => {
    expect(historyTarget(entry())).toBe('/runs/todo-3f2a91c0?view=tasks&task=build&attempt=1&step=check/unit/1')
    const anchor = { ref: 'task:todo-3f2a91c0/build', label: 'build · todo-3f2a91c0', url: '/runs/todo-3f2a91c0?view=tasks&task=build' }
    expect(historyTarget(entry({ url: '/api/runs/todo-3f2a91c0/tasks/build/attempts/1/steps/unit/1/log', anchor }))).toBe(anchor.url)
    expect(historyTarget(entry({ url: '/api?x', anchor: { ...anchor, url: '' } }))).toBeNull()
    expect(historyTarget(entry({ url: 'https://elsewhere.example/x', anchor: { ...anchor, url: '//elsewhere.example' } }))).toBeNull()
  })

  it("names the session a row belongs to: its anchor, else a link's end, with its page or its record's", () => {
    expect(historySession(entry())).toBeNull()
    expect(historySession(entry({ anchor: { ref: 'session:0123456789abcdef', label: 'session 0123456789abcdef', url: '/sessions/0123456789abcdef' } }))).toEqual({ id: '0123456789abcdef', url: '/sessions/0123456789abcdef', listed: true })
    expect(historySession(entry({ links: [{ rel: 'session_of', dir: 'out', ref: 'session:fedcba9876543210', label: 'session fedcba9876543210' }] }))).toEqual({ id: 'fedcba9876543210', url: '/history/sessions/fedcba9876543210', listed: false })
    expect(isReceipt(entry())).toBe(true)
    expect(isReceipt(entry({ kind: 'session.chat' }))).toBe(false)
  })

  it('draws a session, a receipt passed or failed, a decision and words each with its own icon', () => {
    expect(historyIcon(entry())).toBe('i-lucide-circle-x')
    expect(historyIcon(entry({ outcome: 'passed' }))).toBe('i-lucide-circle-check')
    expect(historyIcon(entry({ kind: 'session', class: 'record' }))).toBe('i-lucide-terminal')
    expect(historyIcon(entry({ kind: 'plan.withdrawn', class: 'decided' }))).toBe('i-lucide-gavel')
    expect(historyIcon(entry({ kind: 'session.chat', class: 'said', outcome: 'passed' }))).toBe('i-lucide-message-circle')
  })
})

describe('the answer grouped under its anchors (PR-7)', () => {
  it('keeps each group where its first row ranked, the rows in their order, a key seen twice once', () => {
    const t = { ref: 'task:r/build', label: 'build · r' }
    const s = { ref: 'session:0123456789abcdef', label: 'session 0123456789abcdef' }
    const a = entry({ key: 'a', anchor: t })
    const b = entry({ key: 'b', anchor: s })
    const c = entry({ key: 'c', anchor: t })
    const groups = byAnchor([a, b, c, a])
    expect(groups.map((g) => [g.anchor.ref, g.entries.map((e) => e.key)])).toEqual([
      ['task:r/build', ['a', 'c']],
      ['session:0123456789abcdef', ['b']],
    ])
    // An entry with no anchor is its own group, under its title.
    expect(byAnchor([entry({ key: 'x', title: 'x on y #1', anchor: { ref: '', label: '' } })]).map((g) => g.anchor)).toEqual([{ ref: 'x', label: 'x on y #1' }])
  })
})

describe("the index's state in words (PR-7)", () => {
  it('says nothing when it is ready, and how many sources are behind otherwise', () => {
    expect(indexingWords({ state: 'ready' })).toBe('')
    expect(indexingWords(null)).toBe('')
    expect(indexingWords({ state: 'ready', behind: 3 })).toBe('Indexing: 3 sources behind')
    expect(indexingWords({ state: 'catching_up', behind: 1 })).toBe('Indexing: 1 source behind')
    expect(indexingWords({ state: 'catching_up' })).toBe('Indexing: catching up')
    expect(indexingWords({ state: 'read_only' })).toBe('Read only: another server keeps this history')
  })
})

describe("the filters the chips write (PR-7)", () => {
  it('writes one value per filter at the end, keeps every other word in its order, and takes it out when cleared', () => {
    expect(withFilter('stub-fixed', 'class', 'checked')).toBe('stub-fixed class:checked')
    expect(withFilter('class:said stub-fixed outcome:failed', 'class', 'checked')).toBe('stub-fixed outcome:failed class:checked')
    expect(withFilter('stub-fixed class:checked', 'class', '')).toBe('stub-fixed')
    expect(withFilter('"a phrase:with colon" x', 'outcome', 'passed')).toBe('"a phrase:with colon" x outcome:passed')
    expect(withFilter('x', 'host', 'two words')).toBe('x')
    // A quoted phrase not yet closed runs to the end of the query (the server's grammar): the filter goes before it, never into it.
    const open = withFilter('"failing test', 'class', 'checked')
    expect(open).toBe('class:checked "failing test')
    expect(filterOf(open, 'class')).toBe('checked')
    expect(withFilter('stub "failing test', 'class', 'checked')).toBe('stub class:checked "failing test')
    expect(withFilter('class:said "failing', 'class', 'checked')).toBe('class:checked "failing')
    expect(withFilter('x "', 'outcome', 'passed')).toBe('x outcome:passed "')
    // A closed phrase is a word like any other: the filter goes after it.
    expect(withFilter('"failing test"', 'class', 'checked')).toBe('"failing test" class:checked')
    expect(filterOf('stub-fixed CLASS:said class:checked', 'class')).toBe('checked')
    expect(filterOf('stub-fixed', 'since')).toBe('')
  })

  it("finds this machine's name in the records of its own sessions, never a hosted one's", () => {
    expect(machineOf([entry({ host: { name: 'mac', user: 'nate', hosted: true } }), entry({ host: { name: 'lab-box' } })])).toBe('lab-box')
    expect(machineOf([entry({ host: {} })])).toBe('')
  })
})

describe("the Rejected chip and the Rejected designs question (PR-7, PR-9)", () => {
  it('write the same rejecting outcomes, from one list', () => {
    const rejected = historyQuestions().find((q) => q.id === 'rejected')!
    const chip = outcomeChips().find((c) => c.label === 'Rejected')!
    expect(chip.value).toBe(filterOf(rejected.query, 'outcome'))
    expect(chip.value.split(',')).toEqual([...REJECTING_OUTCOMES])
    expect(filterOf(rejected.query, 'kind').split(',')).toEqual([...REJECTING_KINDS])
  })
})

describe('the bound a search stopped at, in words (PR-7)', () => {
  it('says which bound: the ranked 2,000 or the scanned 10,000, and nothing for a search that read every match', () => {
    expect(cutWords(undefined)).toBe('')
    expect(cutWords('')).toBe('')
    expect(HISTORY_MAX_RANKED).toBe(2_000)
    expect(HISTORY_MAX_SCANNED).toBe(10_000)
    expect(cutWords('ranked')).toBe('only the newest 2,000 of them are ranked and shown: add a word or a filter to reach the rest')
    expect(cutWords('scanned')).toBe('only the newest 10,000 entries the words match were searched, newest first: add a word or a filter to reach older ones')
    expect(cutWords('later')).toMatch(/stopped at its bound/)
  })
})

describe("a resume's outcome when it did not answer started (PR-7, the record page's rule)", () => {
  const where = { unknown: 'its receipts say', pending: 'Its receipt says.' }
  const receipt = (state: string, code?: string) => new CommandRefused('refused', { commandId: 'c', state, code, at: '2026-11-08T00:00:00Z' } as never)
  it('says an outcome unknown when both replies were lost, or its receipt is uncertain: never a failure', () => {
    expect(resumeFailure(Object.assign(new Error('Cannot reach the server'), { status: 0, code: 'network' }), where)).toMatchObject({ outcome: 'unknown', title: 'Whether it resumed is not known', color: 'warning' })
    expect(resumeFailure(Object.assign(new Error('Cannot reach the server'), { status: 0, code: 'network' }), where).description).toMatch(/The outcome is unknown; its receipts say\.$/)
    expect(resumeFailure(receipt('uncertain'), where)).toMatchObject({ outcome: 'unknown', title: 'Whether it resumed is not known' })
  })
  it('says one still pending is being started', () => {
    expect(resumeFailure(receipt('pending'), where)).toMatchObject({ outcome: 'pending', title: 'It is still being started', description: 'Its receipt says.' })
  })
  it('says a refusal and an error did not resume, with the refusal\'s code', () => {
    expect(resumeFailure(receipt('failed', 'env_not_kept'), where)).toMatchObject({ outcome: 'refused', code: 'env_not_kept', title: 'It did not resume', color: 'warning' })
    expect(resumeFailure(Object.assign(new Error('boom'), { status: 500, code: 'internal' }), where)).toMatchObject({ outcome: 'failed', code: 'internal', title: 'It did not resume', description: 'boom', color: 'error' })
  })
})

// A hosted record says what its host did not report (an older host, a Runtime elsewhere), and never reads an unknown where as
// native (HS1 PR-12).
describe('what a host reported', () => {
  const hosted = { host: { name: 'mac', user: 'ada', hosted: true }, agent: { id: 'claude' } }
  it('says an older host reported nothing, and a server session lacks nothing', () => {
    expect(recordWhere({})).toBe('')
    expect(hostUnreported(hosted)).toEqual(['where it ran', "the agent's version", 'the repository', 'the start commit'])
    expect(hostUnreported({ host: { name: 'lab-box' }, agent: { id: 'cat' } })).toEqual([])
  })
  it('says what a host on another Runtime reported, and what a native one did', () => {
    expect(recordWhere({ where: 'vm' })).toBe('ran on vm')
    expect(hostUnreported({ ...hosted, where: 'vm', agent: { id: 'claude' } })).toEqual(["the agent's version", 'the repository', 'the start commit'])
    const native = { ...hosted, where: 'native', agent: { id: 'claude', version: '2.1.304' }, repo: '/Users/ada/app', startCommit: 'a'.repeat(40) }
    expect(recordWhere(native)).toBe('ran natively')
    expect(hostUnreported(native)).toEqual([])
  })
})

describe('what narrows a search, and what clearing takes off (#1023)', () => {
  const names: Record<string, string> = { claude: 'Claude Code' }
  const agentName = (id: string) => names[id]
  const brief = (q: string) => activeFilters(q, agentName).map((f) => [f.key, `${f.label}: ${f.value}`])

  it('lists the words first, as one, then each filter as written, in the chips\' words', () => {
    expect(brief('papaya class:record agent:claude "a phrase" since:7d')).toEqual([
      ['words', 'Words: papaya "a phrase"'],
      ['class:record', 'Kind of evidence: Records'],
      ['agent:claude', 'Agent: Claude Code'],
      ['since:7d', 'Since: A week'],
    ])
    expect(brief(`outcome:${REJECTING_OUTCOMES.join(',')} OUTCOME:failed,passed class:conversation`)).toEqual([
      [`outcome:${REJECTING_OUTCOMES.join(',')}`, 'Outcome: Rejected'],
      ['outcome:failed,passed', 'Outcome: Failed or Passed'],
      ['class:conversation', 'Kind of evidence: Conversation'],
    ])
    // A filter with no chip: its name in words, its value as written; an agent the catalog does not name, by its id.
    expect(brief('kind:session repo:conductor since:3d agent:goose until:')).toEqual([
      ['kind:session', 'Kind: session'],
      ['repo:conductor', 'Repository: conductor'],
      ['since:3d', 'Since: 3d'],
      ['agent:goose', 'Agent: goose'],
      ['until:', 'Until: no value'],
    ])
    // A filter written twice is listed twice, each its own; a name the filters do not take is a word.
    expect(brief('class:said class:said http://x').map(([k]) => k)).toEqual(['words', 'class:said', 'class:said#2'])
  })

  it('lists nothing when nothing narrows the search', () => {
    expect(activeFilters('')).toEqual([])
    expect(activeFilters('   ')).toEqual([])
    // A lone quote holds no word: nothing listed, though the box is not empty.
    expect(activeFilters('"')).toEqual([])
  })

  it("takes one off by its own removal, the rest kept in their order", () => {
    const q = 'papaya class:record agent:claude "a phrase" since:7d'
    const of = (key: string) => activeFilters(q).find((f) => f.key === key)!
    expect(withoutFilter(q, of('agent:claude'))).toBe('papaya class:record "a phrase" since:7d')
    // The words' removal takes off the text alone, every word and phrase, and leaves the filters.
    expect(withoutFilter(q, of('words'))).toBe('class:record agent:claude since:7d')
    expect(activeFilters(withoutFilter(q, of('words'))).map((f) => f.key)).toEqual(['class:record', 'agent:claude', 'since:7d'])
    // The second of two the same: only it.
    const twice = 'class:said x class:said'
    expect(withoutFilter(twice, activeFilters(twice).find((f) => f.key === 'class:said#2')!)).toBe('class:said x')
    // A lone quote goes with the words; a quote not closed runs to the end, a filter after it a word of its phrase (as the server reads it).
    expect(withoutFilter('x class:said "', activeFilters('x class:said "')[0]!)).toBe('class:said')
    expect(activeFilters('x "class:said').map((f) => f.key)).toEqual(['words'])
  })

  it('clears every filter and the words: Clear all leaves nothing narrowing the search', () => {
    expect(clearedQuery()).toBe('')
    expect(activeFilters(clearedQuery())).toEqual([])
  })
})

describe("the welcome's sessions to pick up (UX3)", () => {
  const row = (over: Partial<SessionSummary> & { id: string }): SessionSummary => ({
    name: over.id,
    kind: 'session',
    agent: { id: 'claude', session: { id: `c-${over.id}`, resumable: true } },
    host: { name: 'build-1' },
    cwd: '/home/someone/code/shop-api',
    startedAt: '2026-11-26T08:00:00Z',
    endedAt: '2026-11-26T09:00:00Z',
    ...over,
  })

  it('offers the records of this server ended or lost, resumable, of no crew, the newest of each conversation, newest end first', () => {
    const records = [
      row({ id: 'old', endedAt: '2026-11-26T09:00:00Z' }),
      row({ id: 'new', endedAt: '2026-11-26T12:00:00Z' }),
      row({ id: 'lost', endedAt: undefined, lostAt: '2026-11-26T11:00:00Z' }),
      row({ id: 'open', endedAt: undefined }),
      row({ id: 'hosted', host: { name: 'other', hosted: true } }),
      row({ id: 'member', crew: { runId: 'r1' } }),
      row({ id: 'none', agent: { id: 'claude', session: { id: 'c-none', resumable: false } } }),
      row({ id: 'shell', agent: { id: 'shell' } }),
      row({ id: 'again', agent: { id: 'claude', session: { id: 'c-new', resumable: true } }, endedAt: '2026-11-26T10:00:00Z' }),
      row({ id: 'odd', unreadable: true }),
    ]
    const { rows, total } = welcomeResumeRows(records)
    expect(rows.map((r) => r.id)).toEqual(['new', 'lost', 'old'])
    expect(total).toBe(3)
  })

  it('shows three at most, and counts them all', () => {
    const four = ['a', 'b', 'c', 'd'].map((id, i) => row({ id, endedAt: `2026-11-26T1${i}:00:00Z` }))
    const { rows, total } = welcomeResumeRows(four)
    expect(rows.map((r) => r.id)).toEqual(['d', 'c', 'b'])
    expect(total).toBe(4)
    expect(allEndedWords(total)).toBe('All 4 ended sessions')
    expect(allEndedWords(1)).toBe('All 1 ended session')
  })

  it("says a row's age in the Status rule's words, and whether its end was seen", () => {
    const now = Date.parse('2026-11-27T12:00:00Z')
    expect(endedWords({ endedAt: '2026-11-27T11:59:30Z' }, now)).toBe('ended just now')
    expect(endedWords({ endedAt: '2026-11-27T11:48:00Z' }, now)).toBe('ended 12m ago')
    expect(endedWords({ endedAt: '2026-11-27T09:00:00Z' }, now)).toBe('ended 3h ago')
    expect(endedWords({ lostAt: '2026-11-25T12:00:00Z' }, now)).toBe('ended 2d ago')
    expect(endedWords({}, now)).toBe('ended')
    expect(endNotSeen({ lostAt: '2026-11-25T12:00:00Z' })).toBe(true)
    expect(endNotSeen({ endedAt: '2026-11-25T12:00:00Z', lostAt: '2026-11-25T12:00:00Z' })).toBe(false)
  })

  // #1213: the list is the sidebar's Exited's too, given the sessions the server lists.
  it('leaves out a conversation that runs again, and offers the next ended one in its place', () => {
    const four = ['a', 'b', 'c', 'd'].map((id, i) => row({ id, endedAt: `2026-11-26T1${i}:00:00Z` }))
    const running = { id: 'z', agentId: 'claude', status: 'running', resumedFrom: 'd' }
    expect(welcomeResumeRows(four, [running]).rows.map((r) => r.id)).toEqual(['c', 'b', 'a'])
    expect(welcomeResumeRows(four, [running]).total).toBe(3)
    // By the conversation it holds; an ended session holds nothing; another agent's conversation of that id is not it.
    expect(runsAgain(four[1]!, [{ id: 'y', agentId: 'claude', status: 'starting', agentSession: { id: 'c-b' } }])).toBe(true)
    expect(runsAgain(four[1]!, [{ id: 'y', agentId: 'claude', status: 'stopped', agentSession: { id: 'c-b' } }])).toBe(false)
    expect(runsAgain(four[1]!, [{ id: 'y', agentId: 'codex', status: 'running', agentSession: { id: 'c-b' } }])).toBe(false)
    // The newest of the conversation is the one judged: an older record of it never comes up in its place.
    const older = row({ id: 'older', agent: { id: 'claude', session: { id: 'c-d', resumable: true } }, endedAt: '2026-11-26T08:00:00Z' })
    expect(welcomeResumeRows([...four, older], [running]).rows.map((r) => r.id)).toEqual(['c', 'b', 'a'])
  })
})

describe('Resume all (#1213)', () => {
  const row = (id: string, lost = false): SessionSummary => ({
    id,
    name: `name ${id}`,
    kind: 'session',
    agent: { id: 'claude', session: { id: `c-${id}`, resumable: true } },
    host: { name: 'studio' },
    cwd: '/home/ada/code/shop-api',
    startedAt: '2026-11-30T08:00:00Z',
    ...(lost ? { lostAt: '2026-11-30T09:00:00Z' } : { endedAt: '2026-11-30T09:00:00Z' }),
  })

  it('shows with two or more rows that have a plain Resume, and leaves out an end not seen', () => {
    expect(resumeAllShown([row('a'), row('b')])).toBe(true)
    expect(resumeAllShown([row('a'), row('b', true)])).toBe(false)
    expect(resumeAllShown([row('a', true), row('b', true), row('c', true)])).toBe(false)
    expect(resumeAllRows([row('a'), row('b', true), row('c')]).map((r) => r.id)).toEqual(['a', 'c'])
  })

  it('asks one question in its words, and says one line after', () => {
    expect(resumeAskWords([row('a')])).toBe('Resume name a?')
    expect(resumeAskWords([row('a'), row('c')])).toBe('Resume 2 sessions?')
    expect(resumedWords([row('a'), row('c')])).toBe('2 sessions resumed')
    expect(resumedWords([row('a')])).toBe('name a resumed')
    expect(resumedWords([])).toBe('')
  })

  it('resumes each in turn; one refused in the middle stays, the rest start', async () => {
    const asked: string[] = []
    const ends: Record<string, 'started' | 'refused' | 'record'> = { a: 'started', b: 'refused', c: 'started' }
    const { started, left } = await resumeEach([row('a'), row('b'), row('c')], async (r) => {
      asked.push(r.id)
      return ends[r.id]!
    })
    expect(asked).toEqual(['a', 'b', 'c'])
    expect(started.map((r) => r.id)).toEqual(['a', 'c'])
    expect(left.map((r) => r.id)).toEqual(['b'])
    // A resume that throws is one more left listed, never the end of the batch.
    const thrown = await resumeEach([row('a'), row('b')], async (r) => {
      if (r.id === 'a') throw new Error('gone')
      return 'started'
    })
    expect(thrown.started.map((r) => r.id)).toEqual(['b'])
    expect(thrown.left.map((r) => r.id)).toEqual(['a'])
  })
})
