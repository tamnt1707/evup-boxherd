// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import cli from '../../internal/i18n/locales/en/cli.json';
import en from '../../internal/i18n/locales/en/ui.json';
import { h } from '../src/lib/dom';
import { setCatalog } from '../src/lib/i18n';
import type { App } from '../src/lib/view';
import { machineView } from '../src/views/machine';

beforeAll(() => setCatalog('en', { ...cli, ...en }));
afterEach(() => vi.unstubAllGlobals());

const box = {
  id: '1',
  alias: 'mini',
  os: 'linux',
  arch: 'amd64',
  description: '',
  tags: [],
  projects: [],
  pending_removal: false,
  status: 'ready',
  history: [],
};

/** Renders the machine screen against an API that refuses to remove. */
async function open(hasToken: boolean, machine: object = box) {
  vi.stubGlobal('fetch', (path: string, init: { method: string }) => {
    const refused = init.method === 'DELETE';
    const body = refused
      ? { error: { code: 'cleanup_unverified', args: { name: 'mini' } } }
      : path.startsWith('/api/jobs')
        ? { jobs: [] }
        : { machines: [machine], checked: true, refreshing: false };
    return Promise.resolve({ ok: !refused, status: refused ? 400 : 200, json: () => body });
  });
  const app = {
    state: { has_token: hasToken },
    render: () => undefined,
    tally: () => undefined,
    fail: () => undefined,
    navigate: () => undefined,
    reload: () => Promise.resolve(),
  } as unknown as App;
  const view = machineView(app, 'mini');
  await view.poll?.();
  const page = () => h('div', {}, view.render());
  const button = (text: string) =>
    [...page().querySelectorAll('button')].filter((b) => b.textContent === text);
  return { page, button };
}

describe('machine screen', () => {
  it('shows how to log in on the machine when the token is not used', async () => {
    const without = await open(false);
    expect(without.page().querySelector('code')?.textContent).toBe('boxherd setup mini --login');
    const withToken = await open(true);
    expect(withToken.page().textContent).not.toContain('--login');
  });

  it('has one button that sets up Claude Code', async () => {
    const screen = await open(true, {
      ...box,
      status: 'attention',
      problem: 'claude_missing',
      report: { logged_in: false },
    });
    expect(screen.button(en['ui.claude.setup'])).toHaveLength(1);
  });

  it('names the reason instead of "needs attention"', async () => {
    const screen = await open(true, { ...box, status: 'attention', problem: 'claude_missing' });
    const header = screen.page().querySelector('header')?.textContent;
    expect(header).toContain(en['ui.problem.claude_missing']);
    expect(header).not.toContain(en['ui.status.attention']);
  });

  it('offers to forget a machine whose cleanup cannot be verified', async () => {
    const screen = await open(true);
    expect(screen.button(en['ui.remove.forget'])).toHaveLength(0);
    screen.button('Remove mini')[0]?.click();
    screen.button('Remove mini').at(-1)?.click(); // confirm
    await vi.waitFor(() => expect(screen.button(en['ui.remove.forget'])).toHaveLength(1));
    expect(screen.page().textContent).toContain('boxherd forget mini');
  });
});
