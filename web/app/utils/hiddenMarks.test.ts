import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import { holdsHidden, isHidden, markHidden } from './hiddenMarks'
import table from './shownAsTyped.json'
import { shownText } from './runOrigin'

// The characters a person cannot see (utils/hiddenMarks.ts): every one the table of the characters shown as typed does not hold. The
// module is in the chunk every page starts with: it reads the table at its first use, never as it loads.

const src = readFileSync(new URL('./hiddenMarks.ts', import.meta.url), 'utf8')

describe('hiddenMarks', () => {
  it('readsTheTableAtItsFirstUse: nothing is read or built at the module\'s top level, only inside the functions that use it', () => {
    // Every line at the module's top level (not indented) that builds a pattern or decodes the table: none.
    const top = src.split('\n').filter((l) => /^\S/.test(l) && !l.startsWith('//') && !l.startsWith(' *') && !l.startsWith('/**'))
    expect(top.filter((l) => /RegExp\(|\/[^/\s].*\/[gimsuyv]*\s*$|split\(|parseInt/.test(l))).toEqual([])
    expect(src).toContain('if (shown) return shown')
  })

  it('marksWhatTheTableDoesNotHold: the page never asks its engine\'s own classes; a character the table does not know is a mark, whatever this engine knows of it', () => {
    expect(src).not.toMatch(/\\p\{/)
    // U+1C89 is a letter from Unicode 16 on; the table is the Go toolchain's (Unicode 15): a mark here as in the session.
    expect(table.unicode).toBe('15.0.0')
    expect(isHidden(String.fromCodePoint(0x1c89))).toBe(true)
    expect(markHidden('Shelf\t\u1c89 amber 4417').pieces).toEqual([{ text: 'Shelf' }, { mark: '\\t', code: 9 }, { mark: '\\u1C89', code: 0x1c89 }, { text: ' amber 4417' }])
    // The table's ends: the printable ASCII, a letter of each plane the table holds, a surrogate, a line feed, the last code point.
    for (const c of ['a', ' ', '~', 'é', '\u4e00', String.fromCodePoint(0x1d400)]) expect(isHidden(c), c).toBe(false)
    for (const c of ['\n', '\u200b', '\ud800', '\u{10ffff}', '\u0085', '\u{e0001}']) expect(isHidden(c), JSON.stringify(c)).toBe(true)
  })

  it('answers each call alike', () => {
    const zw = String.fromCodePoint(0x200b)
    for (let i = 0; i < 3; i++) {
      const mark = String.fromCodePoint(0xfffd)
      expect(shownText(`a${zw}b${zw}c`)).toBe(`a${mark}b${mark}c`)
      expect(isHidden(zw)).toBe(true)
      expect(isHidden('a')).toBe(false)
      expect(holdsHidden(`x${zw}`)).toBe(true)
      expect(markHidden(`x${zw}y`).hidden).toBe(true)
    }
  })
})
