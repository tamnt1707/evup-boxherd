// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import en from '../../internal/i18n/locales/en/ui.json';
import { h, morph } from '../src/lib/dom';
import { setCatalog } from '../src/lib/i18n';
import { closeMenu, syncMenu } from '../src/lib/menu';
import { applyReveal } from '../src/lib/reveal';
import type { JobRef, Machine } from '../src/lib/types';
import type { App, View } from '../src/lib/view';
import { jobsView } from '../src/views/jobs';
import { machinesView } from '../src/views/machines';

beforeAll(() => setCatalog('en', en));
afterEach(() => {
  closeMenu();
  document.body.replaceChildren();
  vi.unstubAllGlobals();
});

const machine = (alias: string, more: Partial<Machine> = {}): Machine => ({
  id: alias,
  alias,
  os: 'linux',
  arch: 'amd64',
  description: '',
  tags: [],
  projects: [],
  pending_removal: false,
  status: 'ready',
  history: [],
  report: {
    memory_gb: 16,
    claude_path: '',
    claude_version: '',
    logged_in: true,
    awake: 'jobs',
    service: true,
    running: [],
  },
  ...more,
});

const job = (name: string, state: JobRef['state']): JobRef => ({
  name,
  machine: 'a',
  prompt: 'p',
  state,
  updated: '2026-01-01',
});

interface Call {
  method: string;
  path: string;
  body?: unknown;
}

async function screen(make: (app: App) => View, machines: Machine[], jobs: JobRef[] = []) {
  const calls: Call[] = [];
  const hashes: string[] = [];
  const copied: string[] = [];
  vi.stubGlobal('navigator', {
    clipboard: { writeText: (text: string) => Promise.resolve(void copied.push(text)) },
  });
  vi.stubGlobal('fetch', (path: string, init: RequestInit = {}) => {
    const method = init.method ?? 'GET';
    if (method !== 'GET')
      calls.push({
        method,
        path,
        ...(typeof init.body === 'string' ? { body: JSON.parse(init.body) as unknown } : {}),
      });
    const one = jobs.find((j) => path === `/api/jobs/${j.name}`);
    const body = one
      ? { ref: one, job: { state: one.state, dir: '/tmp', turns: [] } }
      : path === '/api/jobs'
        ? { jobs }
        : { machines, checked: true, refreshing: false };
    return Promise.resolve({ ok: true, status: 200, json: () => body });
  });
  const root = document.createElement('div');
  document.body.replaceChildren(root);
  const made: View[] = [];
  const render = () => {
    morph(
      root,
      made.map((view) => h('div', {}, view.render())),
    );
    applyReveal(root);
    syncMenu();
  };
  const app = {
    state: { has_token: false },
    render,
    tally: () => undefined,
    fail: () => undefined,
    navigate: (hash: string) => hashes.push(hash),
  } as unknown as App;
  const view = make(app);
  made.push(view);
  const poll = async () => {
    await view.poll?.();
    render();
  };
  await poll();
  return { root, view, poll, render, calls, hashes, copied };
}

const row = (key: string) => {
  const found = document.querySelector<HTMLElement>(`[data-menu-row="${key}"]`);
  if (!found) throw new Error(`no row ${key}`);
  return found;
};

const rightClick = (el: Element, x = 10, y = 10) => {
  const event = new MouseEvent('contextmenu', {
    bubbles: true,
    cancelable: true,
    clientX: x,
    clientY: y,
  });
  el.dispatchEvent(event);
  return event;
};

const menu = () => document.querySelector<HTMLElement>('[role="menu"]');
const items = () => [...(menu()?.querySelectorAll<HTMLElement>('[role^="menuitem"]') ?? [])];
const item = (label: string) => {
  const found = items().find((i) => i.textContent === label);
  if (!found) throw new Error(`no item ${label}`);
  return found;
};
const disabled = () =>
  items()
    .filter((i) => i.getAttribute('aria-disabled') === 'true')
    .map((i) => i.textContent);
const press = (key: string, more: KeyboardEventInit = {}, on = document.activeElement) => {
  const event = new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true, ...more });
  on?.dispatchEvent(event);
  return event;
};
const settle = () => new Promise((done) => setTimeout(done, 0));

const machines = () => screen((app) => machinesView(app), [machine('a'), machine('b')]);
const jobs = (...all: JobRef[]) =>
  screen((app) => jobsView(app, { page: 'jobs' }), [machine('a')], all);

describe('a machine row', () => {
  it('replaces the browser menu with its own actions', async () => {
    await machines();
    const event = rightClick(row('machine:b'));
    expect(event.defaultPrevented).toBe(true);
    expect(items().map((i) => i.textContent)).toEqual([
      'Open',
      'Run a job',
      'Add project',
      'Rename',
      'Set up Claude Code',
      'Off',
      'During jobs',
      'Always',
      'Copy name',
      'Remove machine',
    ]);
    expect(disabled()).toEqual([]);
    expect(item('During jobs').getAttribute('aria-checked')).toBe('true');
    expect(item('Off').getAttribute('aria-checked')).toBe('false');
    expect(item('Remove machine').classList.contains('danger')).toBe(true);
    expect(menu()?.querySelector('[role="separator"]')).not.toBeNull();
  });

  it('leaves the rest of the page to the browser', async () => {
    const { root } = await machines();
    const field = root.querySelector('#project-name');
    if (!field) throw new Error('no field');
    expect(rightClick(field).defaultPrevented).toBe(false);
    expect(menu()).toBeNull();
  });

  it('disables what an offline machine cannot do, and offers to forget it', async () => {
    await screen((app) => machinesView(app), [machine('a', { status: 'offline' })]);
    rightClick(row('machine:a'));
    expect(disabled()).toEqual([
      'Run a job',
      'Add project',
      'Rename',
      'Set up Claude Code',
      'Off',
      'During jobs',
      'Always',
    ]);
    expect(items().map((i) => i.textContent)).toContain('Forget without contacting');
  });

  it('does not remove twice a machine that is pending removal', async () => {
    await screen((app) => machinesView(app), [machine('a', { pending_removal: true })]);
    rightClick(row('machine:a'));
    expect(disabled()).toContain('Remove machine');
    expect(item('Forget without contacting').getAttribute('aria-disabled')).toBeNull();
  });

  it('does nothing for a disabled item', async () => {
    const { calls } = await screen(
      (app) => machinesView(app),
      [machine('a', { status: 'offline' })],
    );
    rightClick(row('machine:a'));
    item('Off').click();
    expect(menu()).not.toBeNull();
    expect(calls).toEqual([]);
  });

  it('asks before removing, and removes that machine', async () => {
    const { root, calls, hashes } = await machines();
    rightClick(row('machine:b'));
    item('Remove machine').click();
    expect(menu()).toBeNull();
    expect(hashes).toContain('#/machines/b');
    const dialog = root.querySelector('dialog');
    expect(dialog?.textContent).toContain('Remove b?');
    expect(calls).toEqual([]);
    dialog?.querySelector<HTMLButtonElement>('button.danger')?.click();
    await settle();
    expect(calls).toEqual([{ method: 'DELETE', path: '/api/machines/b' }]);
  });

  it('asks before forgetting', async () => {
    const { root } = await screen(
      (app) => machinesView(app),
      [machine('a', { status: 'offline' })],
    );
    rightClick(row('machine:a'));
    item('Forget without contacting').click();
    expect(root.querySelector('dialog')?.textContent).toContain('Forget a?');
  });

  it('changes keep awake and sets up Claude Code', async () => {
    const { calls } = await machines();
    rightClick(row('machine:b'));
    item('Always').click();
    await settle();
    rightClick(row('machine:b'));
    item('Set up Claude Code').click();
    await settle();
    expect(calls).toEqual([
      { method: 'PUT', path: '/api/machines/b/awake', body: { mode: 'always' } },
      { method: 'POST', path: '/api/machines/b/setup', body: { use_token: false } },
    ]);
  });

  it('opens the machine and focuses the name to rename it', async () => {
    const { poll, hashes } = await machines();
    rightClick(row('machine:b'));
    item('Rename').click();
    await poll();
    expect(hashes).toContain('#/machines/b');
    expect((document.activeElement as HTMLInputElement).id).toBe('alias');
    expect((document.activeElement as HTMLInputElement).value).toBe('b');
  });

  it('opens the project form and focuses its name', async () => {
    const { poll } = await machines();
    rightClick(row('machine:a'));
    item('Add project').click();
    await poll();
    expect(document.activeElement?.id).toBe('project-name');
    expect(document.activeElement?.closest('details')?.open).toBe(true);
  });

  it('goes to a new job, or copies the name', async () => {
    const { hashes, copied } = await machines();
    rightClick(row('machine:b'));
    item('Run a job').click();
    rightClick(row('machine:b'));
    item('Copy name').click();
    expect(hashes).toEqual(['#/jobs?to=b']);
    expect(copied).toEqual(['b']);
  });
});

describe('a job row', () => {
  it('stops a running job only after asking', async () => {
    const { root, calls } = await jobs(job('one', 'running'));
    rightClick(row('job:one'));
    expect(items().map((i) => i.textContent)).toEqual([
      'Open',
      'Reply',
      'Stop job',
      'New job on this machine',
      'Copy command',
      'Copy name',
    ]);
    expect(disabled()).toEqual(['Reply']);
    item('Stop job').click();
    const dialog = root.querySelector('dialog');
    expect(dialog?.textContent).toContain('Stop one?');
    expect(calls).toEqual([]);
    dialog?.querySelector<HTMLButtonElement>('button.danger')?.click();
    await settle();
    expect(calls).toEqual([{ method: 'POST', path: '/api/jobs/one/stop' }]);
    expect(root.querySelector('dialog')).toBeNull();
  });

  it('cannot stop a finished job, and focuses the reply', async () => {
    const { poll, hashes } = await jobs(job('one', 'done'), job('two', 'done'));
    rightClick(row('job:two'));
    expect(disabled()).toEqual(['Stop job']);
    item('Reply').click();
    await poll();
    expect(hashes).toContain('#/jobs/two');
    expect(document.activeElement?.id).toBe('reply');
  });

  it('cannot reply to a machine that cannot be reached', async () => {
    await screen(
      (app) => jobsView(app, { page: 'jobs' }),
      [machine('a', { status: 'offline' })],
      [job('one', 'lost')],
    );
    rightClick(row('job:one'));
    expect(disabled()).toEqual(['Reply', 'Stop job', 'New job on this machine']);
  });

  it('starts a new job on its machine', async () => {
    const { root } = await jobs(job('one', 'done'));
    rightClick(row('job:one'));
    item('New job on this machine').click();
    expect(root.querySelector<HTMLSelectElement>('#target')?.value).toBe('a');
    expect(document.activeElement?.id).toBe('prompt');
  });
});

describe('the menu', () => {
  it('opens from the button on the row, and closes on a second press', async () => {
    const { root } = await machines();
    const more = () => {
      const found = root.querySelector<HTMLButtonElement>('[data-menu-row="machine:b"] button');
      if (!found) throw new Error('no button');
      return found;
    };
    expect(more().getAttribute('aria-label')).toBe('Actions for b');
    expect(more().getAttribute('aria-haspopup')).toBe('menu');
    more().click();
    expect(menu()?.getAttribute('aria-label')).toBe('Actions for b');
    expect(more().getAttribute('aria-expanded')).toBe('true');
    more().dispatchEvent(new MouseEvent('pointerdown', { bubbles: true }));
    more().click();
    expect(menu()).toBeNull();
    expect(more().getAttribute('aria-expanded')).toBe('false');
  });

  it.each([
    ['Shift+F10', 'F10', { shiftKey: true }],
    ['the menu key', 'ContextMenu', {}],
  ])('opens with %s, moves with the arrows, and gives focus back', async (_, key, more) => {
    await machines();
    const link = row('machine:a').querySelector('a');
    link?.focus();
    expect(press(key, more).defaultPrevented).toBe(true);
    expect(document.activeElement?.textContent).toBe('Open');
    press('ArrowDown');
    expect(document.activeElement?.textContent).toBe('Run a job');
    press('ArrowUp');
    press('ArrowUp');
    expect(document.activeElement?.textContent).toBe('Remove machine');
    press('Home');
    expect(document.activeElement?.textContent).toBe('Open');
    press('End');
    expect(document.activeElement?.textContent).toBe('Remove machine');
    press('Escape');
    expect(menu()).toBeNull();
    expect(document.activeElement).toBe(link);
  });

  it('runs the item on Enter, skipping what is disabled', async () => {
    const { copied } = await screen(
      (app) => machinesView(app),
      [machine('a', { status: 'offline' })],
    );
    const link = row('machine:a').querySelector('a');
    link?.focus();
    press('F10', { shiftKey: true });
    press('ArrowDown');
    expect(document.activeElement?.textContent).toBe('Copy name');
    press('Enter');
    expect(menu()).toBeNull();
    expect(copied).toEqual(['a']);
    expect(document.activeElement).toBe(link);
  });

  it.each([
    ['a press outside', () => document.body.dispatchEvent(new Event('pointerdown'))],
    ['a scroll', () => document.body.dispatchEvent(new Event('scroll'))],
    ['a route change', () => window.dispatchEvent(new Event('hashchange'))],
    ['a resize', () => window.dispatchEvent(new Event('resize'))],
  ])('closes on %s', async (_, act) => {
    await machines();
    rightClick(row('machine:a'));
    act();
    expect(menu()).toBeNull();
  });

  it('stays while the screen polls, and goes with its row', async () => {
    const all = [machine('a'), machine('b')];
    const { poll } = await screen((app) => machinesView(app), all);
    rightClick(row('machine:b'));
    press('ArrowDown');
    const focused = document.activeElement;
    await poll();
    expect(menu()).not.toBeNull();
    expect(document.activeElement).toBe(focused);
    all.pop();
    await poll();
    expect(menu()).toBeNull();
  });

  it('stays inside the window', async () => {
    await machines();
    const size = vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue({
      width: 200,
      height: 300,
    } as DOMRect);
    rightClick(row('machine:a'), window.innerWidth - 5, window.innerHeight - 5);
    expect(Number.parseFloat(menu()?.style.left ?? '')).toBeLessThanOrEqual(
      window.innerWidth - 204,
    );
    expect(Number.parseFloat(menu()?.style.top ?? '')).toBeLessThanOrEqual(
      window.innerHeight - 304,
    );
    size.mockRestore();
  });
});

describe('a machine that is signed in', () => {
  const signedIn = (login: 'token' | 'own', more: Partial<Machine> = {}) => {
    const m = machine('a', more);
    Object.assign(m.report ?? {}, { claude_version: '2.1.300', logged_in: true, login });
    return m;
  };
  const open = async (m: Machine) => screen((app) => machinesView(app), [m]);
  const claude = (root: HTMLElement) => root.querySelector('section[data-key="claude"]');
  const buttons = (from: Element | null) =>
    [...(from?.querySelectorAll('button') ?? [])].map((b) => b.textContent);

  it.each([
    ['token', en['ui.claude.login_token']],
    ['own', en['ui.claude.login_own']],
  ] as const)('shows its %s login and offers only to log out', async (login, text) => {
    const { root } = await open(signedIn(login));
    expect(claude(root)?.textContent).toContain(text);
    expect(claude(root)?.querySelectorAll('input[type="radio"]')).toHaveLength(0);
    expect(buttons(claude(root))).toEqual(['Log out']);
  });

  it('offers to set up again once logged out', async () => {
    const m = signedIn('own', { status: 'attention', problem: 'logged_out' });
    Object.assign(m.report ?? {}, { logged_in: false, problem: 'logged_out', login: '' });
    const { root } = await open(m);
    expect(claude(root)?.querySelectorAll('input[type="radio"]')).toHaveLength(2);
    // With no token stored, its own login is what is left: in a terminal.
    expect(buttons(claude(root))).toEqual(['Sign in in Terminal', 'Copy']);
  });

  it.each([
    ['token', 'The shared token is removed'],
    ['own', 'outside Boxherd'],
  ] as const)('says what logging out of its %s login does, then does it', async (login, says) => {
    const { root, calls } = await open(signedIn(login));
    rightClick(row('machine:a'));
    expect(items().map((i) => i.textContent)).not.toContain('Set up Claude Code');
    item('Log out').click();
    const dialog = root.querySelector('dialog');
    expect(dialog?.textContent).toContain(says);
    expect(calls).toEqual([]);
    dialog?.querySelector<HTMLButtonElement>('button.danger')?.click();
    await settle();
    expect(calls).toEqual([{ method: 'POST', path: '/api/machines/a/logout', body: { login } }]);
  });

  it('cannot log out while a job runs there', async () => {
    const m = signedIn('token', { status: 'working' });
    Object.assign(m.report ?? {}, { running: [{ name: 'j', started: '2026-01-01' }] });
    const { root } = await open(m);
    expect(claude(root)?.querySelector('button')?.disabled).toBe(true);
    expect(claude(root)?.textContent).toContain(en['ui.claude.logout_busy']);
    rightClick(row('machine:a'));
    expect(disabled()).toContain('Log out');
  });
});
