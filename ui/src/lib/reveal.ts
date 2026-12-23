/*
 * Brings a part of a screen into view, or focuses a control of it, as soon as
 * it is drawn: the screen it is on may still be loading.
 */

/** How long to wait for it before giving up, so focus never jumps much later. */
const PATIENCE = 5000;

let wanted: { selector: string; focus: boolean; until: number } | undefined;

export function reveal(selector: string, { focus = true } = {}): void {
  wanted = { selector, focus, until: Date.now() + PATIENCE };
}

/** Called after every render. */
export function applyReveal(root: ParentNode): void {
  if (!wanted) return;
  const found = root.querySelector<HTMLElement>(wanted.selector);
  if (Date.now() > wanted.until) wanted = undefined;
  if (!wanted || !found) return;
  const folded = found.closest('details');
  if (folded) folded.open = true;
  if (wanted.focus) {
    found.focus();
    // A hidden control refuses focus; try again at the next render.
    if (document.activeElement !== found) return;
  } else if ('scrollIntoView' in found) found.scrollIntoView({ block: 'nearest' });
  wanted = undefined;
}

/** A part of the detail that shows this machine or job, and no other. */
export const inDetail = (name: string, selector: string): string =>
  `.pane-detail[data-key=${JSON.stringify(`detail ${name}`)}] ${selector}`;
