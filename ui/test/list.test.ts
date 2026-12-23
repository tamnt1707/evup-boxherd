// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import cli from '../../internal/i18n/locales/en/cli.json';
import en from '../../internal/i18n/locales/en/ui.json';
import { h, morph } from '../src/lib/dom';
import { setCatalog } from '../src/lib/i18n';
import { rowFigure, rowNote, summary } from '../src/lib/machine';
import { parseRoute, pick } from '../src/lib/router';
import type { Machine } from '../src/lib/types';
import type { App, View } from '../src/lib/view';
import { jobsView } from '../src/views/jobs';
import { machinesView } from '../src/views/machines';

beforeAll(() => setCatalog('en', { ...cli, ...en }));
afterEach(() => vi.unstubAllGlobals());

const now = Date.parse('2026-01-02T12:00:00Z');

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
    metrics: {
      cpu_percent: 12.4,
      cpus: 8,
      load1: 1,
      mem_total_bytes: 16,
      mem_used_bytes: 8,
      disk_total_bytes: 10,
      disk_free_bytes: 5,
      uptime_seconds: 60,
    },
  },
  ...more,
});

describe('what is selected', () => {
  it('takes the first one when the address names none', () => {
    expect(pick(['a', 'b'], undefined, undefined)).toBe('a');
    expect(pick([], undefined, undefined)).toBeUndefined();
  });

  it('takes what the address names, even when it does not exist', () => {
    expect(pick(['a'], 'gone', 'a')).toBe('gone');
  });

  it('does not jump when another one moves to the top', () => {
    expect(pick(['b', 'a'], undefined, 'a')).toBe('a');
    expect(pick(['b'], undefined, 'a')).toBe('b');
  });

  it('reads the target of a new job from the address', () => {
    expect(parseRoute('#/jobs?to=gpu')).toEqual({ page: 'jobs', to: 'gpu' });
    expect(parseRoute('#/jobs')).toEqual({ page: 'jobs' });
  });
});

describe('the line that sums up the machines', () => {
  const all = [machine('a'), machine('b', { status: 'attention' }), machine('c')];
  const of = (machines: Machine[], checked = true) =>
    summary({ machines, checked, refreshing: false });

  it('counts who is online and who needs attention', () => {
    expect(of(all)).toBe('3 online · 1 needs attention');
    expect(of([...all, machine('d', { status: 'attention' })])).toBe('4 online · 2 need attention');
    expect(of([machine('a'), machine('b', { status: 'offline' })])).toBe('1 online');
  });

  it('claims nothing before the first check', () => {
    expect(of(all, false)).toBe(en['ui.machines.checking']);
    expect(of([])).toBe('');
  });
});

describe('a row', () => {
  it('shows one figure that fits the status', () => {
    expect(rowFigure(machine('a'), true)).toBe('CPU 12%');
    expect(rowFigure(machine('a', { status: 'working' }), true)).toBe('CPU 12%');
    expect(rowFigure(machine('a', { status: 'attention', problem: 'logged_out' }), true)).toBe(
      'Not signed in to Claude',
    );
    expect(rowFigure(machine('a', { status: 'attention', problem: 'odd' }), true)).toBe(
      'Needs attention',
    );
    const seen = new Date(Date.now() - 86400_000).toISOString();
    expect(rowFigure(machine('a', { status: 'offline', last_seen: seen }), true)).toBe('1 day ago');
    expect(rowFigure(machine('a', { status: 'offline' }), true)).toBe('Not seen yet');
    expect(rowFigure(machine('a'), false)).toBe('');
    expect(rowFigure(machine('a', { pending_removal: true }), true)).toBe('Removal pending');
    const unknown = machine('a');
    delete unknown.report;
    expect(rowFigure(unknown, true)).toBe('Ready');
  });

  it('says what runs there, else what the machine is', () => {
    const busy = machine('a', { description: 'desk' });
    Object.assign(busy.report ?? {}, {
      running: [{ name: 'eval', started: new Date(now - 840_000).toISOString() }],
    });
    expect(rowNote(busy, now)).toBe('eval · running for 14 min');
    expect(rowNote({ ...busy, status: 'offline' }, now)).toBe('desk');
    expect(rowNote(machine('a'), now)).toBe('Linux · amd64');
  });
});

/** A screen rendered into the document against a made-up API. */
async function screen(make: (app: App) => View, machines: Machine[], jobs: object[] = []) {
  vi.stubGlobal('fetch', (path: string) => {
    const body = path.startsWith('/api/jobs/')
      ? { error: { code: 'not_found' } }
      : path === '/api/jobs'
        ? { jobs }
        : { machines, checked: true, refreshing: false };
    const ok = !('error' in body);
    return Promise.resolve({ ok, status: ok ? 200 : 404, json: () => body });
  });
  const root = document.createElement('div');
  const made: View[] = [];
  const render = () => {
    morph(
      root,
      made.map((view) => h('div', {}, view.render())),
    );
  };
  const app = {
    state: { has_token: false },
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
  return { root, view, poll, render };
}

describe('machines, list and detail', () => {
  it('shows the first machine beside the list', async () => {
    const { root } = await screen((app) => machinesView(app), [machine('a'), machine('b')]);
    expect(root.querySelectorAll('a.item')).toHaveLength(2);
    expect(root.querySelector('a.item[aria-current]')?.textContent).toContain('a');
    expect(root.querySelector('.pane-detail h1')?.textContent).toBe('a');
    // On a narrow window this is the list screen.
    expect(root.querySelector('.panes.open')).toBeNull();
  });

  it('keeps the list when the address names a machine that is not there', async () => {
    const { root } = await screen((app) => machinesView(app, 'gone'), [machine('a')]);
    expect(root.querySelectorAll('a.item')).toHaveLength(1);
    expect(root.querySelector('.pane-detail')?.textContent).toContain('no machine named gone');
  });

  it('offers to add one when there is none', async () => {
    const { root } = await screen((app) => machinesView(app), []);
    expect(root.querySelector('.pane-list')?.textContent).toContain(en['ui.machines.empty_title']);
    expect([...root.querySelectorAll('.pane-list button')].map((b) => b.textContent)).toContain(
      en['ui.machines.add'],
    );
  });

  it('keeps a half typed field across polls', async () => {
    const { root, poll } = await screen((app) => machinesView(app), [machine('a')]);
    const field = root.querySelector<HTMLInputElement>('#project-name');
    if (!field) throw new Error('no project name field');
    field.value = 'half';
    field.dispatchEvent(new Event('input'));
    await poll();
    expect(root.querySelector('#project-name')).toBe(field);
    expect(field.value).toBe('half');
  });
});

describe('jobs, list and detail', () => {
  const job = { name: 'fix', machine: 'a', prompt: 'p', state: 'done', updated: '2026-01-01' };

  it('keeps the list when the address names a job that is not there', async () => {
    const { root } = await screen((app) => jobsView(app, { page: 'job', name: 'gone' }), [], [job]);
    expect(root.querySelectorAll('a.item')).toHaveLength(1);
    expect(root.querySelector('.pane-detail [role="alert"]')).not.toBeNull();
  });

  it('shows the form and the empty text when there is no job', async () => {
    const { root } = await screen((app) => jobsView(app, { page: 'jobs' }), [machine('a')]);
    expect(root.querySelector('.pane-list')?.textContent).toContain(en['ui.jobs.empty']);
    expect(root.querySelector('.pane-list button.primary')).not.toBeNull();
    expect(root.querySelector('#prompt')).not.toBeNull();
    expect(root.querySelector('.panes.open')).toBeNull();
  });

  it('opens a new job for the machine that asked', async () => {
    const { root } = await screen(
      (app) => jobsView(app, { page: 'jobs', to: 'a' }),
      [machine('a')],
      [job],
    );
    expect(root.querySelector<HTMLSelectElement>('#target')?.value).toBe('a');
    expect(root.querySelector('.panes.open')).not.toBeNull();
  });
});
