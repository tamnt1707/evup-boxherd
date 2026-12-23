// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import en from '../../internal/i18n/locales/en/ui.json';
import { h, morph } from '../src/lib/dom';
import { setCatalog } from '../src/lib/i18n';
import type { JoinView } from '../src/lib/types';
import type { App } from '../src/lib/view';
import { connectView, stagesFor } from '../src/views/connect';

beforeAll(() => setCatalog('en', en));
afterEach(() => vi.unstubAllGlobals());

const host = (name: string, host_id: string, addr: string) => ({
  name,
  host_id,
  addr,
  port: 47771,
  tailscale: false,
});

/** The Connect screen of an unpaired machine whose server is in join. */
async function connect(join: JoinView) {
  const posted: [string, unknown][] = [];
  vi.stubGlobal('fetch', (path: string, init: { method: string; body?: string }) => {
    if (init.method === 'POST') posted.push([path, JSON.parse(init.body ?? 'null')]);
    const answers: Record<string, unknown> = {
      '/api/join': join,
      '/api/client': { paired: false },
      '/api/scan': {
        hosts: [host('studio', 'h-1', '10.0.0.5'), host('studio', 'h-2', '10.0.0.6')],
      },
      '/api/join/plan': { alias: 'mini', host_addrs: ['10.0.0.6'], ssh_command: '', lan: true },
    };
    return Promise.resolve({ ok: true, status: 200, json: () => answers[path] ?? {} });
  });
  const root = h('div', {});
  document.body.replaceChildren(root);
  const app = {
    state: { is_host: false, platform: 'linux', user: 'me' },
    render: () => morph(root, [h('div', {}, view.render())]),
    fail: () => undefined,
    reload: () => Promise.resolve(),
  } as unknown as App;
  const view = connectView(app);
  await view.poll?.();
  app.render();
  return { root, posted };
}

describe('connect: hosts found on the network', () => {
  it('keeps two of one name apart and reviews the one chosen', async () => {
    const { root, posted } = await connect({ state: 'idle' });
    await vi.waitFor(() => expect(root.textContent).toContain('2 found on the network'));
    // The hosts take no room until asked for.
    expect(root.textContent).not.toContain('10.0.0.6');
    root.querySelector<HTMLButtonElement>('.picker')?.click();
    const items = () => [...document.querySelectorAll<HTMLElement>('[role=menuitem]')];
    expect(items().map((i) => i.textContent)).toEqual([
      'studio · 10.0.0.5 · Local network',
      'studio · 10.0.0.6 · Local network',
      en['ui.connect.search'],
    ]);
    items()[1]?.click();
    await vi.waitFor(() =>
      expect(root.textContent).toContain(
        en['ui.connect.change_key_lan'].replace('{addrs}', '10.0.0.6'),
      ),
    );
    expect(posted).toContainEqual(['/api/join/plan', { address: '10.0.0.6:47771' }]);
    // Nothing is joined by reviewing.
    expect(posted.map(([path]) => path)).not.toContain('/api/join');
  });

  const compare = { code: '042917', host: 'studio', addr: '10.0.0.6' };

  it('asks about the code and sends it back', async () => {
    const { root, posted } = await connect({ state: 'running', stage: 'compare', compare });
    expect(root.querySelector('.pairing-code')?.textContent).toBe('042 917');
    expect(posted).toEqual([]);
    [...root.querySelectorAll('button')]
      .find((b) => b.textContent === en['ui.connect.compare_confirm'])
      ?.click();
    await vi.waitFor(() => expect(posted).toEqual([['/api/join/confirm', { code: '042917' }]]));
  });

  it('keeps the code in view while the host decides, with nothing to press but cancel', async () => {
    const { root } = await connect({ state: 'running', stage: 'waiting_approval', compare });
    expect(root.querySelector('.pairing-code')?.textContent).toBe('042 917');
    expect([...root.querySelectorAll('button')].map((b) => b.textContent)).toEqual([
      en['ui.connect.cancel'],
    ]);
  });

  it('lists the two code stages only for a found host', () => {
    expect(stagesFor('compare', false, true)).toEqual([
      'connecting',
      'compare',
      'waiting_approval',
      'verifying',
      'service',
    ]);
    expect(stagesFor('connecting', false)).toEqual(['connecting', 'verifying', 'service']);
  });
});
