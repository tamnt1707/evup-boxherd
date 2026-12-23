/*
 * What a pressed button says about the work it started: it turns while the work
 * runs, then shows a tick or a cross for a moment. The mark is put on again
 * after every render, which knows nothing of it.
 */

type State = 'busy' | 'done' | 'failed';

/** How long the tick or the cross stays. */
const SHOWN_FOR = 1800;

const marks = new Map<Element, { state: State; label: string }>();

let pressed: Element | undefined;

/** Remembers the button of a click while the click is being handled. */
export function watchPresses(): void {
  document.addEventListener(
    'click',
    (event) => {
      pressed = (event.target as Element).closest('button') ?? undefined;
      setTimeout(() => (pressed = undefined));
    },
    true,
  );
}

/** For work whose progress the screen reports for longer than the request. */
export function forgetPress(): void {
  pressed = undefined;
}

export function paint(): void {
  for (const [el, mark] of marks) {
    // A render may hand the element to another button: its label tells.
    if (!el.isConnected || el.textContent !== mark.label) {
      marks.delete(el);
      el.removeAttribute('data-state');
      el.removeAttribute('aria-busy');
      continue;
    }
    el.setAttribute('data-state', mark.state);
    if (mark.state === 'busy') el.setAttribute('aria-busy', 'true');
    else el.removeAttribute('aria-busy');
  }
}

/** Marks the pressed button, if any, and returns how to tell it the outcome. */
export function track(): (ok: boolean) => void {
  const el = pressed;
  pressed = undefined;
  if (!el) return () => undefined;
  const mark = { state: 'busy' as State, label: el.textContent };
  marks.set(el, mark);
  return (ok) => {
    mark.state = ok ? 'done' : 'failed';
    paint();
    setTimeout(() => {
      // A later press of the same button has a mark of its own.
      if (marks.get(el) !== mark) return;
      marks.delete(el);
      el.removeAttribute('data-state');
    }, SHOWN_FOR);
  };
}
