// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import cli from '../../internal/i18n/locales/en/cli.json';
import en from '../../internal/i18n/locales/en/ui.json';
import { h, morph } from '../src/lib/dom';
import { following } from '../src/lib/follow';
import { setCatalog } from '../src/lib/i18n';
import type { App, View } from '../src/lib/view';
import { jobsView } from '../src/views/jobs';

beforeAll(() => setCatalog('en', { ...cli, ...en }));
afterEach(() => {
  document.body.replaceChildren();
  vi.unstubAllGlobals();
});

describe('a conversation that grows', () => {
  /** A pane 100 high; jsdom has no layout, so its sizes are made up. */
  function pane(root: HTMLElement, height: () => number) {
    const found = root.querySelector<HTMLElement>('[data-follow]');
    if (!found) throw new Error('nothing to follow');
    let top = 0;
    Object.defineProperties(found, {
      clientHeight: { configurable: true, get: () => 100 },
      scrollHeight: { configurable: true, get: height },
      scrollTop: {
        configurable: true,
        get: () => top,
        set: (v: number) => (top = Math.max(0, Math.min(v, height() - 100))),
      },
    });
    return found;
  }

  function mount() {
    const root = h('div', {});
    document.body.replaceChildren(root);
    let height = 300;
    const draw = (key = 'one') =>
      following(root, () => morph(root, [h('div', { 'data-key': key, 'data-follow': key })]));
    draw();
    const el = pane(root, () => height);
    return { el, draw, grow: (by: number) => (height += by), root };
  }

  it('follows while the reader is at the end', () => {
    const { el, draw, grow, root } = mount();
    el.scrollTop = 200;
    draw();
    following(root, () => grow(50));
    expect(el.scrollTop).toBe(250);
  });

  it('leaves a reader who scrolled up where they are', () => {
    const { el, grow, root } = mount();
    el.scrollTop = 40;
    following(root, () => grow(50));
    expect(el.scrollTop).toBe(40);
  });
});

describe('the reply box of a job', () => {
  const ref = { name: 'fix', machine: 'a', prompt: 'p', state: 'done', updated: '2026-01-01' };
  const turn = {
    n: 1,
    state: 'done',
    prompt: 'p',
    result: 'r',
    started: '2026-01-01',
    model: 'claude-opus-test',
  };

  async function screen(to?: string) {
    const sent: { path: string; body: unknown }[] = [];
    vi.stubGlobal('fetch', (path: string, init: RequestInit = {}) => {
      if (init.method === 'POST')
        sent.push({ path, body: JSON.parse((init.body as string | undefined) ?? 'null') });
      const body =
        path === '/api/jobs/fix'
          ? { ref, job: { state: 'done', dir: '/d', turns: [turn] } }
          : path === '/api/jobs'
            ? init.method === 'POST'
              ? { started: ['fix'], failed: [] }
              : { jobs: [ref] }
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
    const poll = async () => {
      await view.poll?.();
      render();
    };
    await poll();
    return { root, poll, sent };
  }

  const set = (el: HTMLSelectElement | HTMLTextAreaElement | null, value: string) => {
    if (!el) throw new Error('no control');
    el.value = value;
    el.dispatchEvent(new Event(el instanceof HTMLSelectElement ? 'change' : 'input'));
  };
  const submit = (el: Element | null) =>
    el?.closest('form')?.dispatchEvent(new Event('submit', { cancelable: true }));
  const settle = () => new Promise((done) => setTimeout(done, 0));

  it('stands apart from the conversation, which is what scrolls', async () => {
    const { root } = await screen();
    expect(root.querySelector('.pane-detail.chat[data-follow]')).not.toBeNull();
    expect(root.querySelector('.composer #reply')).not.toBeNull();
    expect(root.querySelector('.composer .turn')).toBeNull();
  });

  it('shows the model of a turn', async () => {
    const { root } = await screen();
    expect(root.querySelector('.turn:not(.you)')?.textContent).toContain('claude-opus-test');
  });

  it('keeps the job’s model unless another is chosen', async () => {
    const { root, poll, sent } = await screen();
    const model = () => root.querySelector<HTMLSelectElement>('#reply-model');
    expect([...(model()?.options ?? [])].map((o) => o.value)).toEqual([
      '',
      'opus',
      'sonnet',
      'haiku',
      'fable',
    ]);
    expect(model()?.options[0]?.textContent).toBe(en['ui.model.keep']);
    set(root.querySelector<HTMLTextAreaElement>('#reply'), 'go on');
    set(model(), 'haiku');
    await poll();
    expect(model()?.value).toBe('haiku');
    expect(root.querySelector<HTMLTextAreaElement>('#reply')?.value).toBe('go on');
    submit(model());
    await settle();
    expect(sent).toEqual([
      { path: '/api/jobs/fix/reply', body: { prompt: 'go on', model: 'haiku' } },
    ]);
  });

  it('offers the model of a new job, the machine’s own by default', async () => {
    const { root, sent } = await screen('a');
    const model = root.querySelector<HTMLSelectElement>('#model');
    expect(model?.value).toBe('');
    expect(model?.options[0]?.textContent).toBe(en['ui.model.default']);
    set(model, 'sonnet');
    set(root.querySelector<HTMLTextAreaElement>('#prompt'), 'do it');
    submit(model);
    await settle();
    expect(sent[0]?.body).toMatchObject({ target: 'a', prompt: 'do it', model: 'sonnet' });
  });
});
