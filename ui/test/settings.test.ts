// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import en from '../../internal/i18n/locales/en/ui.json';
import { h, morph } from '../src/lib/dom';
import { setCatalog } from '../src/lib/i18n';
import type { CommandState } from '../src/lib/types';
import type { App } from '../src/lib/view';
import { Findable } from '../src/views/findable';
import { settingsView } from '../src/views/settings';

beforeAll(() => setCatalog('en', en));
afterEach(() => vi.unstubAllGlobals());

/** Renders Settings on a host whose server answers the terminal request with opened. */
function open(opened: boolean) {
  const calls: string[] = [];
  vi.stubGlobal('fetch', (path: string, init: { method: string }) => {
    calls.push(`${init.method} ${path}`);
    const body = { opened, command: 'claude setup-token' };
    return Promise.resolve({ ok: true, status: 200, json: () => body });
  });
  const root = h('div', {});
  const app = {
    state: {
      is_host: true,
      is_client: false,
      has_token: false,
      lang: '',
      theme: 'system',
      version: '1',
    },
    render: () => {
      morph(root, [h('div', {}, view.render())]);
    },
    fail: () => undefined,
    reload: () => Promise.resolve(),
    get findable() {
      return findable;
    },
    updates: { render: () => false },
  } as unknown as App;
  const findable = new Findable(app);
  const view = settingsView(app);
  app.render();
  const button = (text: string) =>
    [...root.querySelectorAll('button')].find((b) => b.textContent === text);
  const click = (text: string) => {
    const found = button(text);
    if (!found) throw new Error(`no button ${text}`);
    found.click();
  };
  const field = () => {
    const found = root.querySelector<HTMLInputElement>('#claude-token');
    if (!found) throw new Error('no token field');
    return found;
  };
  const press = async (text: string) => {
    click(text);
    await vi.waitFor(() => expect(button('Get a token')?.disabled).toBe(false));
  };
  return { root, calls, button, click, field, press };
}

describe('settings: get a token', () => {
  it('has the token field above the button', () => {
    const { button, field } = open(true);
    const order = button('Get a token')?.compareDocumentPosition(field()) ?? 0;
    expect(order & Node.DOCUMENT_POSITION_PRECEDING).toBeTruthy();
  });

  it('opens a terminal and leaves the token field alone', async () => {
    const { root, calls, field, press } = open(true);
    const before = field();
    before.value = 'half typed';
    before.dispatchEvent(new Event('input'));
    await press('Get a token');
    await press('Get a token');
    expect(calls).toEqual(['POST /api/token/terminal', 'POST /api/token/terminal']);
    expect(field()).toBe(before);
    expect(field().value).toBe('half typed');
    expect(root.textContent).toContain(en['ui.settings.token_opened']);
    expect(root.querySelector('pre.command')).toBeNull();
  });

  it('shows the command with a copy button when no terminal opens', async () => {
    const written: string[] = [];
    vi.stubGlobal('navigator', {
      clipboard: { writeText: (text: string) => Promise.resolve(void written.push(text)) },
    });
    const { root, button, click, press } = open(false);
    expect(root.querySelector('pre.command')).toBeNull();
    await press('Get a token');
    expect(root.querySelector('pre.command')?.textContent).toBe('claude setup-token');
    click('Copy');
    await vi.waitFor(() => expect(button('Copied')).toBeDefined());
    expect(written).toEqual(['claude setup-token']);
  });
});

/** Renders Settings with the given roles and records what the app is asked to do. */
function withRoles(is_host: boolean, is_client: boolean) {
  const calls: string[] = [];
  vi.stubGlobal('fetch', (path: string, init: { method: string; body?: string }) => {
    calls.push(`${init.method} ${path} ${init.body ?? ''}`);
    return Promise.resolve({ ok: true, status: 200, json: () => ({ ok: true }) });
  });
  const root = h('div', {});
  const went: string[] = [];
  const app = {
    state: { is_host, is_client, has_token: false, lang: '', theme: 'system', version: '1' },
    render: () => {
      morph(root, [h('div', {}, view.render())]);
    },
    fail: () => undefined,
    reload: () => Promise.resolve(),
    navigate: (hash: string) => went.push(hash),
    get findable() {
      return findable;
    },
    updates: { render: () => false },
  } as unknown as App;
  const findable = new Findable(app);
  const view = settingsView(app);
  app.render();
  const button = () =>
    [...root.querySelectorAll('button')].find((b) => b.textContent === en['ui.settings.host_too']);
  return { root, calls, went, button };
}

describe('settings: the second role', () => {
  it('offers the host role to a client, with the warning', async () => {
    const { root, calls, went, button } = withRoles(false, true);
    expect(root.textContent).toContain(en['ui.warn.dual']);
    button()?.click();
    await vi.waitFor(() => expect(went).toEqual(['#/machines']));
    expect(calls).toEqual(['POST /api/role {"role":"host"}']);
  });

  it('does not offer it to a host, or before there is a role', () => {
    for (const [host, client] of [
      [true, false],
      [true, true],
      [false, false],
    ] as const) {
      expect(withRoles(host, client).button()).toBeUndefined();
    }
  });
});

/** Renders Settings on a host that says how to connect Claude Desktop. */
function withMCP(mcp?: { config: string; file: string }) {
  const root = h('div', {});
  const app = {
    state: { is_host: true, is_client: false, has_token: true, lang: '', theme: 'system', mcp },
    render: () => {
      morph(root, [h('div', {}, view.render())]);
    },
    fail: () => undefined,
    reload: () => Promise.resolve(),
    get findable() {
      return findable;
    },
    updates: { render: () => false },
  } as unknown as App;
  const findable = new Findable(app);
  const view = settingsView(app);
  app.render();
  return root;
}

describe('settings: Claude Desktop', () => {
  const mcp = { config: '{"mcpServers": {}}', file: '~/claude_desktop_config.json' };

  it('shows the configuration, where it goes and to restart, and copies it', async () => {
    const written: string[] = [];
    vi.stubGlobal('navigator', {
      clipboard: { writeText: (text: string) => Promise.resolve(void written.push(text)) },
    });
    const root = withMCP(mcp);
    expect(root.querySelector('pre.command')?.textContent).toBe(mcp.config);
    expect(root.textContent).toContain(mcp.file);
    expect(root.textContent).toContain(en['ui.settings.mcp_restart']);
    const button = (text: string) =>
      [...root.querySelectorAll('button')].find((b) => b.textContent === text);
    button('Copy')?.click();
    await vi.waitFor(() => expect(button('Copied')).toBeDefined());
    expect(written).toEqual([mcp.config]);
  });

  it('is not shown without a configuration', () => {
    expect(withMCP().textContent).not.toContain(en['ui.settings.mcp']);
  });
});

/** Renders Settings for a command in the given state; the server answers with answer. */
function withCommand(command: CommandState, answer: { status: number; body: object }) {
  const calls: string[] = [];
  vi.stubGlobal('fetch', (path: string, init: { method: string; body?: string }) => {
    calls.push(`${init.method} ${path} ${init.body ?? ''}`.trim());
    const { status, body } = answer;
    return Promise.resolve({ ok: status < 300, status, json: () => body });
  });
  const root = h('div', {});
  let reloads = 0;
  const app = {
    state: { is_host: false, is_client: true, lang: '', theme: 'system', version: '1', command },
    render: () => {
      morph(root, [h('div', {}, view.render())]);
    },
    fail: () => undefined,
    reload: () => {
      reloads++;
      return Promise.resolve();
    },
    get findable() {
      return findable;
    },
    updates: { render: () => false },
  } as unknown as App;
  const findable = new Findable(app);
  const view = settingsView(app);
  app.render();
  const button = (text: string) =>
    [...root.querySelectorAll('button')].find((b) => b.textContent === text);
  const press = async (text: string) => {
    const found = button(text);
    if (!found) throw new Error(`no button ${text}`);
    const before = reloads;
    found.click();
    await vi.waitFor(() => expect(reloads).toBe(before + 1));
  };
  return { root, calls, button, press };
}

describe('settings: command line', () => {
  const path = '/usr/local/bin/boxherd';
  const fine = { status: 200, body: {} };

  it.each([
    ['none', 'Install', 'POST /api/command {"replace":false}'],
    ['link', 'Replace', 'POST /api/command {"replace":true}'],
    ['installed', 'Remove', 'DELETE /api/command'],
  ] as const)('offers, when the state is %s, to %s', async (state, label, call) => {
    const { calls, press } = withCommand({ state, path, target: '/elsewhere' }, fine);
    await press(label);
    expect(calls).toEqual([call]);
  });

  it.each(['self', 'file', 'unavailable'] as const)('offers nothing when %s', (state) => {
    const { root, button } = withCommand({ state, path }, fine);
    for (const label of ['Install', 'Replace', 'Remove']) expect(button(label)).toBeUndefined();
    expect(root.textContent).toContain(en['ui.settings.command']);
  });

  it('says where another link points and which command comes first', () => {
    const { root } = withCommand(
      { state: 'link', path, target: '/opt/x', shadow: '/h/boxherd' },
      fine,
    );
    expect(root.textContent).toContain('/opt/x');
    expect(root.textContent).toContain('/h/boxherd');
  });

  it('shows the command to run when there is no password dialog', async () => {
    const manual = "sudo sh -c 'ln -s a b'";
    const { root, press } = withCommand({ state: 'none', path }, { status: 200, body: { manual } });
    await press('Install');
    expect(root.querySelector('pre.command')?.textContent).toBe(manual);
  });

  it('says so when the password request is cancelled', async () => {
    const { root, press, button } = withCommand(
      { state: 'none', path },
      { status: 400, body: { error: { code: 'elevate_cancelled' } } },
    );
    await press('Install');
    expect(root.querySelector('[role="alert"]')).not.toBeNull();
    expect(button('Install')).toBeDefined();
  });
});

describe('settings: about', () => {
  it('ends the page with the version, the author, the sponsor link and the license', () => {
    const { root } = open(true);
    const about = root.querySelector('.page > :last-child');
    expect(about?.querySelector('h2')?.textContent).toBe('About');
    expect([...(about?.querySelectorAll('.line') ?? [])].map((l) => l.textContent)).toEqual([
      'Version1',
      'AuthorTamNT',
      'SponsorSupport on Ko-fi',
      'LicenseApache 2.0',
    ]);
    expect([...(about?.querySelectorAll('a') ?? [])].map((a) => a.getAttribute('href'))).toEqual([
      'https://github.com/tamnt1707',
      'https://ko-fi.com/tamnt',
      'https://github.com/tamnt1707/evup-boxherd',
    ]);
    for (const a of about?.querySelectorAll('a') ?? []) {
      expect(a.target).toBe('_blank');
      expect(a.rel).toBe('noopener noreferrer');
    }
  });
});
