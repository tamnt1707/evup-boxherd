// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { h } from '../src/lib/dom';
import { forgetPress, watchPresses } from '../src/lib/feedback';
import { Action, type App } from '../src/lib/view';

beforeAll(watchPresses);
afterEach(() => vi.useRealTimers());

const app = { render: () => undefined, fail: () => undefined } as unknown as App;

/** A button on the page that runs work as a screen's buttons do. */
function press(work: () => Promise<void>, before: () => void = () => undefined) {
  const action = new Action(app);
  const button = h(
    'button',
    {
      onclick: () => {
        before();
        void action.run(work);
      },
    },
    'Save',
  );
  document.body.replaceChildren(button);
  button.click();
  return button;
}

describe('what a pressed button says', () => {
  it('turns, then shows a tick that goes away', async () => {
    vi.useFakeTimers();
    let finish: () => void = () => undefined;
    const button = press(() => new Promise<void>((done) => (finish = done)));
    expect(button.getAttribute('data-state')).toBe('busy');
    expect(button.getAttribute('aria-busy')).toBe('true');

    finish();
    await vi.advanceTimersByTimeAsync(0);
    expect(button.getAttribute('data-state')).toBe('done');
    expect(button.hasAttribute('aria-busy')).toBe(false);
    await vi.advanceTimersByTimeAsync(2000);
    expect(button.hasAttribute('data-state')).toBe(false);
  });

  it('shows a cross when the work fails', async () => {
    const button = press(() => Promise.reject(new Error('no')));
    await vi.waitFor(() => expect(button.getAttribute('data-state')).toBe('failed'));
  });

  it('says nothing when the screen reports the work itself', async () => {
    const button = press(() => Promise.resolve(), forgetPress);
    await Promise.resolve();
    expect(button.hasAttribute('data-state')).toBe(false);
  });
});
