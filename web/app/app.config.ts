export default defineAppConfig({
  ui: {
    // The panel stands on the line at the foot of the page (MessageLine, #1270): a panel at least a screen tall (the theme's
    // min-h-svh) would run under the line, and below lg under the bottom bar, and the window would scroll. Lifted at every width.
    dashboardPanel: { slots: { root: 'min-h-0' } },
    // Every modal's, slideover's and drawer's content is marked: while one is open the line is drawn inside the top one, as its last
    // row (MessageLine, #1270). One mark, here, for every dialog; no dialog's template draws the line itself.
    modal: { slots: { content: 'line-host' } },
    slideover: { slots: { content: 'line-host' } },
    drawer: { slots: { content: 'line-host' } },
    // The sidebar (the rail, the full sidebar and the phone's slideover) is drawn on the canvas, a step off the page (main.css).
    dashboardSidebar: { slots: { root: 'bg-canvas', content: 'bg-canvas' } },
    // A solid amber fill carries ink text in both themes: white on signal-500 is 2.94:1 in light.
    button: { compoundVariants: [{ color: 'warning', variant: 'solid', class: 'text-(--ui-color-neutral-900)' }] },
    badge: { compoundVariants: [{ color: 'warning', variant: 'solid', class: 'text-(--ui-color-neutral-900)' }] },
    // Brand palette from docs/design/brand.md: forest for primary actions,
    // terracotta only as the restrained accent (never a status light).
    // Operational status uses its own scales: amber needs-input, green running,
    // and the brand's info and error tokens (web/public/brand/tokens.css).
    // The neutral is ink: the brand's sage at 100 and its ink at 900 (main.css), so every grey of every screen is the brand's.
    colors: {
      primary: 'forest',
      secondary: 'terracotta',
      neutral: 'ink',
      warning: 'signal',
      success: 'active',
      info: 'harbor',
      error: 'brick',
    },
  },
})
