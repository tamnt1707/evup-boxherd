// @vitest-environment jsdom
import { beforeEach, describe, expect, it } from 'vitest';
import { setUpWindow } from '../src/lib/chrome';

const APP = 'Mozilla/5.0 (Macintosh) AppleWebKit/605.1.15 (KHTML, like Gecko) BoxherdApp';

const fire = (target: string, type: string, init: MouseEventInit = {}) =>
  document
    .querySelector(target)
    ?.dispatchEvent(new MouseEvent(type, { bubbles: true, buttons: 1, detail: 1, ...init }));

/** A link with something inside it, alone in the document. */
function link(href: string, doc: Document): HTMLAnchorElement {
  const a = doc.createElement('a');
  a.setAttribute('href', href);
  a.append(doc.createElement('b'));
  doc.body.replaceChildren(a);
  return a;
}

/** A title, and a button with something inside it. */
function fill(doc: Document): void {
  const title = doc.createElement('h1');
  const button = doc.createElement('button');
  button.append(doc.createElement('b'));
  doc.body.replaceChildren(title, button);
}

it('leaves a browser alone', () => {
  const doc = document.implementation.createHTMLDocument();
  const sent: string[] = [];
  fill(doc);
  setUpWindow('Mozilla/5.0 (Macintosh) Safari/605.1.15', doc, (m) => sent.push(m));
  doc.querySelector('h1')?.dispatchEvent(new MouseEvent('dblclick', { bubbles: true }));
  expect(doc.documentElement.dataset.window).toBeUndefined();
  expect(sent).toEqual([]);
  // The browser opens links by itself.
  const a = link('https://ko-fi.com/tamnt', doc);
  expect(a.dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true }))).toBe(
    true,
  );
});

describe('the title bar strip', () => {
  // One set of listeners for the document, as in the page.
  const sent: string[] = [];
  setUpWindow(APP, document, (message) => sent.push(message));

  beforeEach(() => {
    sent.length = 0;
    fill(document);
  });

  it('marks the page', () => {
    expect(document.documentElement.dataset.window).toBe('app');
  });

  it('drags the window once the pressed mouse moves', () => {
    fire('h1', 'mousedown', { clientY: 10 });
    expect(sent).toEqual([]);
    fire('h1', 'mousemove', { clientY: 11 });
    fire('h1', 'mousemove', { clientY: 30 });
    expect(sent).toEqual(['wails:drag']);
  });

  it('zooms on a double click', () => {
    fire('h1', 'dblclick', { clientY: 10 });
    expect(sent).toEqual(['wails:drag:doubleclick']);
  });

  it.each([
    ['a control', 'b', 10, 1],
    ['the content below it', 'h1', 52, 1],
    ['another mouse button', 'h1', 10, 2],
  ])('does not drag from %s', (_, target, clientY, buttons) => {
    const button = buttons === 1 ? 0 : 2;
    fire(target, 'mousedown', { clientY, buttons, button });
    fire(target, 'mousemove', { clientY, buttons });
    expect(sent).toEqual([]);
  });

  // The webview would do nothing with target=_blank, and would put any other
  // link in place of the app.
  it('asks the app to open a link to the web, and stays on the page', () => {
    const a = link('https://ko-fi.com/tamnt', document);
    const click = new MouseEvent('click', { bubbles: true, cancelable: true });
    a.querySelector('b')?.dispatchEvent(click);
    expect(click.defaultPrevented).toBe(true);
    expect(sent).toEqual(['open:https://ko-fi.com/tamnt']);
  });

  it('leaves its own links to the page', () => {
    const a = link('#/jobs', document);
    const click = new MouseEvent('click', { bubbles: true, cancelable: true });
    a.dispatchEvent(click);
    expect(click.defaultPrevented).toBe(false);
    expect(sent).toEqual([]);
  });

  it.each(['contextmenu', 'dragstart'])('keeps %s from leading the window away', (type) => {
    const event = new MouseEvent(type, { bubbles: true, cancelable: true });
    link('https://ko-fi.com/tamnt', document).dispatchEvent(event);
    expect(event.defaultPrevented).toBe(true);
    expect(sent).toEqual([]);
  });

  it('forgets a press that was released', () => {
    fire('h1', 'mousedown', { clientY: 10 });
    fire('h1', 'mouseup', { clientY: 10, buttons: 0 });
    fire('h1', 'mousemove', { clientY: 10, buttons: 0 });
    expect(sent).toEqual([]);
  });
});
