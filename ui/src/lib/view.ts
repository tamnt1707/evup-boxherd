import { toApiError } from './api';
import type { Child } from './dom';
import { paint, track } from './feedback';
import type { Route } from './router';
import type { ApiError, AppState } from './types';
import type { Findable } from '../views/findable';
import type { Updates } from '../views/updates';

/** What a screen can ask of the application. */
export interface App {
  readonly state: AppState;
  render(): void;
  /** Reads the app state again, for example after the role changed. */
  reload(): Promise<void>;
  navigate(hash: string): void;
  /** Keeps the counts shown in the sidebar up to date. */
  tally(counts: { machines?: number; running?: number }): void;
  /** Reports an error that affects the whole app, such as an expired session. */
  fail(error: ApiError): void;
  /** Whether this host can be found, shared by every screen. */
  readonly findable: Findable;
  /** Newer releases, shared by Settings and the sidebar. */
  readonly updates: Updates;
}

export interface View {
  render(): Child[];
  /** Loads or refreshes the data. Returns the delay until the next call, in ms. */
  poll?(): Promise<number>;
  dispose?(): void;
  /** Moves to another route of the same screen, keeping what was loaded. */
  select?(route: Route): void;
}

/** Tracks one user action: whether it runs and how it failed. */
export class Action {
  busy = false;
  error: ApiError | undefined;

  constructor(private readonly app: App) {}

  async run(work: () => Promise<void>): Promise<boolean> {
    if (this.busy) return false;
    const outcome = track();
    this.busy = true;
    this.error = undefined;
    this.app.render();
    paint();
    try {
      await work();
      outcome(true);
      return true;
    } catch (error) {
      this.error = toApiError(error);
      this.app.fail(this.error);
      outcome(false);
      return false;
    } finally {
      this.busy = false;
      this.app.render();
      paint();
    }
  }
}
