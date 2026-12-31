import { describe, expect, it } from 'vitest'
import { enterLine, folderChips, folderName, readLine, keepLine, keyLetters, lettersProblem, placeKey, restsPageKeys, whoLine, type EnterState } from './newWork'

const key = (key: string, over = {}) => ({ key, ctrlKey: false, metaKey: false, altKey: false, ...over })

describe('the keys the box keeps from the page behind it', () => {
  it('a letter, a digit or a sign outside its text fields', () => {
    for (const k of ['n', 'S', '1', '/', '[', '?', 'ü']) expect(restsPageKeys(key(k), false), k).toBe(true)
  })
  it('nothing typed in a field, no chord, and no key that has a name', () => {
    expect(restsPageKeys(key('n'), true)).toBe(false)
    for (const chord of ['ctrlKey', 'metaKey', 'altKey']) expect(restsPageKeys(key('n', { [chord]: true }), false), chord).toBe(false)
    for (const k of ['Escape', 'Tab', 'Enter', 'ArrowDown', 'F2']) expect(restsPageKeys(key(k), false), k).toBe(false)
  })
})

const LIVE: EnterState = { starting: false, blocked: false, tooLong: false, argWants: false, words: true, takesWords: true, shell: false, agent: 'Claude Code', folder: '/home/me/shop-web', branch: 'main', yolo: 'off', args: false, phone: false }
const said = (over: Partial<EnterState> = {}) => enterLine({ ...LIVE, ...over }).map((p) => p.text).join('')

describe('the line beside Enter', () => {
  it('names the agent, the folder, its branch and whether it asks', () => {
    expect(said()).toBe('Enter starts Claude Code in shop-web, on main. It asks first.')
    expect(said({ yolo: 'on' })).toBe('Enter starts Claude Code in shop-web, on main, with Yolo: it runs without asking.')
    expect(said({ yolo: 'none' })).toBe('Enter starts Claude Code in shop-web, on main.')
    expect(said({ branch: undefined })).toBe('Enter starts Claude Code in shop-web. It asks first.')
    expect(said({ folder: '', branch: undefined })).toBe('Enter starts Claude Code. It asks first.')
    expect(said({ way: 'protocol' })).toBe('Enter starts Claude Code in shop-web, on main, in Chat. It asks first.')
    expect(said({ way: 'terminal', yolo: 'on' })).toBe('Enter starts Claude Code in shop-web, on main, in its terminal, with Yolo: it runs without asking.')
    expect(said({ args: true })).toBe('Enter starts Claude Code in shop-web, on main, with your arguments.')
  })
  it('gives the folder its whole path, and makes the way alone a button', () => {
    const parts = enterLine({ ...LIVE, way: 'protocol' })
    expect(parts.find((p) => p.kind === 'folder')).toEqual({ text: 'shop-web', kind: 'folder', title: '/home/me/shop-web' })
    expect(parts.filter((p) => p.kind === 'way').map((p) => p.text)).toEqual(['in Chat'])
    expect(parts.filter((p) => p.kind === 'strong').map((p) => p.text)).toEqual(['Claude Code'])
  })
  it('says why Enter starts nothing, the first reason that holds', () => {
    const off: Partial<EnterState> = { starting: true, blocked: true, tooLong: true, argWants: true, words: false, takesWords: false }
    const inOrder: Array<[keyof EnterState, string]> = [
      ['starting', 'A start is on its way.'],
      ['blocked', 'Nothing starts in this folder.'],
      ['argWants', 'An argument has no value yet: nothing starts.'],
      ['words', 'No words yet: Enter does nothing, Start opens it and waits.'],
      ['takesWords', 'Enter does nothing: Claude Code takes no first words. Start opens it, and your words stay here.'],
    ]
    for (const [key, words] of inOrder) {
      expect(said(off), key).toBe(words)
      off[key] = LIVE[key] as never
    }
    expect(said({ tooLong: true })).toBe('The words are too long: nothing starts.')
  })
  it('a shell with no words opens on Enter; with words it takes none of them', () => {
    const shell = { shell: true, takesWords: false, agent: 'Shell', yolo: 'none' as const }
    expect(said({ ...shell, words: false })).toBe('Enter opens a shell in shop-web, on main.')
    expect(said({ ...shell, words: false, phone: true })).toBe('Opens a shell in shop-web, on main.')
    expect(said({ ...shell, words: false, branch: undefined, args: true })).toBe('Enter opens a shell in shop-web, with your arguments.')
    expect(said(shell)).toBe('Enter does nothing: a shell takes no first words. Start opens it, and your words stay here.')
    expect(said({ ...shell, words: false, blocked: true })).toBe('Nothing starts in this folder.')
  })
  it('on a phone names no key and begins with the verb', () => {
    expect(said({ phone: true })).toBe('Starts Claude Code in shop-web, on main. It asks first.')
    expect(said({ phone: true, words: false })).toBe('No words yet: Start opens it and waits.')
    expect(said({ phone: true, takesWords: false })).toBe('Claude Code takes no first words. Start opens it, and your words stay here.')
  })
  it('in no state says "asks first" with arguments typed or without a recipe, "Enter starts" when it would not, or "not in git"', () => {
    const flip = [true, false]
    for (const starting of flip) for (const blocked of flip) for (const tooLong of flip) for (const words of flip) for (const takesWords of flip) for (const args of flip) for (const argWants of flip) for (const phone of flip) for (const yolo of ['on', 'off', 'none'] as const) for (const branch of ['main', undefined]) {
      const line = said({ starting, blocked, tooLong, words, takesWords, args, argWants, phone, yolo, branch })
      const live = !starting && !blocked && !tooLong && !argWants && words && takesWords
      expect(/^(Enter s|S)tarts /.test(line)).toBe(live)
      expect(line.includes('asks first')).toBe(live && !args && yolo === 'off')
      expect(line).not.toContain('git')
      if (phone) expect(line).not.toContain('Enter')
    }
  })
  it("a folder's name is the last of its path", () => {
    expect(['/a/shop', '/a/shop/', '/', '~/shop', 'shop'].map(folderName)).toEqual(['shop', 'shop', '/', 'shop', 'shop'])
  })
})

describe('the chips under Where', () => {
  const used = ['/w/shop', '/w/notes', '/w/api', '/x/shop', '/w/zoo'].map((path) => ({ path }))
  const labels = (...a: Parameters<typeof folderChips>) => folderChips(...a).map((c) => c.label)
  it('stand in the order of their names, two of one name with the folder above them', () => {
    expect(labels(used, null, false)).toEqual(['api', 'notes', 'w/shop', 'x/shop', 'zoo'])
    expect(labels([...used].reverse(), null, false)).toEqual(['api', 'notes', 'w/shop', 'x/shop', 'zoo'])
  })
  it('on a phone are the three used last, in the same order', () => {
    expect(labels(used, null, true)).toEqual(['api', 'notes', 'shop'])
  })
  it('hold the chosen folder that is not among them at the end, and one that is once', () => {
    expect(labels(used.slice(0, 2), { path: '/a/first' }, false)).toEqual(['notes', 'shop', 'first'])
    expect(labels(used.slice(0, 2), { path: '/a/shop', branch: 'pay' }, false)).toEqual(['notes', 'w/shop', 'a/shop'])
    expect(labels(used.slice(0, 2), { path: '/w/shop' }, false)).toEqual(['notes', 'shop'])
    expect(labels([], { path: '/' }, false)).toEqual(['/'])
  })
  it('the line under a typed folder says what was read of it', () => {
    const read = { asked: '/a', path: '/a', state: 'allowed' }
    expect(readLine({ ...read, git: true, branch: 'main' })).toBe('git, main')
    expect(readLine({ ...read, git: true })).toBe('git, no branch checked out')
    expect(readLine(read)).toBe('not in git')
    expect(readLine({ ...read, state: 'missing' })).toBe('')
    expect(readLine(null)).toBe('')
  })
})

describe('the line under Who', () => {
  const work = { model: '', effort: '', account: 'Work', usage: ['5-hour 12%'], args: false }
  it('says the model, the effort, the account with what is left of it, and that arguments are typed', () => {
    expect(whoLine(work)).toBe('Its own model, on Work, 5-hour 12%')
    expect(whoLine({ ...work, model: 'opus', effort: 'high', args: true })).toBe('opus, high effort, on Work, 5-hour 12%, with your arguments')
    expect(whoLine({ ...work, effort: 'low', account: '', usage: [] })).toBe('Its own model, low effort')
  })
  it('says nothing of what the agent has none of, and "As it comes" where nothing is set', () => {
    expect(whoLine({ usage: [], args: false })).toBe('As it comes')
    expect(whoLine({ usage: [], args: true })).toBe('With your arguments')
    expect(whoLine({ usage: [], effort: 'high', args: false })).toBe('High effort')
    expect(whoLine({ usage: ['Reading…'], args: false })).toBe('Reading…')
  })
})

describe('the letters of a new project', () => {
  it('are capitals and digits, two to six, a letter first', () => {
    expect(keyLetters('sh-op 1é')).toBe('SHOP1')
    expect(keyLetters('abcdefgh')).toBe('ABCDEF')
    for (const ok of ['SA', 'SHOP', 'A1', 'ABCDEF']) expect(lettersProblem(ok)).toBe('')
    for (const bad of ['', 'S', '1A', 'ABCDEFG', 'sa']) expect(lettersProblem(bad)).toBe('Two to six letters or digits, a letter first.')
  })
})

describe("the box's switch", () => {
  const key = (code: string, o: Partial<KeyboardEvent> = {}) => ({ key: '¡', code, altKey: true, ctrlKey: false, metaKey: false, shiftKey: false, ...o })
  it('Alt 1 and Alt 2 move it; Alt 3, another modifier beside Alt and a plain digit move nothing', () => {
    expect([placeKey(key('Digit1')), placeKey(key('Digit2'))]).toEqual(['start', 'keep'])
    for (const e of [key('Digit3'), key('KeyN'), key('Digit1', { ctrlKey: true }), key('Digit2', { shiftKey: true }), key('Digit2', { metaKey: true }), key('Digit2', { altKey: false })]) expect(placeKey(e)).toBeUndefined()
  })
  const text = (o: Partial<Parameters<typeof keepLine>[0]> = {}) => keepLine({ keeping: false, blocked: false, words: true, lettersWrong: false, folder: '/w/shop-web', phone: false, ...o }).map((p) => p.text).join('')
  it('on Keep the line says that Enter only keeps it and that nothing starts', () => {
    expect(text()).toBe('Enter only keeps it, as a ticket in shop-web. Nothing starts. It waits in Dispatch.')
    expect(text({ phone: true })).toBe('Keeps it as a ticket in shop-web. Nothing starts. It waits in Dispatch.')
    expect(text({ words: false })).toBe('No words yet: Enter does nothing.')
    expect(text({ lettersWrong: true })).toBe('The letters are not a key yet: nothing is kept.')
    expect(text({ blocked: true })).toBe('Nothing is kept for this folder.')
    expect(text({ keeping: true, words: false })).toBe('It is being kept.')
  })
})
