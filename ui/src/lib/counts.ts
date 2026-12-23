/* The sidebar's counts, on a screen that does not load these lists itself. */
import { get } from './api';
import type { JobRef, Machines } from './types';
import type { App } from './view';

const EVERY = 5000;

let timer: number | ReturnType<typeof setTimeout> | undefined;

/** Keeps the counts current while shown() names a screen without the lists. */
export function watchCounts(app: App, shown: () => string): void {
  clearTimeout(timer);
  const again = async () => {
    if (app.state.is_host && ['connect', 'settings'].includes(shown())) {
      try {
        const { machines } = await get<Machines>('/api/machines');
        const { jobs } = await get<{ jobs: JobRef[] }>('/api/jobs');
        app.tally({
          machines: machines.length,
          running: jobs.filter((j) => j.state === 'running').length,
        });
        app.render();
      } catch {
        // The screen's own polling reports a server that is gone.
      }
    }
    timer = setTimeout(() => void again(), EVERY);
  };
  void again();
}
