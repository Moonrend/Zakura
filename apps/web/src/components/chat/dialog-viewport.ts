/**
 * FF DialogContent centers on the layout viewport. The chat dialogs follow the
 * visual viewport instead (--vv-* is kept in sync by lib/visual-viewport), so a
 * mobile keyboard never pushes a dialog off screen.
 */
export const chatDialogViewportClass =
  "top-[calc(var(--vv-offset-top,0px)+var(--vv-height,100dvh)/2)] max-h-[calc(var(--vv-height,100dvh)-2rem)]";
