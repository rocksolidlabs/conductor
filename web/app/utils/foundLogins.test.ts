import { describe, expect, it } from 'vitest'
import { FOUND_ADD, FOUND_BY_MANY, FOUND_BY_ONE, FOUND_BY_TWO, LABEL_MAX, foundByWords, proposedLabel } from './foundLogins'

describe('a found login folder', () => {
  it("is added by a button in the form's own words", () => {
    expect(FOUND_ADD).toBe('Add account')
  })

  it('names the one entry that sets it', () => {
    expect(foundByWords({ folder: '/home/ada/logins/work', entries: ['Claude work'] })).toBe(FOUND_BY_ONE('Claude work'))
    expect(FOUND_BY_ONE('Claude work')).toBe('Set by the agent Claude work')
  })

  it('names the two entries that set it', () => {
    expect(foundByWords({ folder: '/home/ada/logins/work', entries: ['Claude work', 'Claude review'] })).toBe(FOUND_BY_TWO('Claude work', 'Claude review'))
    expect(FOUND_BY_TWO('Claude work', 'Claude review')).toBe('Set by the agents Claude work and Claude review')
  })

  it('names the first two of more and counts the rest, those the server counted too', () => {
    expect(foundByWords({ folder: '/home/ada/logins/work', entries: ['A', 'B', 'C'] })).toBe(FOUND_BY_MANY('A', 'B', 1))
    // Eight names and five the server counted: thirteen entries, eleven of them counted here.
    expect(foundByWords({ folder: '/home/ada/logins/work', entries: ['A', 'B', 'C', 'D', 'E', 'F', 'G', 'H'], more: 5 })).toBe(FOUND_BY_MANY('A', 'B', 11))
    // Two named and one counted is three entries.
    expect(foundByWords({ folder: '/home/ada/logins/work', entries: ['A', 'B'], more: 1 })).toBe(FOUND_BY_MANY('A', 'B', 1))
    expect(FOUND_BY_MANY('A', 'B', 11)).toBe('Set by the agents A, B and 11 more')
  })

  it("proposes its first entry's name as the label, cut to the label's bound in characters", () => {
    expect(proposedLabel({ folder: '/home/ada/logins/work', entries: ['Claude work', 'Claude review'] })).toBe('Claude work')
    const long = '日'.repeat(LABEL_MAX + 5)
    expect(proposedLabel({ folder: '/home/ada/logins/work', entries: [long] })).toBe('日'.repeat(LABEL_MAX))
    // A character past the BMP counts once, as the server counts it, and is never cut in half.
    const astral = '𝒜'.repeat(LABEL_MAX + 1)
    expect(Array.from(proposedLabel({ folder: '/home/ada/logins/work', entries: [astral] }))).toHaveLength(LABEL_MAX)
  })

  it('proposes a label another account holds as it is: the server refuses a folder held, never a label', () => {
    // The add route checks the label's shape alone (capacity.checkLabel); two accounts may share one.
    expect(proposedLabel({ folder: '/home/ada/logins/work-2', entries: ['Work'] })).toBe('Work')
  })
})
