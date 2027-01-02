import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import { commandLine, commandsOf, commandText, doneLines, nextPart, PLAN_COMMANDS, planConstraints, planEdits, planningWords, planOf, planPhase, planProblem, rulesTicket, splitParts, type PlanDraft } from './ticketPlan'

const draft: PlanDraft = {
  kind: 'draft_plan/1',
  ticket: 'ticket:CND-1',
  acceptance: '- A page is served in its own locale.\n- No new dependency.',
  leftOut: 'The file format.',
  approach: 'Key by locale in `cache/key.go`.',
  questions: ['Is a page with no locale cached?', 'And an old one?'],
  setup: [{ id: 'deps', argv: ['npm', 'ci'] }],
  builds: [{ id: 'compile', argv: ['go', 'build', './...'] }],
  checks: [{ id: 'test', argv: ['go', 'test', './cache/...'] }, { id: 'odd', argv: ['sh', `it's "both" here`] }],
}

describe('the done lines', () => {
  it("keeps a person's own word for word and adds only what they lack", () => {
    const own = '* It is fast.  \n1. no new dependency\n'
    expect(doneLines(own, draft.acceptance!)).toBe(`${own}- A page is served in its own locale.`)
    expect(doneLines('It is fast.', '- It is small.')).toBe('It is fast.\n- It is small.')
    expect(doneLines('It is fast.', '')).toBe('It is fast.')
    expect(doneLines('  \n', '- It is small.')).toBe('- It is small.')
  })
})

describe('the commands', () => {
  it('reads one command a line into its words, never a shell line', () => {
    expect(commandsOf('go test ./...\n\n  npm run "type check" \nmake a && make b', 'check', [])).toEqual([
      { id: 'check-1', argv: ['go', 'test', './...'] },
      { id: 'check-2', argv: ['npm', 'run', 'type check'] },
      { id: 'check-3', argv: ['make', 'a', '&&', 'make', 'b'] },
    ])
  })
  it('writes a word that a shell would read otherwise so that the box reads it back, in any project', () => {
    const e = planEdits(draft, '')
    const all = [
      ['find', '.', '-name', '*.php', '-exec', 'php', '-l', '{}', ';'],
      ['cd', 'app', '&&', 'mvn', '-Dtest=A|B', 'test'],
      ['grep', '-c', '|', 'table.md'],
      ['ruby', '-e', 'puts "a"', '--x="y"'],
      ['mix', 'test', '--only', "it's"],
      ['cd', 'a&b', '&&', 'rake'],
      ...['\\(', '\\)', '\\;', '\\!'].map((w) => ['rg', '-q', w, 'lib']),
    ]
    for (const argv of all) {
      const line = commandLine({ argv })
      expect(commandsOf(line, 'check', [])[0]!.argv, line).toEqual(argv)
      expect(planProblem({ ...e, checks: line }, draft), line).toBe('')
    }
    expect(commandLine({ argv: all[1]! })).toBe('cd app && mvn "-Dtest=A|B" test')
    const typed = String.raw`find src \( -name '*.php' -o -name '*.inc' \) -exec php -l {} \;`
    expect(planProblem({ ...e, checks: typed }, draft)).toBe('')
    expect(commandsOf(typed, 'check', [])[0]!.argv).toEqual(['find', 'src', '(', '-name', '*.php', '-o', '-name', '*.inc', ')', '-exec', 'php', '-l', '{}', ';'])
    // In quotes a backslash is the command's own: the shell that is asked for reads it.
    const script = String.raw`find . \( -name a.rb -o -name b.rb \) -exec ruby {} \;`
    expect(planProblem({ ...e, checks: `cd "my app" && sh -c "${script}"` }, draft)).toBe('')
    expect(commandsOf(`cd "my app" && sh -c "${script}"`, 'check', [])[0]!.argv).toEqual(['cd', 'my app', '&&', 'sh', '-c', script])
  })
  it("keeps the draft's own id and words where its line was left as it was, each id once", () => {
    const text = commandText(draft.checks)
    expect(commandsOf(text, 'check', draft.checks!)).toEqual(draft.checks)
    expect(commandsOf(`${text}\n${commandLine(draft.checks![0]!)}`, 'check', draft.checks!).map((c) => c.id)).toEqual(['test', 'odd', 'check-1'])
    expect(commandsOf('go test ./...', 'check', draft.checks!, ['check-1'])).toEqual([{ id: 'check-2', argv: ['go', 'test', './...'] }])
  })
})

describe('the plan as it is approved', () => {
  it('is the ready-made crew with the rest of the draft in the words the agents are given', () => {
    const e = planEdits(draft, 'It is fast.')
    e.answers[0] = 'No.'
    expect(e.acceptance.startsWith('It is fast.\n')).toBe(true)
    expect(planOf(e, draft, { builder: 'one', checker: 'two' })).toEqual({
      ready: { builder: 'one', checker: 'two', setup: draft.setup, builds: draft.builds, checks: draft.checks },
      constraints:
        '### Left out\n\nThe file format.\n\n### Approach\n\nKey by locale in `cache/key.go`.\n\n### Questions\n\n- Is a page with no locale cached?\n  Answer: No.\n- And an old one?\n  Not answered: say in the result what was chosen.',
    })
    expect(planConstraints({ ...e, leftOut: ' ', approach: '', questions: [] })).toBe('')
  })
  it("makes the folder's first commit only where the page said so", () => {
    const made = (first?: boolean) => planOf(planEdits(draft, ''), draft, { builder: 'one', checker: 'two' }, first).ready!
    expect([made().firstCommit, made(false).firstCommit, made(true).firstCommit]).toEqual([undefined, undefined, true])
  })
  it('gives a setup step, a build and a test an id of its own each', () => {
    const d = { ...draft, setup: [{ id: 'test', argv: ['true'] }], builds: [{ id: 'test', argv: ['make'] }, { id: 'odd', argv: ['make', 'all'] }] }
    const { ready } = planOf(planEdits(d, ''), d, { builder: 'one', checker: 'two' })
    expect([...ready!.setup!, ...ready!.builds!, ...ready!.checks!].map((c) => c.id)).toEqual(['test', 'build-1', 'odd', 'check-1', 'check-2'])
  })
  it('names the files and the tests left to the CI, and nothing of them where there are none', () => {
    const e = { ...planEdits(draft, ''), files: ' .env\n\nconf/app.local ', ci: 'the browser tests, on three systems\n' }
    expect(planOf(e, draft, { builder: 'one', checker: 'two' }).ready).toMatchObject({ files: ['.env', 'conf/app.local'], ci: ['the browser tests, on three systems'] })
    expect(planEdits({ ...draft, ci: ['the load test'] }, '').ci).toBe('the load test')
  })
  it("has the commands of the project's plan before it, in place of the draft's", () => {
    const before = { checks: [{ id: 'suite', argv: ['cd', 'web', '&&', 'npm', 'test'] }], files: ['.env'] }
    const e = planEdits(draft, '', before)
    expect(e).toMatchObject({ setup: '', builds: '', checks: 'cd web && npm test', files: '.env', ci: '' })
    expect(planOf(e, before, { builder: 'one', checker: 'two' }).ready).toEqual({ builder: 'one', checker: 'two', ...before })
  })
  it('says what only a shell would read, in any project', () => {
    const e = planEdits(draft, '')
    const shells = ['npm ci && npm test', 'mvn verify | tee out.log', 'bundle exec rake > log', 'cd web && npm ci && npm test', 'composer install; vendor/bin/phpunit', 'dotnet test 2>&1', 'cd web &&']
    shells.push('make -j$(nproc) test', 'make -j`nproc` test', '$HOME/bin/rspec', '~/bin/rspec', "mvn -Dtest='Foo*' test", 'mix test 2>/dev/null')
    // Without a space between: the program would take it for a word of its own, and the test would never run.
    shells.push('python3 -c "import json" &&pytest', 'php -r "1;"&&vendor/bin/phpunit', 'ruby a.rb;ruby b.rb', 'mvn verify|tee out.log', 'dotnet test>out.log', 'mvn -Dtest=A|B test', 'cd web &&npm test', 'cd web&&pytest && rake')
    for (const line of shells) {
      expect(planProblem({ ...e, checks: line }, draft), line).toContain('needs a shell')
    }
    expect(planProblem({ ...e, setup: 'RAILS_ENV=test bin/rails db:prepare' }, draft)).toContain('with env before it')
    expect(planProblem({ ...e, setup: 'env RAILS_ENV=test bin/rails db:prepare', builds: 'cd web && npm run build', checks: `sh -c "npm ci && npm test"\nphpunit --filter 'a|b'\nmvn "-Dtest=A|B" test` }, draft)).toBe('')
  })
  it('says what stops the approval', () => {
    const e = planEdits(draft, '')
    expect(planProblem(e, draft)).toBe('')
    expect(planProblem({ ...e, acceptance: ' ' }, draft)).toContain('done lines')
    expect(planProblem({ ...e, approach: 'é'.repeat(4 << 10) }, draft)).toContain('8 KiB')
    expect(planProblem({ ...e, checks: 'go test "x' }, draft)).toContain('quote')
    expect(planProblem({ ...e, builds: 'go build "x' }, draft)).toContain('quote')
    const many = (n: number) => Array.from({ length: n }, () => 'true').join('\n')
    expect(planProblem({ ...e, builds: many(4), checks: many(PLAN_COMMANDS - 4) }, draft)).toBe('')
    expect(planProblem({ ...e, builds: many(4), checks: many(PLAN_COMMANDS - 3) }, draft)).toContain('8 builds and tests together')
  })
})

describe('what Start does with no plan', () => {
  const req = (state: string, more = {}) => ({ id: 'br-1', state, kind: 'plan', agent: { agentId: 'codex' }, ...more })
  it('follows the newest request', () => {
    expect(planPhase(null)).toBe('none')
    expect(['queued', 'starting', 'running'].map((s) => planPhase(req(s)))).toEqual(['planning', 'planning', 'planning'])
    expect(planPhase(req('briefed'))).toBe('drafted')
    expect(['failed', 'timed_out', 'ended', 'interrupted', 'over_budget'].map((s) => planPhase(req(s)))).toEqual(Array(5).fill('failed'))
    expect(planPhase(req('cancelled'))).toBe('none')
    expect(planPhase(req('cancelled', { why: 'a person cancelled it' }))).toBe('none')
    expect(planPhase(req('cancelled', { why: 'Brakeman was turned off' }))).toBe('failed')
  })
  it('names who is planning', () => {
    const agents = [{ id: 'codex', name: 'Codex' }]
    expect(planningWords(req('running', { planner: 'codex' }), agents)).toBe('Codex is reading the project and writing the plan. It changes nothing.')
    expect(planningWords(req('running'), agents)).toBe('Brakeman is reading the project and writing the plan. It changes nothing.')
    expect(planningWords(req('queued'), agents)).toContain('waits its turn')
  })
})

it("the rules ticket has its done lines ready, within the server's bounds", () => {
  const t = rulesTicket('CND')
  expect(t.project).toBe('CND')
  expect(t.acceptance!.split('\n').every((l) => l.startsWith('- '))).toBe(true)
  expect(t.acceptance).toContain('AGENTS.md')
})

it("the draft's bounds are the server's", () => {
  const go = readFileSync(new URL('../../../internal/brakeman/brief.go', import.meta.url), 'utf8')
  expect(go).toContain(`MaxDraftCommands   = ${PLAN_COMMANDS}`)
})

describe("a split's next piece", () => {
  const items = [{ kind: 'draft_plan/1', ticket: 'ticket:CND-1' }, { kind: 'draft_ticket/1', project: 'CND', title: 'One' }, { kind: 'draft_ticket/1', project: 'CND', title: 'Two' }] as const
  const parts = splitParts(items, [{ item: 1, opId: 'a', state: 'made', key: 'CND-2', at: '' }, { item: 2, opId: 'b', state: 'made', key: 'CND-3', at: '' }])
  it('is the first whose ticket is open, in the order to build them', () => {
    const at = (two: string, three: string) => nextPart(parts, [{ key: 'CND-3', status: three }, { key: 'CND-2', status: two }])
    expect(at('backlog', 'backlog')).toBe('CND-2')
    expect(at('done', 'in_progress')).toBe('CND-3')
    expect(at('done', 'cancelled')).toBe('')
    // The ticket is not read again yet, or a piece was deleted since.
    expect(nextPart(parts, [])).toBe('')
  })
})
