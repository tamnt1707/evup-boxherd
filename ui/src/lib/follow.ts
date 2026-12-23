/*
 * A conversation that grows stays at its end for whoever is reading the end,
 * and does not move whoever scrolled up. Marked with data-follow, whose value
 * tells one conversation from another; a new one starts at its end.
 */

/** How close to the end still counts as reading it. */
const SLACK = 24;

/** On a narrow window the pane does not scroll by itself; the page does. */
const scroller = (el: Element): Element =>
  el.scrollHeight > el.clientHeight ? el : (document.scrollingElement ?? el);

const atEnd = (el: Element): boolean => el.scrollHeight - el.scrollTop - el.clientHeight < SLACK;

const marked = (root: ParentNode) => root.querySelectorAll<HTMLElement>('[data-follow]');

/** Scrolls the conversation around an element to its end. */
export function toEnd(el: Element): void {
  const pane = el.closest('[data-follow]');
  if (!pane) return;
  const view = scroller(pane);
  view.scrollTop = view.scrollHeight;
}

/** Renders, then moves the readers who were at the end to the new end. */
export function following(root: ParentNode, render: () => void): void {
  const before = new Map(
    // A part that is not drawn has no height and no reader.
    [...marked(root)]
      .filter((el) => el.scrollHeight > 0)
      .map((el) => [el.dataset.follow, atEnd(scroller(el))]),
  );
  render();
  for (const el of marked(root)) {
    if (el.scrollHeight === 0 || before.get(el.dataset.follow) === false) continue;
    const view = scroller(el);
    if (!atEnd(view)) view.scrollTop = view.scrollHeight;
  }
}
