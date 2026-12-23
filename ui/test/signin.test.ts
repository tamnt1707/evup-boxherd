// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import cli from '../../internal/i18n/locales/en/cli.json';
import en from '../../internal/i18n/locales/en/ui.json';
import { h, morph } from '../src/lib/dom';
import { setCatalog } from '../src/lib/i18n';
import { closeMenu } from '../src/lib/menu';
import type { Machine } from '../src/lib/types';
import type { App, View } from '../src/lib/view';
import { jobView } from '../src/views/job';
import { machinesView } from '../src/views/machines';

beforeAll(() => setCatalog('en', { ...cli, ...en }));
afterEach(() => {
  closeMenu();
  document.body.replaceChildren();
  vi.unstubAllGlobals();
});

const unsigned: NonNullable<Machine['report']> = {
  memory_gb: 1,
  claude_path: '/c',
  claude_version: '2.1.300',
  logged_in: false,
  problem: 'logged_out',
  awake: 'jobs',
  service: true,
  running: [],
};

const signedOut: Machine = {
  id: 'a',
  alias: 'a',
  os: 'linux',
  arch: 'amd64',
  description: '',
  tags: [],
  projects: [],
  pending_removal: false,
  status: 'attention',
  problem: 'logged_out',
  history: [],
  report: unsigned,
};

async function mount(
  make: (app: App) => View,
  has_token: boolean,
  answer: (path: string) => unknown,
) {
  const posted: string[] = [];
  vi.stubGlobal('fetch', (path: string, init: RequestInit = {}) => {
    if (init.method === 'POST') posted.push(path);
    return Promise.resolve({ ok: true, status: 200, json: () => answer(path) });
  });
  const root = h('div', {});
  document.body.replaceChildren(root);
  const made: View[] = [];
  const render = () =>
    morph(
      root,
      made.map((v) => h('div', {}, v.render())),
    );
  const app = {
    state: { has_token },
    render,
    tally: () => undefined,
    fail: () => undefined,
    navigate: () => undefined,
  } as unknown as App;
  const view = make(app);
  made.push(view);
  const poll = async () => {
    await view.poll?.();
    render();
  };
  await poll();
  return { root, poll, posted };
}

const settle = () => new Promise((done) => setTimeout(done, 0));

describe('signing a machine in with its own account', () => {
  let machine = signedOut;
  let opened = true;
  const screen = (has_token = false) =>
    mount(
      (app) => machinesView(app),
      has_token,
      (path) =>
        path.endsWith('/login/terminal')
          ? { opened, command: "'/x y' setup a --login" }
          : path === '/api/jobs'
            ? { jobs: [] }
            : { machines: [machine], checked: true, refreshing: false },
    );
  const claude = (root: HTMLElement) => root.querySelector('section[data-key="claude"]');
  const buttons = (root: HTMLElement) =>
    [...(claude(root)?.querySelectorAll('button') ?? [])].map((b) => b.textContent);
  const click = (root: HTMLElement, label: string) =>
    [...(claude(root)?.querySelectorAll('button') ?? [])]
      .find((b) => b.textContent === label)
      ?.click();

  afterEach(() => {
    machine = signedOut;
    opened = true;
  });

  it('opens a terminal instead of running a setup that must fail', async () => {
    const { root, poll, posted } = await screen();
    expect(buttons(root)).toContain(en['ui.claude.sign_in']);
    expect(buttons(root)).not.toContain(en['ui.claude.setup']);
    expect(claude(root)?.querySelector('pre')?.textContent).toBe('boxherd setup a --login');
    click(root, en['ui.claude.sign_in']);
    await settle();
    expect(posted).toEqual(['/api/machines/a/login/terminal']);
    expect(claude(root)?.textContent).toContain(en['ui.claude.sign_in_opened']);
    // Polling shows when it has worked.
    machine = {
      ...signedOut,
      status: 'ready',
      report: {
        ...unsigned,
        logged_in: true,
        problem: '',
        login: 'own',
      },
    };
    await poll();
    expect(buttons(root)).toEqual([en['ui.claude.logout']]);
  });

  it('gives the command to copy when no terminal opens', async () => {
    opened = false;
    const { root } = await screen();
    click(root, en['ui.claude.sign_in']);
    await settle();
    expect(claude(root)?.querySelector('pre')?.textContent).toBe("'/x y' setup a --login");
    expect(claude(root)?.textContent).toContain(en['ui.claude.sign_in_manual']);
  });

  it('keeps the setup button while the shared token is chosen', async () => {
    const { root } = await screen(true);
    expect(buttons(root)).toEqual([en['ui.claude.setup']]);
  });

  it.each([
    [false, []],
    [true, ['/api/machines/a/setup']],
  ])('from the row menu, with a token %s, posts %j', async (has_token, sent) => {
    const { root, posted } = await screen(has_token);
    root.querySelector<HTMLButtonElement>('[data-menu-row="machine:a"] .more')?.click();
    [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')]
      .find((i) => i.textContent === en['ui.claude.setup'])
      ?.click();
    await settle();
    expect(posted).toEqual(sent);
  });
});

describe('a job on a machine that is signed out', () => {
  it('says what to do, not what Claude says', async () => {
    const ref = { name: 'fix', machine: 'a', prompt: 'p', state: 'failed', updated: '2026-01-01' };
    const turn = {
      n: 1,
      state: 'failed',
      prompt: 'p',
      error: 'not logged in',
      signed_out: true,
      started: '2026-01-01',
    };
    const { root } = await mount(
      (app) => jobView(app, 'fix'),
      false,
      () => ({ ref, job: { state: 'failed', dir: '/d', turns: [turn] } }),
    );
    expect(root.textContent).toContain('Claude Code on a is not signed in');
  });

  it('never tells anyone to type /login', () => {
    for (const [key, value] of Object.entries({ ...cli, ...en }))
      expect(value, key).not.toMatch(/(^|\s)\/login/);
  });
});
