<script setup lang="ts">
/**
 * The line at the foot of the page (docs/design/system.md, Saying what happened, #1270), as a layout draws it: the page's own row,
 * and, while a dialog, a slideover or a sheet is open and something has been said since, the same row inside the top one as its last
 * row (rule 8.1), so that it can be read and pressed above the dimmed ground. One mechanism for every dialog: the app's config marks
 * the content of every modal, slideover and drawer (`line-host`, app.config.ts), and the row is moved into the top open one; no
 * dialog's own template draws it. The `\` key opens Earlier (Alt+\ from a terminal or a text field), the top dialog's when it has
 * its row.
 */
const row = useLineRow()

interface Host {
  id: string
  el: HTMLElement
  divided: boolean
}
/** The open dialogs' contents, in the order they opened (the portals append to the body): the last is the top one. */
const hosts = shallowRef<Host[]>([])
/** The dialogs in which something was said while they were open: their row stays until they close (rule 8.3). */
const saidIn = shallowRef<ReadonlySet<HTMLElement>>(new Set())
let nextId = 1
const ids = new WeakMap<HTMLElement, string>()

function scan() {
  const found = Array.from(document.querySelectorAll<HTMLElement>('.line-host[data-state="open"]')).filter((el) => !el.classList.contains('line-sheet'))
  const next = found.map((el) => {
    let id = ids.get(el)
    if (!id) {
      id = `dialog-${nextId++}`
      ids.set(el, id)
    }
    return { id, el, divided: el.classList.contains('divide-y') }
  })
  const same = next.length === hosts.value.length && next.every((h, i) => h.el === hosts.value[i]!.el)
  if (!same) hosts.value = next
  const open = new Set(next.map((h) => h.el))
  if ([...saidIn.value].some((el) => !open.has(el))) saidIn.value = new Set([...saidIn.value].filter((el) => open.has(el)))
  // Earlier open in a dialog that closed: nothing stays open.
  if (row.open.value && row.open.value !== 'page' && !next.some((h) => h.id === row.open.value)) row.open.value = null
}

let observer: MutationObserver | undefined
onMounted(() => {
  scan()
  // The portals come and go as the body's children; a closing dialog says so by its data-state first.
  observer = new MutationObserver(scan)
  observer.observe(document.body, { childList: true })
  watch(
    hosts,
    (hs, _, onCleanup) => {
      const states = new MutationObserver(scan)
      for (const h of hs) states.observe(h.el, { attributes: true, attributeFilter: ['data-state'] })
      onCleanup(() => states.disconnect())
    },
    { immediate: true },
  )
})
onBeforeUnmount(() => observer?.disconnect())

const top = computed(() => hosts.value[hosts.value.length - 1])
// From the first thing said while a dialog is open until it closes, the line is drawn inside the top one too.
watch(
  () => row.store.said?.n,
  (n) => {
    scan()
    // The line was emptied (the window's credentials changed): nothing was said, and no dialog gains a row for it.
    if (n === undefined) return
    // Every open dialog gains the row, the top one's in view: when the top one closes, the one under it has its row already, and
    // a failure said meanwhile is not left behind its dimmed ground.
    const fresh = hosts.value.map((h) => h.el).filter((el) => !saidIn.value.has(el))
    if (fresh.length) saidIn.value = new Set([...saidIn.value, ...fresh])
  },
)
const rows = computed(() => hosts.value.filter((h) => saidIn.value.has(h.el)))

/** `\`: Earlier, the top dialog's when one is open (nothing before its row is there), else the page's. */
function openEarlier() {
  if (!row.store.earlier.length) return
  const t = top.value
  if (t) {
    if (saidIn.value.has(t.el)) row.open.value = row.open.value === t.id ? null : t.id
    return
  }
  row.open.value = row.open.value === 'page' ? null : 'page'
}
defineShortcuts({ '\\': openEarlier })
// Alt+\ from a terminal or a text field: one listener, as the layout's Alt chords (the terminal hands Backslash back, ALT_PASSTHROUGH_CODES).
function onAlt(e: KeyboardEvent) {
  if (!e.altKey || e.ctrlKey || e.metaKey || e.shiftKey || e.code !== 'Backslash') return
  e.preventDefault()
  openEarlier()
}
onMounted(() => document.addEventListener('keydown', onAlt))
onBeforeUnmount(() => document.removeEventListener('keydown', onAlt))
</script>

<template>
  <LineRow where="page" />
  <Teleport v-for="h in rows" :key="h.id" :to="h.el">
    <LineRow :where="h.id" dialog :divided="h.divided" />
  </Teleport>
</template>
