import { get, post, put } from '../lib/api';
import { Copier } from '../lib/copy';
import { h, type Child } from '../lib/dom';
import { errorText, t, type UiKey } from '../lib/i18n';
import { RELEASES } from '../lib/links';
import type { UpdateState } from '../lib/types';
import { Action, type App } from '../lib/view';
import { button, errorNotice, group, notice, row, segmented } from '../lib/widgets';

/**
 * Whether there is a newer Boxherd, and installing it. Shared by Settings and
 * the sidebar, and watched on every screen.
 */
export class Updates {
  state: UpdateState | undefined;
  private readonly action: Action;
  private readonly copier: Copier;
  private checking = false;
  private timer: number | undefined;

  constructor(private readonly app: App) {
    this.action = new Action(app);
    this.copier = new Copier(app);
  }

  /** A newer version that is not installed yet. */
  get available(): string | undefined {
    return this.state?.available;
  }

  /** Keeps reading the state; often while something is being installed. */
  async watch(): Promise<void> {
    window.clearTimeout(this.timer);
    try {
      this.state = await get<UpdateState>('/api/update');
      this.app.render();
    } catch {
      // The screen's own polling reports a server that is gone.
    }
    this.timer = window.setTimeout(() => void this.watch(), this.state?.stage ? 1000 : 60_000);
  }

  /** Asks for the latest release now. A failure shows as "could not check". */
  async check(): Promise<void> {
    this.checking = true;
    this.app.render();
    try {
      this.state = await post<UpdateState>('/api/update/check');
    } catch {
      // Shown by the screen's own polling.
    } finally {
      this.checking = false;
      this.app.render();
    }
  }

  private install(): void {
    void this.action.run(async () => {
      this.state = await post<UpdateState>('/api/update/install');
      void this.watch();
    });
  }

  private setAuto(on: boolean): void {
    void this.action.run(async () => {
      await put('/api/settings', { auto_update: on });
      this.state = await get<UpdateState>('/api/update');
    });
  }

  private status(state: UpdateState): Child {
    if (state.build === 'development') return t('ui.settings.update_development');
    if (state.build) return t('ui.settings.update_uncomparable', { version: state.current });
    if (state.available) return t('ui.settings.update_available', { version: state.available });
    if (this.checking || !state.checked) return t('ui.settings.update_checking');
    return t(state.check_error ? 'ui.settings.update_unknown' : 'ui.settings.update_current');
  }

  /** The notice at the foot of the sidebar, while a newer version waits. */
  card(): Child {
    const state = this.state;
    const version = state?.available;
    if (!state || !version) return false;
    const stuck = state.blocked ?? state.error ?? this.action.error;
    return h(
      'div',
      { class: 'update-card', 'data-key': 'update-card' },
      h('p', { role: 'status' }, t('ui.settings.update_available', { version })),
      stuck
        ? h('a', { href: '#/settings' }, t('ui.nav.update_details'))
        : state.stage
          ? h('p', {}, t(`ui.settings.update_${state.stage}`))
          : button(t('ui.settings.update_action'), () => this.install(), {
              class: 'primary',
              disabled: this.action.busy,
            }),
    );
  }

  /** The group in Settings. */
  render(): Child {
    const state = this.state;
    if (!state) return false;
    const { available, blocked, stage, installed, restart } = state;
    const done: Record<UpdateState['restart'], UiKey> = {
      relaunch: 'ui.settings.update_relaunch',
      app: 'ui.settings.update_app',
      ui: 'ui.settings.update_ui',
    };
    return group(
      'update',
      {
        title: t('ui.settings.update'),
        footer: [
          installed && notice('ok', t(done[restart], { version: installed })),
          blocked && notice('warn', errorText(blocked)),
          state.error && notice('error', errorText(state.error)),
          errorNotice(this.action.error),
        ],
      },
      row(
        'update-state',
        h('span', { role: 'status' }, this.status(state)),
        available &&
          h(
            'a',
            { href: RELEASES, target: '_blank', rel: 'noopener noreferrer' },
            t('ui.settings.update_notes'),
          ),
        stage
          ? h('span', {}, t(`ui.settings.update_${stage}`))
          : available &&
              !blocked &&
              button(t('ui.settings.update_action'), () => this.install(), {
                class: 'primary',
                disabled: this.action.busy,
              }),
      ),
      blocked?.args?.command && this.copier.row('update-command', blocked.args.command),
      row(
        'update-auto',
        h('span', {}, t('ui.settings.update_auto')),
        segmented(
          t('ui.settings.update_auto'),
          [
            ['off', t('ui.find.off')],
            ['on', t('ui.find.on')],
          ],
          state.auto ? 'on' : 'off',
          (v) => this.setAuto(v === 'on'),
          this.action.busy,
        ),
      ),
    );
  }
}
