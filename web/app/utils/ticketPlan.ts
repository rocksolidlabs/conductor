import type { NewPlan, NewTicket, PlanCheck } from '~/composables/useDispatch'
import { argsText, hasOpenQuote, readsBack, splitArgs } from './argv'
import type { BrakemanRequest, BriefItem } from './brakeman'
import { closed } from './brakeman'
import { madeKey, utf8Bytes } from './brakemanCards'
import { closedStatus } from './dispatch'
import { PLAN_BOUNDS } from './dispatchPlans'
import type { StartPair } from './ticketStart'

/**
 * The plan step of Start (#1333): a ticket with no approved plan has one drafted from the project's code (a Brakeman request of kind
 * `plan`), and the person changes any part of it before they approve it. The done lines go into the ticket's acceptance criteria, the rest
 * into a plan revision of the ready-made crew: what is left out, the approach and the questions as its constraints, which the agents are
 * given, the commands as its setup, builds and checks. Nothing here is a shell line: a command is its words.
 */
export type PlanDraft = Extract<BriefItem, { kind: 'draft_plan/1' }>
export type PlanCommand = { id: string; argv: string[] }

/** The most setup commands, and the most builds and tests together (brakeman.MaxDraftCommands, a crew's own bound). */
export const PLAN_COMMANDS = 8
/** A ticket's acceptance criteria, in bytes (dispatch.MaxAcceptance). */
const MAX_ACCEPTANCE = 16 << 10

/** The draft as the person has it: each field a text, a command a line. */
export interface PlanEdits {
  acceptance: string
  leftOut: string
  approach: string
  questions: string[]
  answers: string[]
  setup: string
  builds: string
  checks: string
}

const bare = (line: string) =>
  line
    .replace(/^\s*(?:[-*+]|\d+[.)])\s+(?:\[[ xX]\]\s+)?/, '')
    .trim()
    .replace(/[.;]$/, '')
    .toLowerCase()

/** The done lines: the ticket's own, untouched, then the draft's that say something the ticket's do not. */
export function doneLines(own: string, added: string): string {
  const has = new Set(own.split('\n').map(bare).filter(Boolean))
  const more = added.split('\n').filter((l) => l.trim() && !has.has(bare(l)))
  if (!own.trim()) return more.join('\n')
  if (!more.length) return own
  return `${own}${own.endsWith('\n') ? '' : '\n'}${more.join('\n')}`
}

/** A command as the line the person reads and changes. */
export function commandLine(c: Pick<PlanCommand, 'argv'>): string {
  return argsText(c.argv)
}
export function commandText(list: readonly PlanCommand[] | undefined): string {
  return (list ?? []).map(commandLine).join('\n')
}

const linesOf = (text: string) => text.split('\n').map((l) => l.trim()).filter(Boolean)

/**
 * The commands of a text, one a line. A line the draft gave and nobody changed is the draft's own command, whatever its words hold; any
 * other is split into words at its spaces, quotes grouping. Each has an id of its own, none of `taken`.
 */
export function commandsOf(text: string, prefix: string, drafted: readonly PlanCommand[], taken: readonly string[] = []): PlanCheck[] {
  const used = new Set(taken)
  const left = [...drafted]
  const mine = linesOf(text).map((line) => {
    const i = left.findIndex((c) => commandLine(c).trim() === line)
    const c = i < 0 ? null : left.splice(i, 1)[0]!
    if (!c || used.has(c.id)) return { id: '', argv: c?.argv ?? splitArgs(line) }
    used.add(c.id)
    return { id: c.id, argv: c.argv }
  })
  let n = 0
  return mine.map((c) => {
    if (c.id) return c
    do n++
    while (used.has(`${prefix}-${n}`))
    used.add(`${prefix}-${n}`)
    return { id: `${prefix}-${n}`, argv: c.argv }
  })
}

/** The draft as the person first sees it, on a ticket whose done lines are `own`. */
export function planEdits(d: PlanDraft, own: string): PlanEdits {
  return {
    acceptance: doneLines(own, d.acceptance ?? ''),
    leftOut: d.leftOut ?? '',
    approach: d.approach ?? '',
    questions: [...(d.questions ?? [])],
    answers: (d.questions ?? []).map(() => ''),
    setup: commandText(d.setup),
    builds: commandText(d.builds),
    checks: commandText(d.checks),
  }
}

/** What the agents are given beside the done lines, as Markdown. */
export function planConstraints(e: Pick<PlanEdits, 'leftOut' | 'approach' | 'questions' | 'answers'>): string {
  const out: string[] = []
  if (e.leftOut.trim()) out.push('### Left out', e.leftOut.trim())
  if (e.approach.trim()) out.push('### Approach', e.approach.trim())
  const asked = e.questions.map((q, i) => {
    const a = (e.answers[i] ?? '').trim().replace(/\s*\n\s*/g, ' ')
    return `- ${q.trim().replace(/\s*\n\s*/g, ' ')}\n  ${a ? `Answer: ${a}` : 'Not answered: say in the result what was chosen.'}`
  })
  if (asked.length) out.push('### Questions', asked.join('\n'))
  return out.join('\n\n')
}

/** The plan revision the approval makes: the ready-made crew of the agents chosen. */
export function planOf(e: PlanEdits, d: PlanDraft, pair: StartPair): NewPlan {
  const setup = commandsOf(e.setup, 'setup', d.setup ?? [])
  const builds = commandsOf(e.builds, 'build', d.builds ?? [], setup.map((c) => c.id))
  const checks = commandsOf(e.checks, 'check', d.checks ?? [], [...setup, ...builds].map((c) => c.id))
  const constraints = planConstraints(e)
  return {
    ready: { ...pair, ...(setup.length ? { setup } : {}), ...(builds.length ? { builds } : {}), ...(checks.length ? { checks } : {}) },
    ...(constraints ? { constraints } : {}),
  }
}

/** Why the plan cannot be approved as it is, or ''. */
export function planProblem(e: PlanEdits, d: PlanDraft): string {
  if (!e.acceptance.trim()) return 'Say in the done lines what must hold for the ticket to be done.'
  if (utf8Bytes(e.acceptance) > MAX_ACCEPTANCE) return `The done lines are at most ${MAX_ACCEPTANCE >> 10} KiB.`
  if (utf8Bytes(planConstraints(e)) > PLAN_BOUNDS.constraints) return `What is left out, the approach and the questions are at most ${PLAN_BOUNDS.constraints >> 10} KiB together.`
  for (const [text, what, drafted] of [
    [e.setup, 'setup commands', d.setup ?? []],
    [`${e.builds}\n${e.checks}`, 'builds and tests together', [...(d.builds ?? []), ...(d.checks ?? [])]],
  ] as const) {
    const lines = linesOf(text)
    if (lines.length > PLAN_COMMANDS) return `At most ${PLAN_COMMANDS} ${what}.`
    const open = lines.find((l) => hasOpenQuote(l) && !drafted.some((c) => !readsBack(c.argv) && commandLine(c).trim() === l))
    if (open) return `A quote is not closed in “${open}”.`
  }
  return ''
}

/** A piece of a very big ticket, as the draft would split it: its place in the brief, and the ticket it became once a person did. */
export interface SplitPart {
  index: number
  item: Extract<BriefItem, { kind: 'draft_ticket/1' }>
  key?: string
}

/** How the draft would split the ticket, in the order to build the pieces: none for a ticket that is one piece of work. */
export function splitParts(items: readonly BriefItem[], made: BrakemanRequest['made']): SplitPart[] {
  return items.flatMap((item, index) => (item.kind === 'draft_ticket/1' ? [{ index, item, key: madeKey(index, made) }] : []))
}

/** The piece to start next: the first that is neither done nor cancelled, by the ticket's children as they are now; '' for none. */
export function nextPart(parts: readonly SplitPart[], children: ReadonlyArray<{ key: string; status: string }>): string {
  return parts.find((p) => children.some((c) => c.key === p.key && !closedStatus(c.status)))?.key ?? ''
}

type PlanAsk = Pick<BrakemanRequest, 'state'> & Partial<Pick<BrakemanRequest, 'planner' | 'why'>>

/** Whether a person cancelled the request (the desk's words), which then says nothing; one cancelled for another reason has failed. */
export function personCancelled(r: PlanAsk): boolean {
  return r.state === 'cancelled' && (!r.why || r.why === 'a person cancelled it')
}

/** Where the ticket's plan stands, by its newest plan request: none asked, being written, written, or failed. */
export function planPhase(r: PlanAsk | null): 'none' | 'planning' | 'drafted' | 'failed' {
  if (!r || personCancelled(r)) return 'none'
  if (!closed(r.state)) return 'planning'
  return r.state === 'briefed' ? 'drafted' : 'failed'
}

export function planningWords(r: PlanAsk, agents: ReadonlyArray<{ id: string; name: string }>): string {
  const who = r.planner ? (agents.find((a) => a.id === r.planner)?.name ?? r.planner) : 'Brakeman'
  if (r.state === 'queued') return `${who} will write the plan: it waits its turn.`
  return `${who} is reading the project and writing the plan. It changes nothing.`
}

/** The ticket that has a project's rules written, its done lines ready. */
export function rulesTicket(project: string): NewTicket {
  return {
    project,
    title: "Write the project's rules",
    description: 'This project has no `AGENTS.md` or `CLAUDE.md`, so every agent that works here has to guess how. Write a short `AGENTS.md` at the top of the repository, from what the code, its scripts and its documents show.',
    acceptance: [
      '- `AGENTS.md` at the top of the repository says what the project is, where its parts are, and how to build, run and test it.',
      '- Each command it names was run in a fresh checkout and works.',
      '- It gives the rules the code already keeps, and invents none.',
      '- It fits on one page, and leaves out what the code says by itself.',
      '- `CLAUDE.md` beside it holds the one line `@AGENTS.md`, so that every agent reads the same rules.',
    ].join('\n'),
  }
}
