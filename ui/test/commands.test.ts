// @vitest-environment jsdom
import { execFileSync } from 'node:child_process';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import cli from '../../internal/i18n/locales/en/cli.json';
import en from '../../internal/i18n/locales/en/ui.json';
import { agentNote, jobCommands, quote, runCommand } from '../src/lib/commands';
import { h, morph } from '../src/lib/dom';
import { setCatalog } from '../src/lib/i18n';
import { closeMenu } from '../src/lib/menu';
import type { JobState } from '../src/lib/types';
import type { App, View } from '../src/lib/view';
import { jobsView } from '../src/views/jobs';

beforeAll(() => setCatalog('en', { ...cli, ...en }));
afterEach(() => {
  closeMenu();
  document.body.replaceChildren();
  vi.unstubAllGlobals();
});

/** The arguments a shell makes of a command line, instead of running boxherd. */
const argv = (command: string): string[] =>
  execFileSync('sh', ['-c', `boxherd() { printf '%s\\0' "$@"; }\n${command}`], {
    encoding: 'utf8',
  })
    .split('\0')
    .slice(0, -1);

const nasty = [
  "it's",
  '"double"',
  '$(echo ran)',
  '`echo ran`',
  '$HOME',
  'a; echo ran',
  'two\nlines',
  "'; echo ran; '",
  '\\',
  '*',
  '~',
  '',
  '<prompt>',
  'viết tiếng Việt',
];

describe('a value in a command', () => {
  it.each(nasty)('reaches the program as it is: %j', (value) => {
    expect(argv(`boxherd ${quote(value)}`)).toEqual([value]);
  });

  it('is left bare when a shell reads it as it is', () => {
    expect(quote('gpu:app')).toBe('gpu:app');
    expect(quote('@linux')).toBe('@linux');
    expect(quote('a b')).toBe("'a b'");
  });

  it('loses what a terminal would obey', () => {
    expect(argv(`boxherd ${quote('a\x1b[201~\r\nb\x03\x7f\x9b')}`)).toEqual(['a[201~\nb']);
  });
});

describe('the command of a new job', () => {
  const draft = { target: 'gpu:app', prompt: 'fix it', name: '', model: '', worktree: false };

  it('names only what was filled in', () => {
    expect(runCommand(draft)).toBe("boxherd run gpu:app 'fix it'");
    expect(argv(runCommand({ ...draft, name: ' x ', model: 'haiku', worktree: true }))).toEqual([
      'run',
      'gpu:app',
      'fix it',
      '--name',
      'x',
      '--model',
      'haiku',
      '--worktree',
    ]);
  });

  it('stands in for what is still empty', () => {
    expect(argv(runCommand({ ...draft, target: '', prompt: '' }))).toEqual([
      'run',
      '<target>',
      '<prompt>',
    ]);
  });

  it('leaves out a worktree where the form has none', () => {
    expect(runCommand({ ...draft, target: 'gpu', worktree: true })).not.toContain('--worktree');
  });

  it('does not let a prompt pass for a flag', () => {
    expect(argv(runCommand({ ...draft, prompt: '--help', model: 'opus' }))).toEqual([
      'run',
      '--model',
      'opus',
      '--',
      'gpu:app',
      '--help',
    ]);
  });
});

describe('the commands of a job', () => {
  it.each<[JobState, string[]]>([
    ['running', ['wait', 'logs', 'stop']],
    ['done', ['reply', 'logs']],
    ['failed', ['reply', 'logs']],
    ['stopped', ['reply', 'logs']],
    ['lost', ['reply', 'logs']],
  ])('fit a %s job', (state, verbs) => {
    expect(jobCommands('fix', state).map((c) => argv(c)[0])).toEqual(verbs);
  });

  it('are written out for an agent, with --json', () => {
    const note = agentNote('fix', 'gpu', 'done');
    expect(note).toContain('"fix"');
    expect(note).toContain('"gpu"');
    expect(note).toContain("boxherd reply fix '<message>' --json");
    expect(note).toContain('boxherd logs fix --json');
    expect(note).toContain('boxherd help');
    expect(note).not.toContain('boxherd stop');
  });
});

describe('the jobs screen', () => {
  const ref = { name: 'fix', machine: 'a', prompt: 'p', state: 'done', updated: '2026-01-01' };

  async function screen(to?: string) {
    const copied: string[] = [];
    vi.stubGlobal('navigator', {
      clipboard: { writeText: (text: string) => Promise.resolve(void copied.push(text)) },
    });
    vi.stubGlobal('fetch', (path: string) => {
      const body =
        path === '/api/jobs/fix'
          ? { ref, job: { state: 'done', dir: '/d', turns: [] } }
          : path === '/api/jobs'
            ? { jobs: [ref] }
            : { machines: [{ alias: 'a', projects: [], tags: [], os: 'linux' }] };
      return Promise.resolve({ ok: true, status: 200, json: () => body });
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
      render,
      tally: () => undefined,
      fail: () => undefined,
      navigate: () => undefined,
    } as unknown as App;
    const view = jobsView(app, to ? { page: 'jobs', to } : { page: 'jobs' });
    made.push(view);
    await view.poll?.();
    render();
    return { root, copied };
  }

  const block = (root: HTMLElement) => root.querySelector<HTMLElement>('[data-key="cli"]');
  const press = (from: Element | null, label: string) => {
    const found = [...(from?.querySelectorAll('button') ?? [])].find(
      (b) => b.textContent === label,
    );
    if (!found) throw new Error(`no button ${label}`);
    found.click();
  };
  const settle = () => new Promise((done) => setTimeout(done, 0));

  it('keeps the commands of a job folded away, each with its copy button', async () => {
    const { root, copied } = await screen();
    const details = block(root)?.querySelector('details');
    expect(details?.open).toBe(false);
    expect([...(details?.querySelectorAll('pre') ?? [])].map((p) => p.textContent)).toEqual([
      "boxherd reply fix '<message>'",
      'boxherd logs fix',
    ]);
    press(details?.querySelector('.line') ?? null, 'Copy');
    await settle();
    const head = () => [...root.querySelectorAll('header')].at(-1) ?? null;
    press(head(), 'Copy for an agent');
    await settle();
    expect(copied).toEqual(["boxherd reply fix '<message>'", agentNote('fix', 'a', 'done')]);
    expect(head()?.textContent).toContain('Copied');
  });

  it('brings what it unfolds above the reply box', async () => {
    const { root } = await screen();
    const pane = root.querySelector<HTMLElement>('[data-follow]');
    const details = block(root)?.querySelector('details');
    if (!pane || !details) throw new Error('nothing to unfold');
    let top = 0;
    Object.defineProperties(pane, {
      clientHeight: { get: () => 100 },
      scrollHeight: { get: () => 300 },
      scrollTop: { get: () => top, set: (v: number) => (top = v) },
    });
    details.open = true;
    details.dispatchEvent(new Event('toggle'));
    expect(top).toBe(300);
  });

  it('writes the command of a new job while it is typed', async () => {
    const { root } = await screen('a');
    const shown = () => block(root)?.querySelector('pre')?.textContent;
    expect(shown()).toBe("boxherd run a '<prompt>'");
    const prompt = root.querySelector<HTMLTextAreaElement>('#prompt');
    if (!prompt) throw new Error('no prompt');
    prompt.value = 'say $(id)';
    prompt.dispatchEvent(new Event('input'));
    expect(shown()).toBe("boxherd run a 'say $(id)'");
  });

  it('copies the command from the menu of a row', async () => {
    const { root, copied } = await screen();
    root.querySelector<HTMLButtonElement>('[data-menu-row="job:fix"] .more')?.click();
    const item = [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')].find(
      (i) => i.textContent === en['ui.menu.copy_command'],
    );
    item?.click();
    expect(copied).toEqual(["boxherd reply fix '<message>'"]);
  });
});
