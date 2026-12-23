import { INSTALL_CLI, quote } from '../lib/commands';
import { Copier } from '../lib/copy';
import { del, get, post, segment, toApiError } from '../lib/api';
import { h, type Child } from '../lib/dom';
import { countdown, untilNextSecond } from '../lib/format';
import { errorText, t, type UiKey } from '../lib/i18n';
import type { ApiError, Invite } from '../lib/types';
import type { App } from '../lib/view';
import { button, dialog, errorNotice, notice } from '../lib/widgets';

/** The "Add machine" dialog: one invite, its countdown and who used it. */
export class AddMachine {
  open = false;
  private invite: Invite | undefined;
  private error: ApiError | undefined;
  private tick: number | undefined;
  private readonly copier: Copier;

  constructor(private readonly app: App) {
    this.copier = new Copier(app);
  }

  async start(): Promise<void> {
    this.open = true;
    this.invite = this.error = undefined;
    this.copier.reset();
    this.app.render();
    try {
      this.invite = await post<Invite>('/api/invite');
    } catch (error) {
      this.error = toApiError(error);
      this.app.fail(this.error);
    }
    this.app.render();
  }

  async poll(): Promise<void> {
    if (!this.open || !this.invite?.active) return;
    const asked = this.invite;
    const next = await get<Invite>('/api/invite');
    // The dialog may have been closed or restarted while waiting.
    if (Object.is(asked, this.invite)) this.invite = next;
  }

  close = (): void => {
    this.open = false;
    if (this.invite?.active) void del('/api/invite').catch(() => undefined);
    this.invite = undefined;
    // "Let new machines find this one" stays as it is: the person may close this
    // and then go to the other machine. It goes off by itself, and the sidebar
    // says while it is on.
    this.app.render();
  };

  private found(): Child[] {
    const { findable } = this.app;
    const on = findable.state.on;
    return [
      h('h3', {}, t('ui.find.other')),
      ...findable.instructions(),
      on && this.copier.row('find-join', 'boxherd join'),
      errorNotice(findable.action.error),
      h(
        'div',
        { class: 'row', 'data-key': 'find' },
        button(t(on ? 'ui.find.stop' : 'ui.find.start'), () => findable.set(!on), {
          disabled: findable.action.busy,
        }),
      ),
    ];
  }

  // The page redraws on its own beat, which is not the countdown's: redraw when
  // the next second is due, so that every figure stays for one second.
  private scheduleTick(until: string): void {
    window.clearTimeout(this.tick);
    this.tick = window.setTimeout(() => {
      if (this.open) this.app.render();
    }, untilNextSecond(until));
  }

  private body(): Child[] {
    const invite = this.invite;
    if (this.error) return [notice('error', errorText(this.error))];
    if (!invite) return [h('p', { role: 'status' }, t('ui.add.creating'))];
    if (invite.active && invite.invite && invite.expires) {
      const code = invite.invite;
      if (Date.parse(invite.expires) > Date.now()) this.scheduleTick(invite.expires);
      const step = (key: UiKey, ...children: Child[]) =>
        h('li', { 'data-key': key }, h('p', {}, t(key)), ...children);
      return [
        h(
          'ol',
          { class: 'steps' },
          step('ui.add.step1', this.copier.row('install', INSTALL_CLI)),
          step(
            'ui.add.step2',
            this.copier.row('join', `boxherd join ${quote(code)}`),
            h('p', { class: 'small' }, t('ui.add.expires', { time: countdown(invite.expires) })),
          ),
          step('ui.add.step3'),
        ),
        h('p', { class: 'small', 'data-key': 'app' }, t('ui.add.app')),
        h(
          'div',
          { class: 'row', 'data-key': 'invite' },
          this.copier.button(code, 'ui.add.copy_invite'),
        ),
        h('p', { class: 'small muted' }, t('ui.add.secret')),
        h('p', { class: 'small', role: 'status' }, t('ui.add.waiting')),
      ];
    }
    if (invite.alias) {
      const name = invite.alias;
      return [
        notice('ok', t('ui.add.joined', { name })),
        h(
          'a',
          {
            class: 'button',
            href: `#/machines/${segment(name)}`,
            // Following the link alone would leave this dialog over the machine.
            onclick: (e: Event) => {
              e.preventDefault();
              this.close();
              this.app.navigate(`#/machines/${segment(name)}`);
            },
          },
          t('ui.add.open', { name }),
        ),
      ];
    }
    return [
      invite.error && notice('warn', errorText(invite.error)),
      button(t('ui.add.again'), () => void this.start(), { class: 'primary' }),
    ];
  }

  render(): Child {
    return (
      this.open &&
      dialog(
        t('ui.add.title'),
        this.close,
        ...this.body(),
        ...this.found(),
        h('div', { class: 'row' }, button(t('ui.app.close'), this.close)),
      )
    );
  }
}
