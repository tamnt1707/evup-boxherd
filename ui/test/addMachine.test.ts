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

describe('closing the dialog', () => {
  it('leaves the switch for new machines as it is', async () => {
    vi.stubGlobal('fetch', () => Promise.resolve(new Response(JSON.stringify({ active: false }))));
    const set = vi.fn();
    const findable = {
      state: { on: false },
      action: {},
      instructions: () => [],
      set,
    };
    const root = h('div', {});
    document.body.replaceChildren(root);
    const app = {
      findable,
      render: () => morph(root, [h('div', {}, add.render())]),
      fail: () => undefined,
    } as unknown as App;
    const add = new AddMachine(app);
    await add.start();
    const press = (text: string) =>
      [...root.querySelectorAll('button')].find((b) => b.textContent === text)?.click();

    press(en['ui.find.start']);
    add.close();

    expect(set.mock.calls).toEqual([[true]]);
  });
});

describe('the steps for the other machine', () => {
  it('gives each command in full with a button that copies it', async () => {
    const writeText = vi.fn(() => Promise.resolve());
    vi.stubGlobal('navigator', { clipboard: { writeText } });
    const expires = new Date(Date.now() + 600_000).toISOString();
    vi.stubGlobal('fetch', () =>
      Promise.resolve(
        new Response(JSON.stringify({ active: true, invite: 'bh1.abc-_9', expires })),
      ),
    );
    const root = h('div', {});
    document.body.replaceChildren(root);
    const app = {
      findable: { state: { on: false }, action: {}, instructions: () => [] },
      render: () => morph(root, [h('div', {}, add.render())]),
      fail: () => undefined,
    } as unknown as App;
    const add = new AddMachine(app);
    await add.start();

    const commands = [...root.querySelectorAll('pre.command')].map((p) => p.textContent);
    expect(commands).toEqual([
      expect.stringContaining('scripts/get.sh | sh'),
      'boxherd join bh1.abc-_9',
    ]);
    const press = (at: number) =>
      root.querySelectorAll<HTMLButtonElement>('.steps button')[at]?.click();
    press(1);
    await vi.waitFor(() => expect(writeText).toHaveBeenLastCalledWith('boxherd join bh1.abc-_9'));
    [...root.querySelectorAll('button')]
      .find((b) => b.textContent === en['ui.add.copy_invite'])
      ?.click();
    await vi.waitFor(() => expect(writeText).toHaveBeenLastCalledWith('bh1.abc-_9'));
    add.close();
  });
});
