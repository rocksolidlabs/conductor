import { describe, expect, it } from 'vitest'
import { InboxActs, RecheckRefused, sendRecheck, sessionFor, startRefused, taskMovedOn, type ActSends, type ActsFeedback, type MovedOnReads, type SessionKnown } from './useInboxActs'
import { InboxLive, type InboxReads, type InboxState } from './useInbox'
import { ReplyError } from '~/utils/reply'
import { ApiError } from './useApi'
import { CommandRefused } from '~/utils/tasks'
import { stepsFinal, trackKey, UNCONFIRMED, unknownWords, type DeliveryStep, type InboxAction, type InboxItem, type RecentEntry, type StepState } from '~/utils/inbox'
import type { AnswerOutcome } from './useQuickReply'

// Every send of the decision page has one outcome, of four (#647, review round 2): sent, confirmed by a receipt, refused by a
// receipt, unknown. A lost reply is unknown, never a refusal; what the steps say past the send is the server's track's, read before
// and after the receipt commits; an explicit refusal ends the steps whatever the track says of the item; the session's kind is known
// before an answer goes; and an action's feedback is its item's alone.

const steps = (...states: StepState[]): DeliveryStep[] => (['available', 'recorded', 'validated', 'resumed'] as const).map((step, i) => ({ step, state: states[i]!, words: `${step} ${states[i]}` }))
const stateOf = (s: DeliveryStep[] | undefined) => s?.map((x) => x.state)
const settle = () => new Promise((r) => setTimeout(r, 0))

/** A server whose tracks the test sets, by receipt: what each read of an action's steps answers now. */
function fakeServer() {
  const tracks = new Map<string, DeliveryStep[]>()
  const reads: InboxReads = {
    list: () => Promise.resolve({ items: [], total: 0, at: '' }),
    track: (e) => Promise.resolve({ ref: e.ref, receipt: e.receipt, steps: tracks.get(e.receipt) ?? steps('done', 'unknown', 'unknown', 'unknown') }),
  }
  return { tracks, reads }
}

/** A send the test settles: held until it is let go with a value or a failure. */
function held<T>() {
  let done!: (v: T) => void
  let fail!: (e: unknown) => void
  const p = new Promise<T>((resolve, reject) => {
    done = resolve
    fail = reject
  })
  return { p, done, fail }
}

const question = (ref = 'question:s1/q1'): { it: InboxItem; a: InboxAction } => ({
  it: { ref, subject: ref, kind: 'question', since: '', title: 'asked', brief: '', briefBy: 'conductor', question: 'Which?', answerer: 'you', revision: 'q1', blocking: { words: '', refs: [] }, actions: [], recommended: -1 },
  a: { name: 'answer', label: 'Postgres', input: '1', expect: ref.slice(ref.lastIndexOf('/') + 1), scope: '', route: '/ws/sessions/s1' },
})
const task: { it: InboxItem; a: InboxAction } = {
  it: { ref: 'task:r1/build', subject: 'task:r1/build', kind: 'task', since: '', title: 'build failed', brief: '', briefBy: 'conductor', question: '', answerer: 'you', revision: '7', blocking: { words: '', refs: [] }, actions: [], recommended: -1 },
  a: { name: 'retry', label: 'Retry', expect: '7', scope: '', route: '/api/runs/r1/tasks/build/retry' },
}
// Check again of a continuation's task: its route is the candidate's own run (r0), its steps the item's (r1).
const recheck: { it: InboxItem; a: InboxAction } = {
  it: task.it,
  a: { name: 'recheck', label: 'Check again', expect: '7', scope: "Checks attempt 3 of run r0's commit 0123456789ab again", route: 'POST /api/runs/r0/tasks/build/recheck', attempt: 3, commit: '0123456789abcdef0123456789abcdef01234567' },
}
const plan: { it: InboxItem; a: InboxAction } = {
  it: { ref: 'plan:DEC-1/1', subject: 'plan:DEC-1/1', kind: 'plan', since: '', title: 'its plan', brief: '', briefBy: 'conductor', question: '', answerer: 'you', revision: '3', blocking: { words: '', refs: [] }, actions: [], recommended: -1 },
  a: { name: 'approve', label: 'Approve', expect: '3', scope: '', route: '/api/dispatch/plans/pl-1/approve' },
}

/** The page's sends, each a held promise the test settles, with what each was called with. */
function sendsOf(o: { listed?: SessionKnown[]; read?: (id: string) => Promise<SessionKnown> } = {}) {
  const calls: { answer: Array<{ s: SessionKnown; reqId: string; what?: { input: string } | { text: string } }>; command: string[]; recheck: Array<{ run: string; task: string; attempt: number; commit: string; expectedRevision?: number; commandId: string }>; plan: string[]; stop: string[] } = {
    answer: [],
    command: [],
    recheck: [],
    plan: [],
    stop: [],
  }
  let next: ReturnType<typeof held<unknown>> = held()
  const sends: ActSends = {
    session: (id) => sessionFor(o.listed ?? [{ id: 's1', kind: 'server', name: 'one' }], id, o.read ?? (() => Promise.reject(new Error('no such session')))),
    answer: (s, what, x) => {
      calls.answer.push({ s, reqId: x.reqId, what })
      return next.p as Promise<AnswerOutcome>
    },
    command: (_run, _task, _name, x) => {
      calls.command.push(x.commandId)
      return next.p
    },
    recheck: (run, task, x) => {
      calls.recheck.push({ run, task, ...x })
      return next.p
    },
    plan: (_a, _id, x) => {
      calls.plan.push(x.opId)
      return next.p
    },
    stop: (run) => {
      calls.stop.push(run)
      return next.p
    },
    comment: () => next.p,
    movedOn: () => Promise.resolve('The run moved on. Nothing was done.'),
  }
  return {
    sends,
    calls,
    /** The next send's reply, held until settled. */
    hold: () => (next = held()),
    get reply() {
      return next
    },
  }
}

/** The page: its live inbox tracking (its first read answered), its sends and its feedback. */
async function page(o: Parameters<typeof sendsOf>[0] = {}) {
  const srv = fakeServer()
  let state: InboxState | null = null
  const l = new InboxLive()
  l.attach(srv.reads, { apply: (s) => (state = s) })
  const stop = l.track()
  const s = sendsOf(o)
  let feedback: ActsFeedback = {}
  let n = 0
  const acts = new InboxActs(l, s.sends, (f) => (feedback = f), { request: () => `d${++n}`, command: () => `c${++n}` })
  await l.changed()
  const entry = (ref: string) => state!.recent.find((e) => e.ref === ref)!
  return { srv, l, s, acts, stop, state: () => state!, feedback: () => feedback, entry, track: (e: RecentEntry) => state!.tracks[trackKey(e)] }
}

/** The three paths, each with its track before the receipt commits and after, by outcome. */
const paths = [
  {
    name: 'an answer',
    item: question(),
    receipt: (_e: RecentEntry) => 'q1',
    before: steps('done', 'waiting', 'waiting', 'waiting'),
    taken: steps('done', 'done', 'done', 'waiting'),
    refusedTrack: steps('done', 'refused', 'refused', 'not_applicable'),
    confirm: 'taken',
    refusal: new ReplyError('question_answered', 'this question was already answered by Nate: nothing was sent'),
  },
  {
    name: "a task's command",
    item: task,
    receipt: (e: RecentEntry) => e.receipt,
    before: steps('done', 'unknown', 'unknown', 'unknown'),
    taken: steps('done', 'done', 'waiting', 'waiting'),
    refusedTrack: steps('done', 'done', 'refused', 'not_applicable'),
    confirm: undefined,
    refusal: new CommandRefused('the run moved on', { status: 'failed', refusal: 'stale_revision' } as never),
  },
  {
    name: 'a Check again',
    item: recheck,
    receipt: (e: RecentEntry) => e.receipt,
    before: steps('done', 'unknown', 'unknown', 'unknown'),
    taken: steps('done', 'done', 'done', 'done'),
    refusedTrack: steps('done', 'done', 'refused', 'not_applicable'),
    confirm: undefined,
    refusal: new CommandRefused("the candidate is no longer the task's standing one: attempt 4 failed since, at 0123456789ab: check that one again", {
      status: 'failed',
      refusal: 'stale_candidate',
    } as never),
  },
  {
    name: "a plan's approval",
    item: plan,
    receipt: (e: RecentEntry) => e.receipt,
    before: steps('done', 'unknown', 'unknown', 'unknown'),
    taken: steps('done', 'done', 'done', 'not_applicable'),
    // A refused approval's receipt names no revision: the server cannot say whose it was.
    refusedTrack: steps('done', 'unknown', 'unknown', 'unknown'),
    confirm: undefined,
    refusal: new CommandRefused('the revision moved on', { status: 'failed', refusal: 'stale_revision' } as never),
  },
]

describe('every send of the decision page', () => {
  for (const p of paths) {
    describe(p.name, () => {
      it('whose reply is lost is unknown, never refused, with the track read before the receipt commits; the next read finds it taken', async () => {
        const pg = await page()
        pg.s.hold()
        const out = pg.acts.act(p.item.it, p.item.a)
        await settle()
        const e = pg.entry(p.item.it.ref)
        pg.srv.tracks.set(p.receipt(e), p.before)
        pg.s.reply.fail(p.name === 'an answer' ? new ReplyError('closed', 'the connection closed first') : Object.assign(new TypeError('Failed to fetch'), { status: 0 }))
        expect(await out).toEqual({ how: 'unconfirmed' })
        expect(pg.entry(p.item.it.ref).outcome).toBe(UNCONFIRMED)
        expect(pg.feedback()[p.item.it.ref]).toMatchObject({ busy: '', words: '', unknown: '' })
        expect(stateOf(pg.track(e))).not.toContain('refused')
        expect(stepsFinal(pg.track(e))).toBe(false)
        expect(unknownWords(pg.entry(p.item.it.ref), pg.track(e), false)).not.toBe('')
        // It was taken after all: the next read of the list reads its track again, and the steps say so; nothing was sent again.
        pg.srv.tracks.set(p.receipt(e), p.taken)
        await pg.l.changed()
        expect(stateOf(pg.track(e))).toEqual(stateOf(p.taken))
        expect(unknownWords(pg.entry(p.item.it.ref), pg.track(e), false)).toBe('')
        expect(pg.s.calls.answer.length + pg.s.calls.command.length + pg.s.calls.recheck.length + pg.s.calls.plan.length).toBe(1)
      })

      it('refused by its receipt is refused with its words, the steps ended there, read before or after the refusal commits', async () => {
        for (const read of ['before', 'after'] as const) {
          const pg = await page()
          pg.s.hold()
          const out = pg.acts.act(p.item.it, p.item.a)
          await settle()
          const e = pg.entry(p.item.it.ref)
          pg.srv.tracks.set(p.receipt(e), read === 'before' ? p.before : p.refusedTrack)
          pg.s.reply.fail(p.refusal)
          const came = await out
          expect(came?.how).toBe('refused')
          expect(pg.entry(p.item.it.ref).outcome).toMatch(/^refused: /)
          expect(pg.feedback()[p.item.it.ref]!.words).not.toBe('')
          expect(pg.track(e)!.find((x) => x.step === 'validated')!.state).toBe('refused')
          expect(pg.track(e)!.find((x) => x.step === 'resumed')!.state).toBe('not_applicable')
          expect(stepsFinal(pg.track(e))).toBe(true)
        }
      })

      it('confirmed by its receipt fills nothing the server can know: the track says recorded and validated, before and after the commit', async () => {
        const pg = await page()
        pg.s.hold()
        const out = pg.acts.act(p.item.it, p.item.a)
        await settle()
        const e = pg.entry(p.item.it.ref)
        pg.srv.tracks.set(p.receipt(e), p.before)
        pg.s.reply.done(p.confirm)
        expect(await out).toEqual({ how: 'confirmed' })
        expect(pg.entry(p.item.it.ref).outcome).toBe('accepted')
        expect(pg.feedback()[p.item.it.ref]).toMatchObject({ busy: '', words: '' })
        // Before the commit: as the server said it, nothing made up from the reply.
        expect(stateOf(pg.track(e))).toEqual(stateOf(p.before))
        expect(stepsFinal(pg.track(e))).toBe(false)
        expect(unknownWords(pg.entry(p.item.it.ref), pg.track(e), false)).toBe('')
        pg.srv.tracks.set(p.receipt(e), p.taken)
        await pg.l.changed()
        expect(stateOf(pg.track(e))).toEqual(stateOf(p.taken))
      })
    })
  }
})

describe('a Check again (#713)', () => {
  it("names its candidate to the candidate's run's route at the run's revision, its steps kept under the item's ref", async () => {
    const pg = await page()
    pg.s.hold()
    const out = pg.acts.act(recheck.it, recheck.a)
    await settle()
    expect(pg.s.calls.recheck).toEqual([{ run: 'r0', task: 'build', attempt: 3, commit: recheck.a.commit, expectedRevision: 7, commandId: pg.entry(recheck.it.ref).receipt }])
    expect(pg.s.calls.command).toEqual([])
    expect(pg.entry(recheck.it.ref)).toMatchObject({ ref: 'task:r1/build', label: 'Check again' })
    pg.s.reply.done(undefined)
    expect(await out).toEqual({ how: 'confirmed' })
  })

  it('whose candidate no longer stands is refused in the words that say what stands now, shown where a refused command is', async () => {
    const pg = await page()
    pg.s.hold()
    const out = pg.acts.act(recheck.it, recheck.a)
    await settle()
    pg.s.reply.fail(paths.find((p) => p.name === 'a Check again')!.refusal)
    expect(await out).toMatchObject({ how: 'refused' })
    expect(pg.feedback()[recheck.it.ref]!.words).toContain('attempt 4 failed since, at 0123456789ab: check that one again')
    expect(pg.entry(recheck.it.ref).outcome).toContain('attempt 4 failed since')
  })

  it('that names no candidate sends nothing', async () => {
    const pg = await page()
    expect(await pg.acts.act(recheck.it, { ...recheck.a, attempt: undefined })).toBeNull()
    expect(pg.s.calls.recheck).toEqual([])
  })
  describe('refused because the run moved on, says what stands now (review round 2)', () => {
    const commit = '0123456789abcdef0123456789abcdef01234567'
    const offer = (run: string, attempt: number): InboxAction => ({ ...recheck.a, route: `POST /api/runs/${run}/tasks/build/recheck`, attempt, commit })
    /** Runs by id (each with the run that continued it) and items by ref, recording the refs read. */
    function reads(runs: Record<string, { resumedBy?: string; revision: number; state: string }>, items: Record<string, InboxAction[]>) {
      const asked: { runs: string[]; items: string[] } = { runs: [], items: [] }
      const read: MovedOnReads = {
        run: (id) => {
          asked.runs.push(id)
          const r = runs[id]
          return Promise.resolve(r ? { resumedBy: r.resumedBy, managed: { revision: r.revision }, tasks: [{ id: 'build', state: r.state }] as never } : null)
        },
        item: (ref) => {
          asked.items.push(ref)
          return Promise.resolve(items[ref] ? { actions: items[ref]! } : null)
        },
      }
      return { read, asked }
    }

    it('in the run continued since the item was read: the candidate the run the route refused it in offers, read there alone', async () => {
      // r1 was continued as r2, r2 as r3, ...: the route walked the chain (the server's walk, which has no cap) to r70, the newest
      // when it read it, and its refusal names r70. The page reads r70 and its item, and follows no continuation itself.
      const { read, asked } = reads({ r1: { resumedBy: 'r2', revision: 9, state: 'failed' }, r70: { revision: 3, state: 'failed' } }, { 'task:r1/build': [], 'task:r70/build': [offer('r70', 4)] })
      const words = await taskMovedOn(recheck.it, recheck.a, read, 'r70')
      expect(words).toBe(
        'The run moved on (continued as run r70, at revision 3 now; the choice was read in run r1 at revision 7): build is failed now; the candidate that stands is attempt 4 at 0123456789ab, which Check again offers now. Nothing was done.',
      )
      expect(words).not.toContain('no candidate stands')
      expect(asked).toEqual({ runs: ['r70'], items: ['task:r70/build'] })
    })

    it('in the run not continued: its own item read again', async () => {
      const { read, asked } = reads({ r1: { revision: 9, state: 'failed' } }, { 'task:r1/build': [offer('r0', 4)] })
      expect(await taskMovedOn(recheck.it, recheck.a, read, 'r1')).toBe(
        'The run moved on (revision 9 now, the choice was read at 7): build is failed now; the candidate that stands is attempt 4 at 0123456789ab, which Check again offers now. Nothing was done.',
      )
      expect(asked).toEqual({ runs: ['r1'], items: ['task:r1/build'] })
    })

    it('that names no run, in a run continued since, fails closed: the newest run is named as the place to look, never "no candidate"', async () => {
      // A chain longer than any page would walk (100 runs): the page walks none of it, and says it does not.
      const chain = Object.fromEntries(Array.from({ length: 100 }, (_, i) => [`r${i + 1}`, { resumedBy: i < 99 ? `r${i + 2}` : undefined, revision: 9, state: 'failed' }]))
      const { read, asked } = reads(chain, { 'task:r1/build': [], 'task:r100/build': [offer('r100', 4)] })
      const words = await taskMovedOn(recheck.it, recheck.a, read)
      expect(words).toBe(
        "The run moved on (run r1 was continued as run r2; the choice was read at revision 7): build is failed now; this page does not follow the run's continuations: open the newest run of its chain for the candidate that stands. Nothing was done.",
      )
      expect(words).not.toContain('no candidate stands')
      expect(asked).toEqual({ runs: ['r1'], items: [] })
    })

    it('in the run the route refused it in, continued again since: fails closed the same way', async () => {
      const { read, asked } = reads({ r70: { resumedBy: 'r71', revision: 4, state: 'failed' } }, { 'task:r70/build': [] })
      expect(await taskMovedOn(recheck.it, recheck.a, read, 'r70')).toContain('run r70 was continued as run r71')
      expect(asked).toEqual({ runs: ['r70'], items: [] })
    })

    it("reaches the words with the run its refusal names, through the page's send", async () => {
      const at: Array<string | undefined> = []
      const pg = await page()
      pg.s.sends.movedOn = (_it, _a, run) => (at.push(run), Promise.resolve('moved on'))
      pg.s.hold()
      const out = pg.acts.act(recheck.it, recheck.a)
      await settle()
      pg.s.reply.fail(new RecheckRefused(new CommandRefused('the run moved on', { status: 'failed', refusal: 'stale_revision' } as never), 'r70'))
      expect(await out).toEqual({ how: 'refused', words: 'moved on' })
      expect(pg.feedback()[recheck.it.ref]!.words).toBe('Moved on')
      expect(at).toEqual(['r70'])
    })

    it("is sent so that a refusal keeps the run the route names (the 409's run)", async () => {
      const receipt = { commandId: 'c1', intent: 'recheck', revision: 3, status: 'failed', refusal: 'stale_revision', error: 'the run moved on' } as const
      const e = await sendRecheck(() => Promise.reject(Object.assign(new Error('409'), { status: 409, body: { receipt, run: 'r70' } })), {}).catch((x: unknown) => x)
      expect(e).toBeInstanceOf(RecheckRefused)
      expect(e).toMatchObject({ run: 'r70', receipt, message: 'the run moved on' })
      // One without the run is the plain refusal: the words then fail closed (above).
      const plain = await sendRecheck(() => Promise.reject(Object.assign(new Error('409'), { status: 409, body: { receipt } })), {}).catch((x: unknown) => x)
      expect(plain).toBeInstanceOf(CommandRefused)
      expect(plain).not.toBeInstanceOf(RecheckRefused)
    })

    it("of a retry is not followed forward: the retry's route is its own run's", async () => {
      const { read, asked } = reads({ r1: { resumedBy: 'r2', revision: 9, state: 'failed' } }, {})
      expect(await taskMovedOn(task.it, task.a, read)).toBe('The run moved on (revision 9 now, the choice was read at 7): build is failed now. Nothing was done.')
      expect(asked).toEqual({ runs: ['r1'], items: [] })
    })
  })
})

describe('a check that asks: Stop', () => {
  const a: InboxAction = { name: 'stop', label: 'Stop', expect: '7', scope: '', route: 'POST /api/runs/r1/stop' }

  it("stops the item's run, with no receipt to keep", async () => {
    const p = await page()
    const out = p.acts.act(task.it, a)
    expect(p.feedback()[task.it.ref]!.busy).toBe('Stop')
    p.s.reply.done({})
    expect(await out).toEqual({ how: 'confirmed' })
    expect(p.s.calls.stop).toEqual(['r1'])
    expect(p.state().recent).toEqual([])
    p.stop()
  })

  it('says a refusal in its words, and a reply that never came as not known', async () => {
    const p = await page()
    const refused = p.acts.act(task.it, a)
    p.s.reply.fail(new ApiError(404, 'not_found', 'no such run'))
    expect(await refused).toMatchObject({ how: 'refused' })
    expect(p.feedback()[task.it.ref]).toMatchObject({ words: 'Not stopped: no such run', unknown: '' })
    p.s.hold()
    const lost = p.acts.act(task.it, a)
    p.s.reply.fail(new TypeError('Failed to fetch'))
    expect(await lost).toMatchObject({ how: 'unconfirmed' })
    expect(p.feedback()[task.it.ref]).toMatchObject({ words: '', unknown: expect.stringContaining('whether the run stopped') })
    p.stop()
  })
})

describe("an answer's choice", () => {
  it("goes by the session's way: its keys to a session in its terminal, its words to a chat as the person's answer", async () => {
    const pg = await page({ listed: [{ id: 's1', kind: 'server', name: 'one' }, { id: 'c1', kind: 'server', name: 'chat', way: 'protocol' }] })
    pg.s.hold()
    const t = question('question:s1/q1')
    const out = pg.acts.act(t.it, t.a)
    await settle()
    pg.s.reply.done('taken')
    await out
    pg.s.hold()
    const c = question('question:c1/q2')
    const chat = pg.acts.act(c.it, c.a)
    await settle()
    pg.s.reply.done('taken')
    await chat
    expect(pg.s.calls.answer.map((x) => [x.s.id, x.what])).toEqual([
      ['s1', { input: '1' }],
      ['c1', { text: 'Postgres' }],
    ])
  })
})

describe("an answer's session", () => {
  it('is known before anything is sent: a session the item names before the stream lists it is read, and its answer goes as a hosted one', async () => {
    let read!: (s: SessionKnown) => void
    const pg = await page({ listed: [], read: () => new Promise((r) => (read = r)) })
    pg.s.hold()
    const q = question('question:h1/q9')
    const out = pg.acts.act(q.it, q.a)
    await settle()
    // The kind not known yet: nothing sent, nothing kept as sent.
    expect(pg.s.calls.answer).toEqual([])
    expect(pg.state().recent).toEqual([])
    expect(pg.acts.pending(q.it.ref)).toBe(true)
    read({ id: 'h1', kind: 'hosted', name: 'on the laptop' })
    await settle()
    expect(pg.s.calls.answer.map((c) => c.s.kind)).toEqual(['hosted'])
    pg.s.reply.done('taken')
    expect(await out).toEqual({ how: 'confirmed' })
  })

  it('that cannot be known sends nothing and keeps no action, and says why', async () => {
    const pg = await page({ listed: [] })
    const q = question('question:gone/q1')
    expect((await pg.acts.act(q.it, q.a))?.how).toBe('not_sent')
    expect(pg.s.calls.answer).toEqual([])
    expect(pg.state().recent).toEqual([])
    expect(pg.feedback()[q.it.ref]!.words).toContain('Not sent')
  })

  it("is the stream's listing when it holds the session, read by its id otherwise", async () => {
    const listed: SessionKnown[] = [{ id: 's1', kind: 'hosted', name: 'a' }]
    expect(await sessionFor(listed, 's1', () => Promise.reject(new Error('not read')))).toEqual(listed[0])
    expect(await sessionFor([], 's2', (id) => Promise.resolve({ id, kind: 'server', name: 'b' }))).toEqual({ id: 's2', kind: 'server', name: 'b' })
    expect(await sessionFor([], 's3', () => Promise.reject(new Error('404')))).toBeNull()
  })
})

describe('a question kept to show again', () => {
  it("that refuses an answer has it refused, its steps ended, whatever its track's waiting says, and says where it can be answered", async () => {
    const pg = await page()
    pg.s.hold()
    const q = question()
    const out = pg.acts.act(q.it, q.a)
    await settle()
    const e = pg.entry(q.it.ref)
    // The kept question's track (questionSteps): set aside, recorded and validated waiting.
    const kept = steps('done', 'waiting', 'waiting', 'waiting').map((s) => (s.step === 'available' ? s : { ...s, words: "set aside: the session keeps it to show again when the agent's turn is done or the held turn ends" }))
    pg.srv.tracks.set('q1', kept)
    pg.s.reply.fail(new ReplyError('question_answered', 'this question was already answered: nothing was sent'))
    expect((await out)?.how).toBe('refused')
    expect(stateOf(pg.track(e))).toEqual(['done', 'refused', 'refused', 'not_applicable'])
    expect(pg.track(e)![1]!.words).toContain('this question was already answered')
    expect(stepsFinal(pg.track(e))).toBe(true)
    const words = pg.feedback()[q.it.ref]!.words
    expect(words).toContain('This question was already answered: nothing was sent. The question still waits (set aside')
    expect(words).toContain("the session's terminal")
  })
})

describe("an action's feedback", () => {
  it("is its item's alone: B opened while A's send is out shows nothing of it, then or once A is refused", async () => {
    const pg = await page()
    pg.s.hold()
    const a = question('question:s1/qa')
    const outA = pg.acts.act(a.it, a.a)
    await settle()
    const sentA = pg.s.reply
    expect(pg.acts.pending(a.it.ref)).toBe(true)
    // A second press on A while it is out does nothing.
    expect(await pg.acts.act(a.it, a.a)).toBeNull()
    // B, opened meanwhile, is free: nothing of A's on it.
    const b = plan
    expect(pg.acts.pending(b.it.ref)).toBe(false)
    expect(pg.feedback()[b.it.ref]).toBeUndefined()
    sentA.fail(new ReplyError('question_answered', 'this question was already answered by Nate: nothing was sent'))
    await outA
    expect(pg.feedback()[b.it.ref]).toBeUndefined()
    expect(pg.feedback()[a.it.ref]!.words).toContain('answered by Nate')
  })

  it("is the item's latest action's: an earlier action's late outcome never writes over the one taken after it", async () => {
    const pg = await page()
    pg.s.hold()
    const out1 = pg.acts.comment(task.it, 'DEC-1', 'first')
    await settle()
    const first = pg.s.reply
    first.fail(new CommandRefused('closed ticket', { status: 'failed', refusal: 'closed' } as never))
    await out1
    expect(pg.feedback()[task.it.ref]!.words).toContain('Not commented')
    // The command after it is out, and the feedback is the command's: the comment's words went with it.
    pg.s.hold()
    const out2 = pg.acts.act(task.it, task.a)
    await settle()
    expect(pg.feedback()[task.it.ref]).toMatchObject({ busy: 'Retry', words: '' })
    pg.s.reply.done(undefined)
    await out2
    expect(pg.feedback()[task.it.ref]).toMatchObject({ busy: '', words: '' })
  })
})

// Approve and start (#1358): one press, one operation, and a start the server refused says why.
describe('a plan started from Needs you', () => {
  const start: InboxAction = { name: 'start', label: 'Approve and start', expect: '3', ticketRev: 5, scope: '', route: 'POST /api/dispatch/plans/pl-1/start' }

  it('is one operation of the plan, sent once', async () => {
    const pg = await page()
    pg.s.hold()
    const out = pg.acts.act(plan.it, start)
    await settle()
    pg.s.reply.done(undefined)
    expect(await out).toEqual({ how: 'confirmed' })
    expect(pg.s.calls.plan).toHaveLength(1)
  })

  it('says why a run could not start, and that the plan stays with its Start', async () => {
    const pg = await page()
    pg.s.hold()
    const out = pg.acts.act(plan.it, start)
    await settle()
    let refusal: unknown
    try {
      startRefused(new ApiError(409, 'launch_failed', 'claude is not installed', {}, { receipt: { opId: 'c1', intent: 'ticket.launch', status: 'done' }, launch: null }))
    } catch (e) {
      refusal = e
    }
    pg.s.reply.fail(refusal)
    expect(await out).toEqual({ how: 'refused', words: 'the run could not start: claude is not installed. The plan is approved and stays here: Start tries again' })
    expect(pg.feedback()[plan.it.ref]!.words).toBe('The run could not start: claude is not installed. The plan is approved and stays here: Start tries again')
  })

  it('reads a refusal with no receipt as a refusal, and a failure of the server as unknown', () => {
    const thrown = (e: unknown) => {
      try {
        startRefused(e)
      } catch (x) {
        return x
      }
    }
    expect(thrown(new ApiError(409, 'stale_plan', "the agent claude's command changed: revise it"))).toMatchObject({ message: "the agent claude's command changed: revise it", receipt: { refusal: 'stale_plan' } })
    expect(thrown(new ApiError(409, 'managed_off', 'crews with tasks are off'))).toBeInstanceOf(CommandRefused)
    const gone = new ApiError(500, 'store_failed', 'could not read')
    expect(thrown(gone)).toBe(gone)
    // The server launches nothing now, and said so before anything was approved or kept: a refusal with its reason.
    expect(thrown(new ApiError(503, 'ledger_unavailable', 'the ledger could not be opened; see the server\'s log'))).toMatchObject({
      message: "the run cannot start now: the ledger could not be opened; see the server's log",
      receipt: { refusal: 'ledger_unavailable' },
    })
    // A launch still pending answers the same code with its launch: not confirmed, as before.
    const pending = new ApiError(503, 'ledger_unavailable', 'the launch is still being started: send it again', {}, { receipt: { opId: 'c1' }, launch: { id: 'l1', state: 'pending' } })
    expect(thrown(pending)).toBe(pending)
    const lost = Object.assign(new TypeError('Failed to fetch'), { status: 0 })
    expect(thrown(lost)).toBe(lost)
  })
})
