/*
 * The window of the Mac app has no title bar of its own: the page reaches the
 * top edge, under the traffic lights. In that window, and only there, the page
 * lets the desktop show through the sidebar and moves the window when its top
 * strip is dragged. Links to the web open in the browser, not in the window.
 */

/** What app/main.go puts in the user agent of its window. */
const MARK = 'BoxherdApp';

/** The height of the title bar with inset traffic lights, in CSS pixels. */
const STRIP = 52;

const CONTROLS = 'a, button, input, select, textarea, label, summary, dialog, [role="menu"]';

/** Pages of the app are addressed by their hash; these leave it. */
const WEB = 'a[href^="https:"], a[href^="http:"]';

type Send = (message: string) => void;

/** The bridge that Wails adds to its webview; no runtime script is needed. */
const toWails: Send = (message) =>
  (
    window as unknown as {
      webkit?: { messageHandlers?: { external?: { postMessage: Send } } };
    }
  ).webkit?.messageHandlers?.external?.postMessage(message);

const webLink = (event: Event): HTMLAnchorElement | null =>
  event.target instanceof Element ? event.target.closest<HTMLAnchorElement>(WEB) : null;

const inStrip = (event: MouseEvent): boolean =>
  event.button === 0 &&
  event.clientY < STRIP &&
  event.target instanceof Element &&
  !event.target.closest(CONTROLS);

export function setUpWindow(
  userAgent: string = navigator.userAgent,
  doc: Document = document,
  send: Send = toWails,
): void {
  if (!userAgent.includes(MARK)) return;
  doc.documentElement.dataset.window = 'app';

  // The webview would do nothing with target=_blank, and would put any other
  // link in place of the app, as would its context menu or a dropped link.
  doc.addEventListener('click', (event) => {
    const link = webLink(event);
    if (!link) return;
    event.preventDefault();
    send(`open:${link.getAttribute('href') ?? ''}`);
  });
  for (const type of ['contextmenu', 'dragstart']) {
    doc.addEventListener(type, (event) => {
      if (webLink(event)) event.preventDefault();
    });
  }

  // The drag starts when the pressed mouse moves, so a click stays a click.
  let armed = false;
  doc.addEventListener('mousedown', (event) => {
    armed = event.detail === 1 && inStrip(event);
    if (armed) event.preventDefault(); // or the drag would select text
  });
  doc.addEventListener('mousemove', (event) => {
    if (armed && event.buttons === 1) send('wails:drag');
    armed = false;
  });
  doc.addEventListener('mouseup', () => (armed = false));
  doc.addEventListener('dblclick', (event) => {
    if (inStrip(event)) send('wails:drag:doubleclick');
  });
}
