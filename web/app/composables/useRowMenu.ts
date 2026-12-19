import { computed, getCurrentInstance, inject, nextTick, onScopeDispose, provide, ref, watch, type InjectionKey, type Ref, type WritableComputedRef } from 'vue'

export interface RowMenuList {
  /** The row whose More menu is open in the list (`s:<session id>`), or null. */
  readonly open: Ref<string | null>
  /** Whether the menu of the row `id` is open, bound to the current effect scope. */
  use(id: () => string): WritableComputedRef<boolean>
}

/** One list's open row menu (`s:<session id>`), kept by the list rather than by the row. */
const ROW_MENU: InjectionKey<RowMenuList> = Symbol('rowMenu')

/**
 * Makes one list's open-menu state. A row moved from one drawn section to another unmounts in the old section and mounts in the
 * new one in the same flush, keeping its menu open; a row that leaves the drawn list (into folded Exited, behind "and N more",
 * filtered out, or gone) clears `open` once the flush settles so that drawing the row again later never reopens the menu by itself.
 */
export function createRowMenu(): RowMenuList {
  const open = ref<string | null>(null)
  const drawn = new Map<string, number>()

  function settle(key: string) {
    if (open.value !== key || drawn.has(key)) return
    void nextTick(() => {
      if (open.value === key && !drawn.has(key)) open.value = null
    })
  }

  function enter(key: string) {
    drawn.set(key, (drawn.get(key) ?? 0) + 1)
  }

  function leave(key: string) {
    const next = (drawn.get(key) ?? 0) - 1
    if (next > 0) {
      drawn.set(key, next)
      return
    }
    drawn.delete(key)
    settle(key)
  }

  watch(
    open,
    (key) => {
      if (key !== null) settle(key)
    },
    { flush: 'sync' },
  )

  return {
    open,
    use(id: () => string): WritableComputedRef<boolean> {
      let alive = true
      let current = id()
      enter(current)
      watch(
        id,
        (next) => {
          if (!alive || next === current) return
          const prev = current
          current = next
          enter(next)
          leave(prev)
        },
        { flush: 'sync' },
      )
      onScopeDispose(() => {
        if (!alive) return
        alive = false
        leave(current)
      }, true)
      return computed({
        get: () => open.value === id(),
        set: (on: boolean) => {
          if (!alive) return
          const key = id()
          if (on) open.value = key
          else if (open.value === key) open.value = null
        },
      })
    },
  }
}

/**
 * Gives a list one place for its open row menu. A row moves between the list's sections as its state changes (Working, Finished,
 * Needs you, Exited: a turn ending, a question asked), and a row moved into another section is drawn there anew: a menu whose open
 * state lived in the row closed with the row it was opened on, under the person's pointer. Kept here, the menu opens again on the
 * row as it is drawn now while the row stays drawn, and clears once the row leaves the drawn list.
 */
export function provideRowMenu(): Ref<string | null> {
  const list = createRowMenu()
  provide(ROW_MENU, list)
  return list.open
}

/**
 * Whether the menu of the row `id` is open, for a row's UDropdownMenu `v-model:open`. Outside a list that provides the place (a
 * row drawn alone) the state is the row's own. A row being taken away does not close the menu while another section draws it in
 * the same flush; once the flush settles without the row drawn, the list clears it.
 */
export function useRowMenu(id: () => string): WritableComputedRef<boolean> {
  const list = (getCurrentInstance() ? inject(ROW_MENU, null) : null) ?? createRowMenu()
  return list.use(id)
}
