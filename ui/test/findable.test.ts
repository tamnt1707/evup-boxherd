// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import en from '../../internal/i18n/locales/en/ui.json';
import { h, morph } from '../src/lib/dom';
import { setCatalog } from '../src/lib/i18n';
import type { Discovery, JoinRequest } from '../src/lib/types';
import type { App } from '../src/lib/view';
import { Findable } from '../src/views/findable';

beforeAll(() => setCatalog('en', en));
afterEach(() => vi.unstubAllGlobals());

const request = (id: string, state: JoinRequest['state'], code = '123456'): JoinRequest => ({
  id,
  name: '<b>new mini</b>',
  addr: '10.0.0.7',
  code,
  state,
});

/** A server that holds the given requests and notes what is posted to it. */
function setUp(...requests: JoinRequest[]) {
  const posted: [string, unknown][] = [];
  const server: Discovery = { on: true, addresses: [], requests };
  vi.stubGlobal('fetch', (path: string, init: { method: string; body?: string }) => {
    if (init.method === 'POST') posted.push([path, JSON.parse(init.body ?? '{}')]);
    return Promise.resolve({ ok: true, status: 200, json: () => structuredClone(server) });
  });
  const root = h('div', {});
  const app = {
    state: { is_host: true, name: 'studio' },
    render: () => morph(root, [h('div', {}, findable.render())]),
    fail: () => undefined,
  } as unknown as App;
  const findable = new Findable(app);
  const show = async () => {
    await findable.load();
    app.render();
  };
  const click = (text: string) => {
    const found = [...root.querySelectorAll('button')].find((b) => b.textContent === text);
    if (!found) throw new Error(`no button ${text}`);
    found.click();
  };
  return { root, posted, server, show, click };
}

describe('a machine asking to join', () => {
  it('shows the code and approves only that request', async () => {
    const { root, posted, server, show, click } = setUp(request('a1', 'waiting'));
    await show();
    expect(root.querySelector('.pairing-code')?.textContent).toBe('123 456');
    // The name comes from the network: it is text, not markup.
    expect(root.querySelector('b')).toBeNull();
    expect(root.querySelector('button[autofocus]')?.textContent).toBe(en['ui.request.reject']);
    // A newer request does not take the place of the one being looked at.
    server.requests = [request('b2', 'waiting', '999999'), request('a1', 'waiting')];
    await show();
    expect(root.querySelector('.pairing-code')?.textContent).toBe('123 456');
    click(en['ui.request.approve']);
    await vi.waitFor(() =>
      expect(posted).toEqual([['/api/discovery/requests/a1', { approve: true }]]),
    );
  });

  it('moves on after a rejection', async () => {
    const { root, posted, server, show, click } = setUp(request('a1', 'waiting'));
    await show();
    click(en['ui.request.reject']);
    server.requests = [request('a1', 'rejected')];
    await vi.waitFor(() => expect(root.querySelector('dialog')).toBeNull());
    expect(posted).toEqual([['/api/discovery/requests/a1', { approve: false }]]);
  });

  it('says that one which gave up added nothing', async () => {
    const { root, server, show, click } = setUp(request('a1', 'waiting'));
    await show();
    server.requests = [request('a1', 'cancelled')];
    await show();
    expect(root.textContent).toContain(en['ui.request.gone']);
    click(en['ui.request.done']);
    expect(root.querySelector('dialog')).toBeNull();
  });

  it('does not bring up what ended before it was seen', async () => {
    const { root, show } = setUp(request('a1', 'expired'));
    await show();
    expect(root.querySelector('dialog')).toBeNull();
  });
});

describe('the switch', () => {
  it('tells the owner when too many have tried', async () => {
    const { server } = setUp();
    const app = { state: { name: 'studio' } } as unknown as App;
    const findable = new Findable(app);
    const text = () => {
      const root = h('div', {});
      morph(root, [h('div', {}, ...findable.instructions())]);
      return root.textContent;
    };
    await findable.load();
    expect(text()).not.toContain(en['ui.find.too_many']);
    server.too_many = true;
    await findable.load();
    expect(text()).toContain(en['ui.find.too_many']);
  });
});

describe('saving the name others see', () => {
  it('keeps it when Save is pressed again, and an emptied box asks for the default', async () => {
    const sent: unknown[] = [];
    vi.stubGlobal('fetch', (_: string, init: { method: string; body?: string }) => {
      if (init.method === 'PUT') sent.push(JSON.parse(init.body ?? '{}'));
      return Promise.resolve({ ok: true, status: 200, json: () => ({}) });
    });
    const state = { is_host: true, name: 'studio' };
    const root = h('div', {});
    const app = {
      state,
      render: () => morph(root, [h('div', {}, findable.group())]),
      reload: () => {
        app.render();
        return Promise.resolve();
      },
      fail: () => undefined,
    } as unknown as App;
    const findable: Findable = new Findable(app);
    app.render();
    const box = () => {
      const found = root.querySelector('input');
      if (!found) throw new Error('no name box');
      return found;
    };
    const save = async () => {
      root.querySelector('form')?.dispatchEvent(new Event('submit', { cancelable: true }));
      await new Promise((done) => setTimeout(done));
    };
    const type = (value: string) => {
      box().value = value;
      box().dispatchEvent(new Event('input'));
    };

    type('office');
    state.name = 'office'; // what the server answers with from now on
    await save();
    await save();
    expect(sent).toEqual([{ name: 'office' }]);
    expect(box().value).toBe('office');

    type('');
    await save();
    expect(sent).toEqual([{ name: 'office' }, { name: '' }]);
  });
});
