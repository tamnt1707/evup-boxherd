import { get, post, put, segment } from '../lib/api';
import { h, type Child } from '../lib/dom';
import { countdown } from '../lib/format';
import { errorText, t } from '../lib/i18n';
import type { Discovery, JoinRequest } from '../lib/types';
import { Action, type App } from '../lib/view';
import {
  button,
  errorNotice,
  fieldRow,
  group,
  input,
  keyedDialog,
  notice,
  pairingCode,
  row,
  segmented,
  warning,
} from '../lib/widgets';

const off: Discovery = { on: false, addresses: [], requests: [] };
const open = (r: JoinRequest) => r.state === 'waiting' || r.state === 'approved';

/**
 * "Let new machines find this one": the switch, and the question asked about
 * each machine that wants to join. The question appears on whatever screen is
 * shown.
 */
export class Findable {
  state: Discovery = off;
  readonly action: Action;
  private readonly answer: Action;
  private readonly rename: Action;
  /** The host's name as typed, until it is saved. */
  private name: string | undefined;
  /** The request the dialog is about. */
  private shown: string | undefined;
  private readonly dismissed = new Set<string>();
  private timer: number | undefined;

  constructor(private readonly app: App) {
    this.action = new Action(app);
    this.answer = new Action(app);
    this.rename = new Action(app);
  }

  /** Keeps looking for requests; often only while the switch is on. */
  async watch(): Promise<void> {
    window.clearTimeout(this.timer);
    if (this.app.state.is_host) {
      try {
        await this.load();
        this.app.render();
      } catch {
        // The screen's own polling reports a server that is gone.
      }
    }
    const busy = this.state.on || this.state.requests.some(open);
    this.timer = window.setTimeout(() => void this.watch(), busy ? 1500 : 5000);
  }

  async load(): Promise<void> {
    this.accept(await get<Discovery>('/api/discovery'));
  }

  private accept(state: Discovery): void {
    this.state = state;
    const current = state.requests.find((r) => r.id === this.shown);
    // One that the person rejected needs no further word.
    if (current?.state === 'rejected') this.dismissed.add(current.id);
    if (!current || this.dismissed.has(current.id))
      this.shown = state.requests.find((r) => open(r) && !this.dismissed.has(r.id))?.id;
  }

  set = (on: boolean): void =>
    void this.action.run(async () => {
      this.accept(await put<Discovery>('/api/discovery', { on }));
      void this.watch();
    });

  /** The request the person is being asked about, if any. */
  get request(): JoinRequest | undefined {
    return this.state.requests.find((r) => r.id === this.shown);
  }

  private decide(id: string, approve: boolean): void {
    void this.answer.run(async () => {
      try {
        await post(`/api/discovery/requests/${segment(id)}`, { approve });
      } finally {
        if (!approve) this.dismissed.add(id);
        await this.load();
      }
    });
  }

  private dismiss(id: string): void {
    this.dismissed.add(id);
    this.accept(this.state);
    this.app.render();
  }

  private body(r: JoinRequest): Child[] {
    const done = button(t('ui.request.done'), () => this.dismiss(r.id), { class: 'primary' });
    const end = (child: Child) => [child, h('div', { class: 'row end' }, done)];
    switch (r.state) {
      case 'waiting':
        return [
          pairingCode(r.code),
          h('p', {}, t('ui.request.check')),
          errorNotice(this.answer.error),
          h(
            'div',
            { class: 'row end' },
            // First in line for the keyboard: Enter must not let a machine in.
            button(t('ui.request.reject'), () => this.decide(r.id, false), {
              autofocus: true,
              disabled: this.answer.busy,
            }),
            button(t('ui.request.approve'), () => this.decide(r.id, true), {
              class: 'primary',
              disabled: this.answer.busy,
            }),
          ),
        ];
      case 'approved':
        return [
          pairingCode(r.code),
          h('p', { role: 'status' }, t('ui.request.approved')),
          h(
            'div',
            { class: 'row end' },
            button(t('ui.app.close'), () => this.dismiss(r.id)),
          ),
        ];
      case 'paired':
        return end(notice('ok', t('ui.request.joined', { name: r.alias ?? r.name })));
      case 'failed':
        return end(r.error && notice('error', errorText(r.error)));
      default:
        return end(notice('warn', t('ui.request.gone')));
    }
  }

  render(): Child {
    const r = this.request;
    if (!r) return false;
    return keyedDialog(
      'request',
      t('ui.request.title'),
      // Escape refuses a machine that waits, and only closes what has ended.
      () => (r.state === 'waiting' ? this.decide(r.id, false) : this.dismiss(r.id)),
      h('p', { class: 'muted' }, t('ui.request.from', { name: r.name, addr: r.addr })),
      ...this.body(r),
    );
  }

  private saveName(): void {
    // Nothing typed, nothing to save: an empty name asks for the computer's.
    const name = this.name;
    if (name === undefined) return;
    void this.rename.run(async () => {
      await put('/api/settings', { name });
      this.name = undefined;
      await this.app.reload();
    });
  }

  /** The "New machines" group, in Settings and in Connect. */
  group(): Child {
    const on = this.state.on;
    return group(
      'find',
      {
        title: t('ui.find.title'),
        footer: [
          h('p', {}, t('ui.find.hint')),
          h('p', {}, t('ui.find.name_hint')),
          errorNotice(this.action.error),
          errorNotice(this.rename.error),
        ],
      },
      fieldRow(
        'ui.find.name',
        'host-name',
        input(this.name ?? this.app.state.name ?? '', (v) => (this.name = v), { maxlength: 64 }),
        { onsubmit: () => this.saveName() },
        h('button', { type: 'submit', disabled: this.rename.busy }, t('ui.app.save')),
      ),
      row(
        'find-switch',
        h('span', {}, t('ui.find.switch')),
        segmented(
          t('ui.find.switch'),
          [
            ['off', t('ui.find.off')],
            ['on', t('ui.find.on')],
          ],
          on ? 'on' : 'off',
          (v) => this.set(v === 'on'),
          this.action.busy,
        ),
      ),
      on && h('div', { class: 'pad stack-sm', 'data-key': 'find-how' }, ...this.instructions()),
    );
  }

  /** How long the switch stays on, and what to do on the new machine. */
  instructions(): Child[] {
    const s = this.state;
    if (!s.on) return [];
    return [
      s.too_many === true && warning('too-many', t('ui.find.too_many')),
      h('p', { 'data-key': 'how' }, t('ui.find.instructions', { name: this.app.state.name ?? '' })),
      s.addresses.length > 0 &&
        h(
          'p',
          { class: 'small muted', 'data-key': 'addresses' },
          t('ui.find.addresses', { addresses: s.addresses.join(', ') }),
        ),
      s.expires &&
        h(
          'p',
          { class: 'small', 'data-key': 'left' },
          t('ui.find.left', { time: countdown(s.expires) }),
        ),
    ];
  }
}
