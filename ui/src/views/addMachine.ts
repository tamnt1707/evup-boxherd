import { del, get, post, segment, toApiError } from '../lib/api';
import { h, type Child } from '../lib/dom';
import { countdown, untilNextSecond } from '../lib/format';
import { errorText, t } from '../lib/i18n';
import type { ApiError, Invite } from '../lib/types';
import type { App } from '../lib/view';
import { button, dialog, errorNotice, notice, textarea } from '../lib/widgets';

/** The "Add machine" dialog: one invite, its countdown and who used it. */
export class AddMachine {
  open = false;
  private invite: Invite | undefined;
  private error: ApiError | undefined;
  private copied = false;
  private tick: number | undefined;
  /** This dialog switched "let new machines find this one" on. */
  private switchedOn = false;

  constructor(private readonly app: App) {}

  async start(): Promise<void> {
    this.open = true;
    this.invite = this.error = undefined;
    this.copied = this.switchedOn = false;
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
    // What the dialog switched on, it switches off; a switch set in Settings stays.
    if (this.switchedOn) this.app.findable.set(false);
    this.switchedOn = false;
    this.app.render();
  };

  private found(): Child[] {
    const { findable } = this.app;
    const on = findable.state.on;
    return [
      h('h3', {}, t('ui.find.other')),
      ...findable.instructions(),
      errorNotice(findable.action.error),
      h(
        'div',
        { class: 'row', 'data-key': 'find' },
        button(
          t(on ? 'ui.find.stop' : 'ui.find.start'),
          () => {
            this.switchedOn = !on;
            findable.set(!on);
          },
          { disabled: findable.action.busy },
        ),
      ),
    ];
  }

  private async copy(text: string): Promise<void> {
    try {
      await navigator.clipboard.writeText(text);
      this.copied = true;
    } catch {
      // Without clipboard access the text stays selectable.
      document.querySelector<HTMLTextAreaElement>('#invite')?.select();
    }
    this.app.render();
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
      const box = textarea(code, () => undefined, {
        id: 'invite',
        class: 'mono',
        readonly: true,
        rows: 4,
      });
      return [
        h('ol', {}, h('li', {}, t('ui.add.step1')), h('li', {}, t('ui.add.step2'))),
        h('div', { class: 'field' }, h('label', { for: 'invite' }, t('ui.add.invite')), box),
        h(
          'div',
          { class: 'row between' },
          button(this.copied ? t('ui.app.copied') : t('ui.app.copy'), () => void this.copy(code), {
            class: 'primary',
          }),
          h('span', { class: 'small' }, t('ui.add.expires', { time: countdown(invite.expires) })),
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
