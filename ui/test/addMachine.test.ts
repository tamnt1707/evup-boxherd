// @vitest-environment jsdom
import { beforeAll, afterEach, describe, expect, it, vi } from 'vitest';
import en from '../../internal/i18n/locales/en/ui.json';
import { h, morph } from '../src/lib/dom';
import { setCatalog } from '../src/lib/i18n';
import type { App } from '../src/lib/view';
import { AddMachine } from '../src/views/addMachine';
import { Findable } from '../src/views/findable';

beforeAll(() => setCatalog('en', en));
afterEach(() => vi.unstubAllGlobals());

describe('the dialog after a machine has joined', () => {
  it('closes and opens that machine', async () => {
    vi.stubGlobal('fetch', () =>
      Promise.resolve(new Response(JSON.stringify({ active: false, alias: 'my box' }))),
    );
    const root = h('div', {});
    document.body.replaceChildren(root);
    const navigate = vi.fn();
    const app = {
      render: () => morph(root, [h('div', {}, add.render())]),
      fail: () => undefined,
      navigate,
      get findable() {
        return findable;
      },
    } as unknown as App;
    const findable = new Findable(app);
    const add = new AddMachine(app);
    await add.start();

    const click = new MouseEvent('click', { bubbles: true, cancelable: true });
    root.querySelector('a')?.dispatchEvent(click);

    expect(navigate).toHaveBeenCalledWith('#/machines/my%20box');
    expect(click.defaultPrevented).toBe(true);
    expect(add.open).toBe(false);
    expect(root.querySelector('dialog')).toBeNull();
  });
});
