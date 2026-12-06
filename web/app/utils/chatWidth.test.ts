import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import { CHAT_WIDTH_DEFAULT, CHAT_WIDTH_KEY, CHAT_WIDTHS, chatWidthClasses, chatWidthOf } from './chatWidth'

// How wide a chat's conversation runs (#1251): a person's choice in Settings, The app, kept in this browser. The app's vitest mounts
// no component: the rule is the functions here, and the sources are checked for the bindings that apply it; what a page shows is
// chat-width.spec.ts's.

const view = readFileSync(new URL('../components/ChatView.vue', import.meta.url), 'utf8')
const about = readFileSync(new URL('../components/AboutCard.vue', import.meta.url), 'utf8')
const useWidth = readFileSync(new URL('../composables/useChatWidth.ts', import.meta.url), 'utf8')
const template = (src: string) => src.slice(src.indexOf('<template>'))

describe('the chat width', () => {
  it('offersThreeWidthsLeftFirst: Left, Centred and Full width, in that order, Left the default', () => {
    expect(CHAT_WIDTHS).toEqual([
      { label: 'Left', value: 'left' },
      { label: 'Centred', value: 'centred' },
      { label: 'Full width', value: 'full' },
    ])
    expect(CHAT_WIDTH_DEFAULT).toBe('left')
  })

  it('readsAnUnknownValueAsTheDefault: each stored value names its width; nothing stored, or anything else, is Left', () => {
    expect(chatWidthOf('left')).toBe('left')
    expect(chatWidthOf('centred')).toBe('centred')
    expect(chatWidthOf('full')).toBe('full')
    for (const v of [null, undefined, '', 'centered', 'Left', 'wide', ' full', '{"w":"full"}']) expect(chatWidthOf(v), String(v)).toBe('left')
  })

  it('givesEachWidthItsClasses: Left and Centred stop the rows at 72rem and the foot at 72rem with its sides, Centred in the middle; Full width gives none', () => {
    expect(chatWidthClasses('left')).toEqual({ rows: 'max-w-6xl', foot: 'max-w-[74.5rem]' })
    expect(chatWidthClasses('centred')).toEqual({ rows: 'mx-auto w-full max-w-6xl', foot: 'mx-auto max-w-[74.5rem]' })
    expect(chatWidthClasses('full')).toEqual({ rows: '', foot: '' })
    // The foot's parts keep 1.25rem sides of their own (the scroller's are the rows'), so the foot's bound is the rows' and those sides.
    expect(view).toContain("'overflow-y-auto px-5 pt-3 pb-3 max-sm:px-3'")
    expect(view).toContain('class="px-5 pt-2.5 max-sm:px-3" data-chat-permission-away')
    expect(view).toContain('class="px-5 max-sm:px-3 [&_[data-quick-reply]]:mt-2.5" data-chat-ask')
  })

  it('boundsTheRowsAndTheFootAlikeButNeverATile: the chat reads the one choice and gives its rows and its foot their classes', () => {
    const t = template(view)
    expect(view).toContain('const chatWidth = useChatWidth()')
    expect(view).toContain('const widthClasses = computed(() => chatWidthClasses(chatWidth.value))')
    // The rows: a tile keeps its own gap and no bound.
    expect(t).toContain(`<div class="flex flex-col" :class="tile ? 'gap-2' : widthClasses.rows" data-chat-rows>`)
    // The foot: its border runs the column's width; what it holds (the amber line, the card, the box and its keys) is bounded.
    expect(t).toMatch(/data-chat-foot>\s*(<!--[^]*?-->\s*)?<div :class="widthClasses\.foot" data-chat-foot-width>\s*<div v-if="askAway && openAsk"/)
    const inner = t.slice(t.indexOf('data-chat-foot-width>'))
    expect(inner.indexOf('data-chat-ask')).toBeGreaterThan(-1)
    expect(inner.indexOf('<ChatComposer')).toBeGreaterThan(inner.indexOf('data-chat-ask'))
  })

  it('isKeptInThisBrowserAndShownInTheApp: the choice is read from and written to local storage, and Settings shows it as a select of the three', () => {
    expect(CHAT_WIDTH_KEY).toBe('conductor.chatWidth')
    expect(useWidth).toContain("useState<ChatWidth>('chatWidth', () => chatWidthOf(import.meta.client ? readStored() : null))")
    expect(useWidth).toContain('localStorage.getItem(CHAT_WIDTH_KEY)')
    expect(useWidth).toContain('localStorage.setItem(CHAT_WIDTH_KEY, width.value)')
    // Settings, The app: one field named Chat width, no line under it, the page's own select for a choice of a few.
    expect(template(about)).toContain('<UFormField label="Chat width" :ui="SETTINGS_FIELD_UI" data-chat-width-setting>')
    expect(template(about)).toContain('<USelect v-model="chatWidth" :items="CHAT_WIDTHS" class="w-full" aria-label="Chat width" data-chat-width-select />')
    expect(template(about)).not.toMatch(/label="Chat width"[^>]*description=/)
    expect(about).toContain('const chatWidth = useChatWidth()')
  })
})
