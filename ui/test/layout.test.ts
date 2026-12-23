// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import en from '../../internal/i18n/locales/en/ui.json';
import { h, morph } from '../src/lib/dom';
import { setCatalog } from '../src/lib/i18n';
import type { App, View } from '../src/lib/view';
import { connectView } from '../src/views/connect';
import { Findable } from '../src/views/findable';
import { settingsView } from '../src/views/settings';

beforeAll(() => setCatalog('en', en));
afterEach(() => vi.unstubAllGlobals());

function mount(create: (app: App) => View, state: Record<string, unknown>) {
  const root = h('div', {});
  document.body.replaceChildren(root);
  const app = {
    state: { lang: '', theme: 'system', version: '1', user: 'me', platform: 'linux', ...state },
    render: () => morph(root, [h('div', {}, view.render())]),
    fail: () => undefined,
    reload: () => Promise.resolve(),
    get findable() {
      return findable;
    },
    updates: { render: () => false },
  } as unknown as App;
  const findable = new Findable(app);
  const view = create(app);
  app.render();
  return { root, app, view };
}

const group = (root: HTMLElement, key: string) =>
  root.querySelector<HTMLElement>(`section[data-key="${key}"]`);

const buttons = (from: Element | null | undefined) =>
  [...(from?.querySelectorAll('button') ?? [])].map((b) => b.textContent);

describe('settings: the Claude group', () => {
  const claude = (has_token: boolean) =>
    group(mount(settingsView, { is_host: true, has_token }).root, 'token');

  it('says when no token is set, and has nothing to remove', () => {
    const found = claude(false);
    expect(found?.querySelector('[data-key="token-state"]')?.textContent).toContain(
      en['ui.settings.token_none'],
    );
    expect(buttons(found)).toEqual(['Save token', 'Get a token']);
  });

  it('says when a token is stored, and offers to remove it', () => {
    const found = claude(true);
    const state = found?.querySelector('[data-key="token-state"]');
    expect(state?.textContent).toContain(en['ui.settings.token_stored']);
    expect(buttons(state)).toEqual(['Remove token']);
    expect(found?.querySelector<HTMLInputElement>('#claude-token')?.type).toBe('password');
  });

  it('puts no box inside a box', () => {
    const { root } = mount(settingsView, {
      is_host: true,
      has_token: true,
      mcp: { config: '{}', file: 'f' },
    });
    expect(root.querySelector('.box .box, .box .notice')).toBeNull();
  });
});

describe('connect: the invite group', () => {
  async function connect(is_host: boolean) {
    vi.stubGlobal('fetch', (path: string) => {
      const body = path === '/api/join' ? { state: 'idle' } : { paired: false };
      return Promise.resolve({ ok: true, status: 200, json: () => body });
    });
    const mounted = mount(connectView, { is_host, is_client: false });
    await mounted.view.poll?.();
    mounted.app.render();
    return mounted;
  }

  it('warns a host under the box, before it sends an invite', async () => {
    const found = group((await connect(true)).root, 'invite');
    expect(found?.querySelector('.footer')?.textContent).toContain(en['ui.warn.dual']);
    expect(found?.querySelector('.footer svg')).not.toBeNull();
    expect(buttons(found)).toEqual([en['ui.connect.review']]);
  });

  it('has no such warning elsewhere, and keeps what is being typed', async () => {
    const { root, app } = await connect(false);
    expect(root.textContent).not.toContain(en['ui.warn.dual']);
    const field = root.querySelector<HTMLTextAreaElement>('#invite');
    if (!field) throw new Error('no invite field');
    expect(field.getAttribute('rows')).toBe('2');
    expect(field.getAttribute('aria-describedby')).toBe('invite-hint');
    expect(root.querySelector('#invite-hint')?.textContent).toBe(en['ui.connect.invite_hint']);
    field.focus();
    field.value = 'bh1.half';
    field.dispatchEvent(new Event('input'));
    app.render();
    expect(document.activeElement).toBe(field);
    expect(field.value).toBe('bh1.half');
  });
});

describe('connect: the review step', () => {
  it('puts both warnings in the box, before the Connect button', async () => {
    const plan = { alias: 'mini', host_addrs: ['127.0.0.1'], ssh_command: '' };
    vi.stubGlobal('fetch', (path: string) => {
      const body =
        path === '/api/join/plan'
          ? plan
          : path === '/api/join'
            ? { state: 'idle' }
            : { paired: false };
      return Promise.resolve({ ok: true, status: 200, json: () => body });
    });
    const { root, app, view } = mount(connectView, { is_host: true, is_client: false });
    await view.poll?.();
    app.render();
    group(root, 'invite')
      ?.querySelector('form')
      ?.dispatchEvent(new Event('submit', { cancelable: true }));
    await vi.waitFor(() => expect(group(root, 'changes')).not.toBeNull());
    const found = group(root, 'changes')?.querySelector('.box [data-key="warnings"]');
    expect(found?.textContent).toContain(en['ui.warn.dual']);
    expect(found?.querySelectorAll('svg')).toHaveLength(2);
    const connect = group(root, 'changes')?.querySelector('button[type="submit"]');
    const order = connect && found?.compareDocumentPosition(connect);
    expect((order ?? 0) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });
});
