import { computed, ref } from 'vue'

/**
 * Whether the list of sessions and runs is drawn now: the sidebar's at desktop widths while it is not folded to its rail, or the
 * Sessions page's on a phone (SessionSidebar, which counts itself in and out). The list shows what a stop, a start or a mark did. A
 * caller that acts on a session or a run from anywhere (the command palette) says what it did on the line only while the list is
 * not in view (docs/design/system.md, Saying what happened: an action whose result is in view says nothing).
 */
const drawn = ref(0)

export function useSessionsListShown() {
  return {
    shown: computed(() => drawn.value > 0),
    enter: () => void drawn.value++,
    leave: () => void (drawn.value = Math.max(0, drawn.value - 1)),
  }
}
