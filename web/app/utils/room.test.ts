import { describe, expect, it } from 'vitest'
import type { RunInfo } from '~/composables/useSessions'
import { asRoom, diskAndMemory, sizeWords, usedWords } from './room'

const GB = 2 ** 30

describe('sizes', () => {
  it('rounds down, so that what is under a limit never reads as the limit', () => {
    expect([42.9 * GB, 10 * GB, 9.99 * GB, 2 * GB, GB - 1, 0].map(sizeWords)).toEqual(['42 GB', '10 GB', '9.9 GB', '2 GB', '1023 MB', '0 MB'])
  })
  it('leaves out what could not be read', () => {
    expect(diskAndMemory(11 * GB, 42 * GB)).toBe('11 GB disk, 42 GB RAM')
    expect(diskAndMemory(null, 42 * GB)).toBe('42 GB RAM')
    expect(diskAndMemory(null, null)).toBe('')
  })
})

describe('asRoom', () => {
  const room = { diskFreeBytes: 1, diskTotalBytes: 2, memoryAvailableBytes: null, memoryTotalBytes: null, crews: [], memoryBytes: 0, diskBytes: 0, leftBytes: 0, packagesBytes: 0, line: [], waiting: 0 }
  it('takes the event and nothing else', () => {
    expect(asRoom(room)).toEqual(room)
    expect([null, {}, { ...room, crews: undefined }, { ...room, line: {} }, { ...room, diskBytes: '1' }].map(asRoom)).toEqual([null, null, null, null, null])
  })
})

describe('usedWords', () => {
  const at = (min: number) => new Date(Date.UTC(2026, 11, 31, 12, min)).toISOString()
  const run = (o: Partial<RunInfo>) => ({ startedAt: at(0), finishedAt: at(12), outcome: 'succeeded', state: 'finished', members: [], log: [], ...o }) as unknown as RunInfo
  const took = { cpuSeconds: 32 * 60, memoryBytes: 1.25 * GB, diskBytes: 3.1 * GB, tokensIn: 45_310_000, tokensOut: 120_400 }

  it('says what a run took once it ended', () => {
    expect(usedWords([run({ took })])).toBe('took 12 min, 32 min of processor, 1.2 GB RAM, 3.1 GB disk, 45.3M tokens in, 120.4K out')
    expect(usedWords([run({ took, outcome: undefined, finishedAt: undefined, state: 'running' })])).toBe('')
    expect(usedWords([run({}), null, undefined])).toBe('')
  })
  it('leaves out what was not read, and says which sessions have no count', () => {
    expect(usedWords([run({ took: { cpuSeconds: 5, uncounted: 1 } })])).toBe('took 12 min, under a minute of processor, the tokens of 1 session not known')
    expect(usedWords([run({ took: { cpuSeconds: 60, tokensIn: 1500, tokensOut: 20, uncounted: 2 } })])).toBe('took 12 min, 1 min of processor, 1.5K tokens in, 20 out, without 2 sessions')
  })
  it('says of one the server\'s end cut off what was counted until then, at whatever time it is read', () => {
    const cut = run({ took, outcome: undefined, finishedAt: undefined, state: 'interrupted' })
    for (const later of [at(30), '2027-06-01T00:00:00Z'].map(Date.parse)) {
      expect(usedWords([cut], later)).toBe('took at least 32 min of processor, 1.2 GB RAM, 3.1 GB disk, 45.3M tokens in, 120.4K out')
      expect(usedWords([cut, run({ took: { cpuSeconds: 60 } })], later)).toBe('took at least 12 min, 33 min of processor, 1.2 GB RAM, 3.1 GB disk, 45.3M tokens in, 120.4K out')
    }
  })
  it('adds the runs of a ticket up, and takes the most memory of any one', () => {
    const next = run({ startedAt: at(20), finishedAt: at(50), took: { ...took, memoryBytes: 2 * GB } })
    expect(usedWords([run({ took }), run({}), next])).toBe('took 42 min, 1 h 4 min of processor, 2 GB RAM, 6.2 GB disk, 90.6M tokens in, 240.8K out')
  })
})
