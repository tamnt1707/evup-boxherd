import { afterEach, describe, expect, it, vi } from 'vitest';
import { watchCounts } from '../src/lib/counts';
import type { App } from '../src/lib/view';

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe('the sidebar counts on screens that load no lists', () => {
  it('follow a machine that joins while the screen is open', async () => {
    vi.useFakeTimers();
    let machines: unknown[] = [];
    vi.stubGlobal('fetch', (path: string) =>
      Promise.resolve({
        ok: true,
        status: 200,
        json: () => (path === '/api/machines' ? { machines } : { jobs: [{ state: 'running' }] }),
      }),
    );
    const tally = vi.fn();
    const render = vi.fn();
    let section = 'settings';
    const app = { state: { is_host: true }, tally, render } as unknown as App;
    watchCounts(app, () => section);

    await vi.advanceTimersByTimeAsync(0);
    expect(tally).toHaveBeenLastCalledWith({ machines: 0, running: 1 });
    machines = [{}];
    await vi.advanceTimersByTimeAsync(5000);
    expect(tally).toHaveBeenLastCalledWith({ machines: 1, running: 1 });

    // A screen with the lists keeps the counts itself.
    section = 'machines';
    tally.mockClear();
    await vi.advanceTimersByTimeAsync(10_000);
    expect(tally).not.toHaveBeenCalled();
  });
});
