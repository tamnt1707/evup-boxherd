// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import en from '../../internal/i18n/locales/en/ui.json';
import errors from '../../internal/i18n/locales/en/cli.json';
import { h, morph } from '../src/lib/dom';
import { setCatalog } from '../src/lib/i18n';
import type { UpdateState } from '../src/lib/types';
import type { App } from '../src/lib/view';
import { Updates } from '../src/views/updates';

beforeAll(() => setCatalog('en', { ...errors, ...en }));
afterEach(() => vi.unstubAllGlobals());

const base: UpdateState = { current: '1.0.0', auto: true, checked: true, restart: 'ui' };

/** Renders the group for a server that answers each request with the next state. */
async function open(...states: Partial<UpdateState>[]) {
  const calls: string[] = [];
  vi.stubGlobal('fetch', (path: string, init: { method: string; body?: string }) => {
    calls.push(`${init.method} ${path} ${init.body ?? ''}`.trim());
    const next = states.length > 1 ? states.shift() : states[0];
    return Promise.resolve({ ok: true, status: 200, json: () => ({ ...base, ...next }) });
  });
  const root = h('div', {});
  const app = {
    render: () => morph(root, [h('div', {}, updates.render())]),
    fail: () => undefined,
  } as unknown as App;
  const updates: Updates = new Updates(app);
  await updates.check();
  const button = (text: string) =>
    [...root.querySelectorAll('button')].find((b) => b.textContent === text);
  return { root, calls, button };
}

describe('software update', () => {
  it('says up to date, or that it could not check', async () => {
    const current = await open({});
    expect(current.root.textContent).toContain(en['ui.settings.update_current']);
    expect(current.button('Update')).toBeUndefined();
    const failed = await open({ check_error: { code: 'update_check_failed' } });
    expect(failed.root.textContent).toContain(en['ui.settings.update_unknown']);
    expect(failed.root.querySelector('[role=alert]')).toBeNull();
  });

  it('says why a build is not compared, never that it is up to date', async () => {
    const dev = await open({ build: 'development', checked: false });
    expect(dev.root.textContent).toContain(en['ui.settings.update_development']);
    expect(dev.root.textContent).not.toContain(en['ui.settings.update_current']);
    const odd = await open({ build: 'unknown', current: '1.0.0-rc.1', checked: false });
    expect(odd.root.textContent).toContain('1.0.0-rc.1 cannot be compared');
    expect(odd.root.textContent).not.toContain(en['ui.settings.update_current']);
  });

  it('installs only on the click, and says what to do after', async () => {
    const { root, calls, button } = await open(
      { available: '1.1.0' },
      { available: '1.1.0', stage: 'downloading' },
      { installed: '1.1.0' },
    );
    expect(root.textContent).toContain('Version 1.1.0 is available');
    expect(root.querySelector('a')?.textContent).toBe(en['ui.settings.update_notes']);
    expect(calls).toEqual(['POST /api/update/check']);
    button('Update')?.click();
    await vi.waitFor(() => expect(root.textContent).toContain('Stop "boxherd ui"'));
    expect(calls.slice(1)).toEqual(['POST /api/update/install', 'GET /api/update']);
  });

  it('shows the install command when it cannot replace itself', async () => {
    const { root, button } = await open({
      available: '1.1.0',
      blocked: { code: 'update_not_writable', args: { path: '/opt', command: 'curl x | sh' } },
    });
    expect(button('Update')).toBeUndefined();
    expect(root.querySelector('pre.command')?.textContent).toBe('curl x | sh');
  });

  it('switches the daily check off', async () => {
    const { calls, button } = await open({});
    button('Off')?.click();
    await vi.waitFor(() => expect(calls).toContain('PUT /api/settings {"auto_update":false}'));
  });
});

describe('the notice in the sidebar', () => {
  async function card(state: Partial<UpdateState>) {
    vi.stubGlobal('fetch', () =>
      Promise.resolve({ ok: true, status: 200, json: () => ({ ...base, ...state }) }),
    );
    const root = h('div', {});
    const app = {
      render: () => morph(root, [h('div', {}, updates.card())]),
      fail: () => undefined,
    } as unknown as App;
    const updates: Updates = new Updates(app);
    await updates.check();
    return root;
  }

  it('shows only while a newer version waits, with a button to install it', async () => {
    expect((await card({})).textContent).toBe('');
    const root = await card({ available: '1.1.0' });
    expect(root.textContent).toContain('Version 1.1.0 is available');
    expect(root.querySelector('button')?.textContent).toBe('Update');
  });

  it('sends the person to Settings when it cannot install', async () => {
    const root = await card({ available: '1.1.0', blocked: { code: 'update_read_only' } });
    expect(root.querySelector('button')).toBeNull();
    expect(root.querySelector('a')?.getAttribute('href')).toBe('#/settings');
  });
});
