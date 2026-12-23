/*
 * A very small DOM builder with in-place updates. Text is only ever added as
 * text nodes. Re-rendering patches the existing elements, so focus, caret,
 * scroll position and Vietnamese IME composition survive the polling.
 */

export type Child = Node | string | number | false | null | undefined | Child[];

type Handler = ((event: Event) => void) | undefined;

export type Props = Record<string, string | number | boolean | Handler | null | undefined>;

const SVG = 'http://www.w3.org/2000/svg';
const SVG_TAGS = new Set(['svg', 'path', 'rect', 'circle', 'polyline', 'title']);
const HANDLERS = [
  'onclick',
  'oninput',
  'onchange',
  'onsubmit',
  'onclose',
  'oncancel',
  'oncontextmenu',
  'onkeydown',
  'ontoggle',
] as const;

type Controlled = HTMLInputElement & { controlled?: { value?: string; checked?: boolean } };

export function h(tag: string, props: Props = {}, ...children: Child[]): HTMLElement {
  const el = (
    SVG_TAGS.has(tag) ? document.createElementNS(SVG, tag) : document.createElement(tag)
  ) as HTMLElement;
  let value: string | undefined;
  let checked: boolean | undefined;
  for (const [name, v] of Object.entries(props)) {
    if (typeof v === 'function') {
      (el as unknown as Record<string, Handler>)[name] = v;
    } else if (name === 'value') {
      value = v === null || v === undefined ? '' : String(v);
    } else if (name === 'checked') {
      checked = v === true;
    } else if (v !== false && v !== null && v !== undefined) {
      el.setAttribute(name, v === true ? '' : String(v));
    }
  }
  append(el, children);
  if (value !== undefined || checked !== undefined) {
    const input = el as Controlled;
    input.controlled = {};
    if (value !== undefined) input.controlled.value = input.value = value;
    if (checked !== undefined) input.controlled.checked = input.checked = checked;
  }
  return el;
}

function append(parent: Node, children: Child[]): void {
  for (const child of children) {
    if (Array.isArray(child)) append(parent, child);
    else if (child instanceof Node) parent.appendChild(child);
    else if (child !== false && child !== null && child !== undefined)
      parent.appendChild(document.createTextNode(String(child)));
  }
}

function sameKind(a: Node, b: Node): boolean {
  if (a.nodeName !== b.nodeName) return false;
  if (!(a instanceof Element) || !(b instanceof Element)) return true;
  return a.getAttribute('data-key') === b.getAttribute('data-key');
}

/** Makes the children of parent look like children, reusing what is there. */
export function morph(parent: Node, children: Node[]): void {
  children.forEach((next, i) => {
    const current = parent.childNodes[i];
    if (current && sameKind(current, next)) {
      patch(current, next);
      return;
    }
    // A keyed element may have moved further down the list.
    const moved = Array.from(parent.childNodes)
      .slice(i + 1)
      .find((n) => n instanceof Element && n.hasAttribute('data-key') && sameKind(n, next));
    if (moved) {
      parent.insertBefore(moved, current ?? null);
      patch(moved, next);
    } else {
      parent.insertBefore(next, current ?? null);
    }
  });
  while (parent.childNodes.length > children.length) parent.lastChild?.remove();
}

function patch(current: Node, next: Node): void {
  if (!(current instanceof Element) || !(next instanceof Element)) {
    if (current.textContent !== next.textContent) current.textContent = next.textContent;
    return;
  }
  for (const { name } of Array.from(current.attributes)) {
    // "open" belongs to the browser: it tracks dialogs and disclosures.
    if (name !== 'open' && !next.hasAttribute(name)) current.removeAttribute(name);
  }
  for (const { name, value } of Array.from(next.attributes)) {
    if (name !== 'open' && current.getAttribute(name) !== value) current.setAttribute(name, value);
  }
  const from = next as unknown as Record<string, Handler>;
  const to = current as unknown as Record<string, Handler>;
  for (const name of HANDLERS) if (from[name] || to[name]) to[name] = from[name] ?? undefined;

  morph(current, Array.from(next.childNodes));

  const wanted = (next as Controlled).controlled;
  if (wanted) {
    const input = current as Controlled;
    input.controlled = wanted;
    if (wanted.value !== undefined && input.value !== wanted.value) input.value = wanted.value;
    if (wanted.checked !== undefined) input.checked = wanted.checked;
  }
}
