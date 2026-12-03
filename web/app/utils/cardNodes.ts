import { defineComponent, h, type PropType, type VNodeChild } from 'vue'
import type { CardAtom, CardBox, CardLeaf, CardNode } from './cardTree'

// A permission card's leaves and boxes drawn from the session's tree (utils/cardTree.ts), with render functions so that the card holds
// no text node but its pieces' (a template's lists and fragments leave empty text nodes behind). A leaf is one element marked
// `data-card-leaf` (its kind), each run of its text one text node, a line break a `<br data-card-br>`, the mark before a value's
// line break an empty element whose "↵" is generated content; a hidden character's mark, the spaces at a line's end and the break of
// a line drawn in one line each a span of their own, as MarkedText.vue draws them; a tool server's name in the code font. The boxes
// are those the card has always drawn, with their classes and marks: the whole input's list, its rows and the folder, a member's
// name over its value, an object's bordered list, an array's items each under its place, a nested string's inset block.

/** The classes a text value wraps with: anywhere, its own line breaks kept. */
const WRAPS = 'break-all whitespace-break-spaces [overflow-wrap:anywhere]'

function atoms(list: readonly CardAtom[]): VNodeChild[] {
  return list.map((a) => {
    switch (a.t) {
      case 'text':
        return a.s
      case 'br':
        return h('br', { 'data-card-br': '' })
      case 'eol':
        return h('span', { class: "select-none text-muted before:content-['↵']", 'data-line-end': '', 'aria-hidden': 'true' })
      case 'mark':
        return h('span', { class: 'rounded-sm bg-warning/30 px-0.5 text-highlighted', 'data-hidden-mark': '' }, a.s)
      case 'spaces':
        return h('span', { class: 'rounded-sm bg-elevated text-muted', 'data-trailing-spaces': '' }, a.s)
      case 'break':
        return h('span', { class: 'text-muted', 'data-line-break': '' }, a.s)
      case 'code':
        return h('code', { class: 'break-all [overflow-wrap:anywhere] font-mono font-medium' }, atoms(a.atoms))
    }
    return null
  })
}

/** A leaf as an element of its own: `tag`, its classes and marks given by where it stands. */
export function leafNode(leaf: CardLeaf, tag: string, props: Record<string, unknown> = {}) {
  return h(tag, { ...props, 'data-card-leaf': leaf.leaf }, atoms(leaf.atoms))
}

/** A leaf drawn in the page's template: one element, `tag`, its classes and marks the template's. */
export const CardLeafView = defineComponent({
  name: 'CardLeafView',
  props: {
    leaf: { type: Object as PropType<CardLeaf>, required: true },
    tag: { type: String, default: 'span' },
  },
  setup(props) {
    return () => leafNode(props.leaf, props.tag)
  },
})

/** What a box draws: nothing of a node it does not hold leaves no node behind. */
const drawn = (c: VNodeChild) => c !== null

const isLeaf = (n: CardNode | undefined): n is CardLeaf => !!n && 'leaf' in n
const isBox = (n: CardNode | undefined, ...types: string[]): n is CardBox => !!n && 'box' in n && types.includes(n.box)

/** A value inside a box: an object, an array, a nested string or line in its inset, a number, true, false, null as their JSON. */
function nested(n: CardNode): VNodeChild {
  if (isLeaf(n)) return leafNode(n, 'span', { class: 'break-all [overflow-wrap:anywhere]', 'data-permission-json': '' })
  switch (n.box) {
    case 'object':
      return h(
        'dl',
        { class: 'flex min-w-0 flex-col gap-1.5 rounded-md border border-default px-2 py-1.5', 'data-permission-object': '' },
        n.kids.map((m) => {
          const [name, value] = isBox(m, 'member') ? m.kids : []
          return h('div', { class: 'flex min-w-0 flex-col gap-0.5', 'data-permission-member': '' }, [
            isLeaf(name) ? leafNode(name, 'dt', { class: `${WRAPS} text-muted` }) : null,
            h('dd', { class: 'min-w-0' }, value ? [nested(value)] : []),
          ].filter(drawn))
        }),
      )
    case 'array':
      return h(
        'ol',
        { class: 'flex min-w-0 flex-col gap-1.5', 'data-permission-array': '' },
        n.kids.map((item) => {
          const [place, value] = isBox(item, 'item') ? item.kids : []
          return h('li', { class: 'flex min-w-0 flex-col gap-1 rounded-md border border-default px-2 py-1.5', 'data-permission-item': '' }, [
            isLeaf(place) ? leafNode(place, 'span', { class: 'font-sans text-muted', 'data-permission-place': '' }) : null,
            value ? nested(value) : null,
          ].filter(drawn))
        }),
      )
    case 'inset': {
      const leaf = n.kids[0]
      return isLeaf(leaf) ? leafNode(leaf, 'div', { class: `rounded-sm bg-elevated px-1.5 py-1 ${WRAPS}`, 'data-permission-text': leaf.leaf === 'canon' ? 'line' : 'text' }) : null
    }
  }
  return null
}

/** One member of the whole input: the folder ("folder" over it), or a row, its name (none for an empty one) over its value. */
function row(m: CardNode): VNodeChild {
  if (!isBox(m, 'member')) return null
  const [first, second] = m.kids
  if (isLeaf(first) && first.leaf === 'label' && isLeaf(second)) {
    return h('div', { class: 'flex flex-col gap-0.5', 'data-permission-cwd': '' }, [leafNode(first, 'dt', { class: 'text-muted' }), leafNode(second, 'dd', { class: WRAPS })])
  }
  const named = isLeaf(first) && first.leaf === 'name'
  const value = named ? second : first
  return h('div', { class: 'flex flex-col gap-0.5', 'data-permission-row': '' }, [
    named ? leafNode(first, 'dt', { class: `${WRAPS} text-muted` }) : null,
    !value ? null : isLeaf(value) ? leafNode(value, 'dd', { class: WRAPS }) : h('dd', { class: 'min-w-0', 'data-permission-nested': '' }, [nested(value)]),
  ].filter(drawn))
}

/** The whole input: its list, a row a member, in the chat's own scroll. */
export const CardWhole = defineComponent({
  name: 'CardWhole',
  props: {
    whole: { type: Object as PropType<CardBox>, required: true },
    short: { type: Boolean, default: false },
  },
  setup(props) {
    return () =>
      h(
        'dl',
        {
          'data-mono': 'command',
          class: 'flex flex-col gap-1.5 rounded-md bg-default px-2.5 py-2 font-mono text-xs ring-1 ring-default',
          'data-permission-whole': '',
          'data-permission-short': props.short ? 'true' : undefined,
        },
        props.whole.kids.map(row).filter(drawn),
      )
  },
})
