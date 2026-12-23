import { beforeAll, describe, expect, it } from 'vitest';
import en from '../../internal/i18n/locales/en/ui.json';
import { steps } from '../src/lib/activity';
import { takeToken } from '../src/lib/api';
import { duration, percent } from '../src/lib/format';
import { errorText, setCatalog } from '../src/lib/i18n';
import { totals } from '../src/lib/machine';
import { guardRoute, navPages, parseRoute } from '../src/lib/router';
import type { Machine } from '../src/lib/types';
import { manualCommand, stagesFor } from '../src/views/connect';
import { splitList } from '../src/views/machine';
import { targets } from '../src/views/jobs';

beforeAll(() => setCatalog('en', { ...en, 'err.offline': '{name} is offline.' }));

const machine = (alias: string, status: Machine['status'], memory = 16): Machine => ({
  id: alias,
  alias,
  os: 'linux',
  arch: 'amd64',
  description: '',
  tags: ['gpu'],
  projects: [{ name: 'app', path: '/srv/app', allow: [] }],
  pending_removal: false,
  status,
  history: [],
  report: {
    memory_gb: memory,
    claude_path: '',
    claude_version: '',
    logged_in: false,
    awake: 'jobs',
    service: true,
    running: [],
  },
});

describe('totals', () => {
  const machines = [
    machine('a', 'ready'),
    machine('b', 'working'),
    machine('c', 'attention'),
    machine('d', 'offline'),
  ];

  it('counts reachable, busy and unreachable machines', () => {
    expect(totals({ machines, checked: true, refreshing: false })).toEqual({
      total: 4,
      online: 3,
      working: 1,
      attention: 1,
      offline: 1,
      memory: 64 * 1024 ** 3,
    });
  });

  it('claims nothing before the first check', () => {
    expect(totals({ machines, checked: false, refreshing: true }).online).toBe(0);
  });
});

it('offers machines, projects and tags as targets', () => {
  expect(targets([machine('gpu', 'ready')]).map(([value]) => value)).toEqual([
    'gpu',
    'gpu:app',
    '@gpu',
    '@linux',
  ]);
});

const neither = { is_host: false, is_client: false };
const host = { is_host: true, is_client: false };
const client = { is_host: false, is_client: true };
const both = { is_host: true, is_client: true };

describe('routes', () => {
  const go = (hash: string, roles: typeof both) => guardRoute(parseRoute(hash), roles).page;

  it('reads a job from the address', () => {
    expect(parseRoute('#/jobs/fix-1')).toEqual({ page: 'job', name: 'fix-1' });
  });

  it('gives a host its machines and the way to become a client', () => {
    for (const roles of [host, both]) {
      expect(go('#/', roles)).toBe('machines');
      expect(go('#/jobs', roles)).toBe('jobs');
      expect(go('#/connect', roles)).toBe('connect');
    }
  });

  it('keeps a client on its connection and settings', () => {
    expect(go('#/', client)).toBe('connect');
    expect(go('#/jobs', client)).toBe('connect');
    expect(go('#/machines/a', client)).toBe('connect');
    expect(go('#/settings', client)).toBe('settings');
  });

  it('asks for a role only when there is none', () => {
    expect(go('#/machines', neither)).toBe('welcome');
    expect(go('#/connect', neither)).toBe('connect');
    expect(go('#/settings', neither)).toBe('settings');
    for (const roles of [host, client, both]) expect(go('#/welcome', roles)).not.toBe('welcome');
  });

  it('lists in the sidebar what each role can open', () => {
    expect(navPages(neither)).toEqual(['welcome', 'settings']);
    expect(navPages(client)).toEqual(['connect', 'settings']);
    expect(navPages(host)).toEqual(['machines', 'jobs', 'connect', 'settings']);
    expect(navPages(both)).toEqual(['machines', 'jobs', 'connect', 'settings']);
  });
});

it('keeps the token and removes it from the address bar', () => {
  const saved = new Map<string, string>();
  let address = '';
  const taken = takeToken(
    { hash: '#token=abc_DEF-1', pathname: '/' } as Location,
    {
      replaceState: (_: unknown, __: string, url: string) => (address = url),
    } as unknown as History,
    { setItem: (k: string, v: string) => saved.set(k, v) } as unknown as Storage,
  );
  expect(taken).toBe(true);
  expect([...saved.values()]).toEqual(['abc_DEF-1']);
  expect(address).toBe('/#/');
});

it('translates error codes with their arguments', () => {
  expect(errorText({ code: 'offline', args: { name: 'mini' } })).toBe('mini is offline.');
  expect(errorText({ code: 'never_heard_of' })).toBe('Something went wrong (never_heard_of).');
});

it('formats durations and percentages', () => {
  expect(duration(42)).toBe('42 s');
  expect(duration(3 * 3600 + 120)).toBe('3 h 2 min');
  expect(percent(5, 0)).toBe(0);
  expect(percent(1, 4)).toBe(25);
});

it('reads progress from stream-json', () => {
  expect(
    steps([
      { type: 'system' },
      null,
      {
        type: 'assistant',
        message: {
          content: [
            { type: 'text', text: 'Looking' },
            { type: 'tool_use', name: 'Bash', input: { command: 'ls' } },
          ],
        },
      },
    ]),
  ).toEqual([
    { kind: 'text', text: 'Looking' },
    { kind: 'tool', tool: 'Bash', detail: 'ls' },
  ]);
});

it('shows only the SSH stages that happen', () => {
  expect(stagesFor('connecting', false)).toEqual(['connecting', 'verifying', 'service']);
  expect(stagesFor('manual_ssh', true)).toContain('manual_ssh');
  expect(manualCommand('linux', 'systemctl enable --now ssh')).toBe(
    "sudo sh -c 'systemctl enable --now ssh'",
  );
  expect(splitList('a, b  c', /[,\s]+/)).toEqual(['a', 'b', 'c']);
});
