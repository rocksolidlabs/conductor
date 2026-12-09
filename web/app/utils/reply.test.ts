import { describe, expect, it } from 'vitest'
import { ref } from 'vue'
import { CONTROL_TOO_LARGE, ERR_NOT_TERMINAL, MAX_QUESTION_ID, TOO_LONG } from './protocol'
import { choiceReply, clearAnswered, answerMessage, NOT_TERMINAL_CHOICE, bindDraft, draftQuestion, holdLine, LINE_KEPT, LINE_KEPT_IN_CHAT, listedAttention, questionOf, repliedQuestions, ReplyError, replyFailure, replyLine, replyOutcomeOf, TOO_LONG_WORDS } from './reply'
import { sessionRow } from './sidebar'
import { rowPrompt } from './sidebarActions'
import type { SessionInfo } from '~/composables/useSessions'

describe('questionOf', () => {
  it('is the id of a question that waits on input, and nothing for any other state or an older owner', () => {
    expect(questionOf({ state: 'needs_input', id: '0123456789abcdef' })).toBe('0123456789abcdef')
    expect(questionOf({ state: 'needs_input' })).toBeUndefined()
    expect(questionOf({ state: 'done', id: '0123456789abcdef' })).toBeUndefined()
    expect(questionOf({ state: '' })).toBeUndefined()
    expect(questionOf(undefined)).toBeUndefined()
  })
})

describe('draftQuestion', () => {
  const q1 = { state: 'needs_input' as const, id: 'q1q1q1q1q1q1q1q1' }
  const q2 = { state: 'needs_input' as const, id: 'q2q2q2q2q2q2q2q2' }
  it('binds a line to the question shown as its first character is typed', () => {
    expect(draftQuestion('', 'm', undefined, q1)).toBe(q1.id)
    expect(draftQuestion('  ', 'main', undefined, q1)).toBe(q1.id)
  })
  it('keeps naming that question as the line grows, whatever shows by then (someone else answered, the next came)', () => {
    let bound = draftQuestion('', 'm', undefined, q1)
    bound = draftQuestion('m', 'ma', bound, q2)
    bound = draftQuestion('ma', 'main', bound, q2)
    expect(bound).toBe(q1.id)
  })
  it('binds anew once the line is emptied and begun again', () => {
    let bound = draftQuestion('', 'main', undefined, q1)
    bound = draftQuestion('main', '', bound, q2)
    bound = draftQuestion('', 'x', bound, q2)
    expect(bound).toBe(q2.id)
  })
  it('names nothing for a line begun while no question waits, or for an older owner', () => {
    expect(draftQuestion('', 'x', undefined, { state: 'working' })).toBeUndefined()
    expect(draftQuestion('', 'x', undefined, { state: 'needs_input' })).toBeUndefined()
  })
  it("binds a sidebar row's line by the id its prompt shows (bindDraft)", () => {
    let bound = bindDraft('', 'f', undefined, 'q1q1q1q1q1q1q1q1')
    bound = bindDraft('f', 'feature', bound, 'q2q2q2q2q2q2q2q2')
    expect(bound).toBe('q1q1q1q1q1q1q1q1')
  })
})

describe('answerMessage', () => {
  it('names the question a choice or a line was shown for', () => {
    expect(answerMessage({ question: 'q1', input: 'y' }, 'a1')).toEqual({ t: 'answer', reqId: 'a1', question: 'q1', input: 'y' })
    expect(answerMessage({ question: 'q1', text: 'Postgres' }, 'a2')).toEqual({ t: 'answer', reqId: 'a2', question: 'q1', text: 'Postgres' })
  })

  it('is nothing for a reply that names no question the owner could take: it goes as before', () => {
    expect(answerMessage({ input: 'y' }, 'a1')).toBeNull()
    expect(answerMessage({ question: '', text: 'x' }, 'a1')).toBeNull()
    expect(answerMessage({ question: 'q'.repeat(MAX_QUESTION_ID + 1), input: 'y' }, 'a1')).toBeNull()
    expect(answerMessage({ question: 'a b', input: 'y' }, 'a1')).toBeNull()
    expect(answerMessage({ question: 'q1', input: '' }, 'a1')).toBeNull()
    expect(answerMessage({ question: 'q'.repeat(MAX_QUESTION_ID), input: 'y' }, 'a1')).not.toBeNull()
  })
})

describe('listedAttention', () => {
  const shown = { state: 'needs_input' as const, message: 'Allow?', options: [{ label: 'Yes', input: 'y' }], id: '0123456789abcdef' }

  it("leaves the owner's own word standing while its connection is open and the listing names no question", () => {
    expect(listedAttention({ state: 'needs_input', message: 'Which port?' }, shown, true)).toBe(shown)
    expect(listedAttention({ state: '' }, shown, true)).toBe(shown)
  })

  it('takes the listing when it names a question, when nothing named one, or with the connection closed', () => {
    const named = { state: 'needs_input' as const, message: 'Allow?', options: [{ label: 'Yes', input: 'y' }], id: 'fedcba9876543210' }
    expect(listedAttention(named, shown, true)).toBe(named)
    const plain = { state: 'needs_input' as const, message: 'Allow?' }
    expect(listedAttention(plain, { state: '' }, true)).toBe(plain)
    expect(listedAttention(plain, shown, false)).toBe(plain)
  })

  it('never gives a listing the id of the question shown by its words: the same words asked again are another question', () => {
    const again = { state: 'needs_input' as const, message: 'Allow?', options: [{ label: 'Yes', input: 'y' }] }
    expect(listedAttention(again, shown, false).id).toBeUndefined()
  })
})

describe('repliedQuestions', () => {
  it('lets one reply per question go from a page: a double click or a digit pressed twice is one answer', () => {
    const replied = repliedQuestions()
    expect(replied.take('q1')).toBe(true)
    expect(replied.take('q1')).toBe(false)
    expect(replied.take('q2')).toBe(true)
    // A reply that names no question (an older owner's) always goes.
    expect(replied.take(undefined)).toBe(true)
    expect(replied.take(undefined)).toBe(true)
  })

  it('forgets a question whose reply did not go for another reason, so it can be tried again; remembers the newest 64', () => {
    const replied = repliedQuestions()
    replied.take('q1')
    replied.release('q1')
    expect(replied.take('q1')).toBe(true)
    for (let i = 0; i < 64; i++) replied.take(`n${i}`)
    expect(replied.take('q1')).toBe(true)
    expect(replied.take('n63')).toBe(false)
  })

  it('sends once: a second reply while one is on its way, or after it went, is not sent; one refused, answered too, may go again', async () => {
    const replied = repliedQuestions()
    const sent: string[] = []
    let refuse: ((e: Error) => void) | undefined
    const first = replied.once('q1', () => new Promise<void>((_, reject) => (refuse = reject)))
    expect(await replied.once('q1', async () => void sent.push('double'))).toBe(false)
    // Refused as answered (the session's turn was held over it): the question may be asked again with its id, its hold over.
    refuse!(new ReplyError('question_answered', 'this question was already answered: nothing was sent'))
    await expect(first).rejects.toMatchObject({ code: 'question_answered' })
    expect(await replied.once('q1', async () => void sent.push('again'))).toBe(true)
    expect(await replied.once('q1', async () => void sent.push('third'))).toBe(false)
    expect(sent).toEqual(['again'])
    // A reply naming no question always goes.
    expect(await replied.once(undefined, async () => void sent.push('none'))).toBe(true)
    expect(await replied.once(undefined, async () => void sent.push('none'))).toBe(true)
  })
})

describe('holdLine', () => {
  it('empties the field as the line leaves, and lets it go once sent: taken for a held turn, nothing is left to send again', () => {
    const text = ref('owner line')
    const taken = holdLine(text)
    taken('left')
    expect(text.value).toBe('')
    taken('sent')
    expect(text.value).toBe('')
  })

  it('puts a line refused back into the empty field, exactly as typed; leaves newer text as it is', () => {
    const text = ref('"'.repeat(4096))
    let kept = 0
    const taken = holdLine(text, () => kept++)
    taken('left')
    taken('refused')
    expect(text.value).toBe('"'.repeat(4096))
    expect(kept).toBe(1)
    const newer = ref('first')
    const again = holdLine(newer)
    again('left')
    newer.value = 'second'
    again('refused')
    expect(newer.value).toBe('second')
  })

  it('a line refused before it left stays; a line held changes nothing', () => {
    const local = ref('x')
    holdLine(local)('refused')
    expect(local.value).toBe('x')
    const held = ref('looks good')
    let kept = 0
    holdLine(held, () => kept++)('held')
    expect(held.value).toBe('looks good')
    expect(kept).toBe(0)
  })
})

describe('replyOutcomeOf', () => {
  it('reads every word the owner gives a reply, and the page\'s own, by its code: none by default', () => {
    for (const code of ['question_answered', 'decision', 'not_sent', 'read_only', 'session_ended', 'too_many_requests', 'bad_frame', 'revoked', 'expired'])
      expect(replyOutcomeOf(new ReplyError(code, 'no')), code).toBe('refused')
    for (const code of ['input_failed', 'no_word', 'closed']) expect(replyOutcomeOf(new ReplyError(code, 'open')), code).toBe('sent')
    for (const code of [TOO_LONG, 'no_question', 'not_connected']) expect(replyOutcomeOf(new ReplyError(code, 'page')), code).toBe('refused')
    expect(replyOutcomeOf(new Error('This link is view-only'))).toBe('refused')
  })
})

describe('replyLine', () => {
  /** A field whose page shows the question `shown`. */
  function field() {
    const page = { shown: 'q1' as string | undefined }
    const line = replyLine(() => page.shown)
    return { page, line }
  }

  it('names the question a line was begun for, whatever shows when it is sent', () => {
    const { page, line } = field()
    line.text.value = 'm'
    line.text.value = 'main'
    page.shown = 'q2'
    expect(line.send()).toMatchObject({ line: 'main', question: 'q1' })
  })

  it('a press that never left changes nothing: the next press names the same question', () => {
    const { page, line } = field()
    line.text.value = 'main'
    const first = line.send()!
    page.shown = 'q2'
    first.taken('held')
    expect(line.text.value).toBe('main')
    expect(line.send()).toMatchObject({ line: 'main', question: 'q1' })
  })

  it('a line taken for a held turn leaves the field for good: the next line is bound to the question shown then', () => {
    const { page, line } = field()
    line.text.value = 'owner line'
    const first = line.send()!
    first.taken('left')
    expect(line.text.value).toBe('')
    page.shown = 'q2'
    first.taken('sent')
    expect(line.text.value).toBe('')
    line.text.value = 'next'
    expect(line.send()).toMatchObject({ line: 'next', question: 'q2' })
  })

  it('a line refused comes back bound to its question: Enter again without a change names it again', () => {
    const { page, line } = field()
    line.text.value = 'main'
    const first = line.send()!
    first.taken('left')
    page.shown = 'q2'
    first.taken('refused')
    expect(line.text.value).toBe('main')
    expect(line.send()).toMatchObject({ line: 'main', question: 'q1' })
  })

  it('a line refused is bound anew when the person changes it, to the question shown at that change', () => {
    const { page, line } = field()
    line.text.value = 'main'
    const first = line.send()!
    first.taken('left')
    page.shown = 'q2'
    first.taken('refused')
    line.text.value = 'main branch'
    page.shown = 'q3'
    expect(line.send()).toMatchObject({ line: 'main branch', question: 'q2' })
    // Refused before it left (past the control bound): it stays, and a change binds it anew too.
    const other = field()
    other.line.text.value = 'long'
    const r = other.line.send()!
    other.page.shown = 'q9'
    r.taken('refused')
    other.line.text.value = 'shorter'
    expect(other.line.send()).toMatchObject({ question: 'q9' })
  })

  it('a line not refused is not bound anew by a change: only one begun on an empty field is', () => {
    const { page, line } = field()
    line.text.value = 'main'
    page.shown = 'q2'
    line.text.value = 'main branch'
    expect(line.send()).toMatchObject({ question: 'q1' })
  })
})

describe('replyFailure', () => {
  it('says a typed line refused as answered is kept, and how it goes; a choice\'s keys as before', () => {
    const refused = new ReplyError('question_answered', 'this question was already answered by Nate: nothing was sent')
    expect(replyFailure(refused, 'fix-auth', true).description).toBe(`fix-auth's question was answered by Nate. Nothing was sent. ${LINE_KEPT}`)
    expect(replyFailure(refused, 'fix-auth').description).toMatch(/answer it in its terminal\.$/)
  })

  it("says a line past the control bound was not sent, in the owner's words", () => {
    const said = replyFailure(new ReplyError(TOO_LONG, CONTROL_TOO_LARGE), 'fix-auth')
    expect(said).toEqual({ title: 'Not sent', description: TOO_LONG_WORDS, color: 'warning' })
    // The title says "Not sent" once: the description is the owner's words from after them, as a sentence.
    expect(TOO_LONG_WORDS).toBe(`The${CONTROL_TOO_LARGE.slice('not sent: the'.length)}`)
    expect(TOO_LONG_WORDS).toMatch(/^The line is past 8 KiB as sent, .*: shorten the line$/)
  })

  it("says where a durable decision's question is answered when an answer names it (decision): nothing was sent", () => {
    const refused = Object.assign(new Error('dr-7 is answered as a decision, by the operator in Conductor: nothing was sent'), { code: 'decision' })
    expect(replyFailure(refused, 'fix-auth')).toEqual({
      title: 'Answered as a decision',
      description: "The operator answers dr-7 in Conductor: fix-auth's question takes no reply. Nothing was sent.",
      color: 'warning',
    })
  })

  it('says a question was answered already, nothing sent, naming the session where the page lists several', () => {
    const refused = new ReplyError('question_answered', 'this question was already answered: nothing was sent')
    expect(replyFailure(refused, 'fix-auth')).toEqual({
      title: 'Already answered',
      description: "fix-auth's question was answered before your reply arrived. Nothing was sent. If the agent still asks, answer it in its terminal.",
      color: 'warning',
    })
    expect(replyFailure(refused).description).toMatch(/^This question was answered before your reply arrived\. Nothing was sent\./)
  })

  it("says who answered, that another reply is being written, or that the terminal answered, from the owner's words", () => {
    expect(replyFailure(new ReplyError('question_answered', 'this question was already answered by Nate: nothing was sent'), 'fix-auth').description).toBe(
      "fix-auth's question was answered by Nate. Nothing was sent. If the agent still asks, answer it in its terminal.",
    )
    expect(replyFailure(new ReplyError('question_answered', 'this question is being answered: nothing was sent')).description).toMatch(/^This question is being answered by someone else\. Nothing was sent\./)
    expect(replyFailure(new ReplyError('question_answered', 'this question was answered in the terminal: nothing was sent')).description).toMatch(/^This question was answered in its terminal\. Nothing was sent\./)
  })

  it('says a reply the session did not confirm in time, or before the connection closed, was not confirmed, and to look first', () => {
    const late = replyFailure(new ReplyError('no_word', 'x'), 'fix-auth')
    expect(late).toMatchObject({ title: 'Not confirmed', color: 'warning' })
    expect(late.description).toBe('fix-auth did not say within 15 s whether it took your reply. Look at the session before you answer again.')
    expect(replyFailure(new ReplyError('closed', 'x')).description).toBe('The session did not say before the connection closed whether it took your reply. Look at the session before you answer again.')
  })

  it('says a reply that could not name its question was not sent', () => {
    expect(replyFailure(new ReplyError('no_question', 'x'))).toMatchObject({ title: 'Not sent', color: 'warning' })
    expect(replyFailure(new ReplyError('no_question', 'x')).description).toContain('nothing was sent')
  })

  it('says a terminal not connected, and any other failure with its own words', () => {
    expect(replyFailure(new ReplyError('not_connected', 'not connected'))).toMatchObject({ title: 'Not connected', color: 'warning' })
    expect(replyFailure(new Error('This link is view-only'), 'fix-auth')).toEqual({ title: 'Reply to fix-auth failed', description: 'This link is view-only', color: 'error' })
    expect(replyFailure(new ReplyError('read_only', 'this link is view-only'))).toEqual({ title: 'Reply failed', description: 'this link is view-only', color: 'error' })
  })
})

describe('the sidebar row names its question', () => {
  const session = (attention: SessionInfo['attention']): SessionInfo =>
    ({ id: 's1', name: 'fix-auth', kind: 'server', agentId: 'codex', status: 'running', attention, createdAt: '2026-10-12T08:00:00Z' }) as unknown as SessionInfo

  it('carries the id of the question it shows into the answer it offers (a click, a digit, a typed line)', () => {
    const row = sessionRow(session({ state: 'needs_input', message: 'Allow?', options: [{ label: 'Yes', input: 'y' }], id: '0123456789abcdef' }))
    expect(row.prompt?.question).toBe('0123456789abcdef')
    expect(rowPrompt(row)?.question).toBe('0123456789abcdef')
  })

  it("a hosted session's row names the host's id, as the server lists it", () => {
    const hosted = { ...session({ state: 'needs_input', message: 'Allow?', options: [{ label: 'Yes', input: 'y' }], id: 'fedcba9876543210' }), kind: 'hosted' } as SessionInfo
    expect(rowPrompt(sessionRow(hosted))?.question).toBe('fedcba9876543210')
  })

  it('an older owner\'s question has none: the row answers as before', () => {
    const row = sessionRow(session({ state: 'needs_input', message: 'Allow?' }))
    expect(row.prompt?.question).toBeUndefined()
    expect(rowPrompt(row)?.question).toBeUndefined()
  })
})

describe('a refused reply clears the question it named (#258)', () => {
  const session = (id: string, attention: SessionInfo['attention']): SessionInfo => ({ id, name: id, agentId: 'codex', status: 'running', createdAt: '', kind: 'server', attention }) as unknown as SessionInfo
  it('removes the question from the live store when it is the one shown, and leaves another or none alone', () => {
    const sessions = new Map<string, SessionInfo>()
    sessions.set('a', session('a', { state: 'needs_input', message: 'Which?', source: 'question', id: 'q1', options: [{ label: 'Yes', input: 'y' }] }))
    sessions.set('b', session('b', { state: 'needs_input', message: 'Other?', source: 'api', id: 'q2' }))
    sessions.set('c', session('c', { state: 'working', source: 'title' }))
    expect(clearAnswered(sessions, 'a', 'q1')).toBe(true)
    expect(sessions.get('a')!.attention).toEqual({ state: '', source: 'input' })
    expect(clearAnswered(sessions, 'b', 'q1')).toBe(false)
    expect(sessions.get('b')!.attention?.id).toBe('q2')
    expect(clearAnswered(sessions, 'c', 'q9')).toBe(false)
    expect(clearAnswered(sessions, 'nope', 'q1')).toBe(false)
    expect(clearAnswered(sessions, 'b', undefined)).toBe(false)
  })
})

describe('choiceReply', () => {
  const plums = { label: 'Plums', input: 'Plums\r' }
  it("choiceByWay: a choice in a session's terminal is its keys, typed as a line; in a chat, its words as the person's answer", () => {
    expect(choiceReply(plums, undefined)).toEqual({ input: 'Plums\r' })
    expect(choiceReply(plums, 'terminal')).toEqual({ input: 'Plums\r' })
    expect(choiceReply({ label: 'Yes, and allow it', input: '2' }, 'terminal')).toEqual({ input: '2' })
    expect(choiceReply(plums, 'protocol')).toEqual({ text: 'Plums' })
  })
  it("saysAnAnsweredQuestionByWay: a choice refused in a chat says the question was answered and nothing was sent, no kept line and no terminal", () => {
    const answered = new ReplyError('question_answered', 'this question was already answered by Nate: nothing was sent')
    expect(replyFailure(answered, 'agent', false, 'protocol').description).toBe("agent's question was answered by Nate. Nothing was sent.")
    expect(replyFailure(answered, 'agent', false, 'terminal').description).toBe("agent's question was answered by Nate. Nothing was sent. If the agent still asks, answer it in its terminal.")
    expect(replyFailure(answered, 'agent').description).toBe("agent's question was answered by Nate. Nothing was sent. If the agent still asks, answer it in its terminal.")
    // A line typed is kept in its field, in a chat as in a terminal; in a chat it becomes a message only once the box is emptied (UX3 R5).
    expect(replyFailure(answered, 'agent', true, 'protocol').description).toBe(`agent's question was answered by Nate. Nothing was sent. ${LINE_KEPT_IN_CHAT}`)
    expect(LINE_KEPT_IN_CHAT).toBe('Your line is kept for that question. To send it as a message, empty the box and write it again.')
    expect(replyFailure(answered, 'agent', true, 'terminal').description).toBe(`agent's question was answered by Nate. Nothing was sent. ${LINE_KEPT}`)
  })
  it('saysNoQuestionByWay: a reply naming no question, in a chat, is never told to answer in the terminal (UX3 R5)', () => {
    expect(replyFailure(new ReplyError('no_question', 'x'), undefined, true, 'protocol').description).toBe('This page could not tell the session which question your reply was for, so nothing was sent. Try again in a moment.')
    expect(replyFailure(new ReplyError('no_question', 'x'), undefined, true, 'terminal').description).toContain('or answer in the terminal')
  })
  it("saysAChatsRefusalOfKeys: a choice's keys a chat refused (it moved to its chat meanwhile) are said, with what to do", () => {
    expect(replyFailure(new ReplyError(ERR_NOT_TERMINAL, 'This session is a chat: it has no terminal.'), 'agent')).toEqual({ title: 'Not sent', description: NOT_TERMINAL_CHOICE, color: 'warning' })
    expect(NOT_TERMINAL_CHOICE).toBe('This session runs as a chat now, so your choice was not sent. Press it again, or write your answer in the chat.')
  })
})
