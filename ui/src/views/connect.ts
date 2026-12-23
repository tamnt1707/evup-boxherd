import { del, get, post, put } from '../lib/api';
import { h, type Child } from '../lib/dom';
import { since } from '../lib/format';
import { errorText, t, type UiKey } from '../lib/i18n';
import type { AwakeMode, ClientView, FoundHost, JoinPlan, JoinView } from '../lib/types';
import { toggleMenu, type RowMenu } from '../lib/menu';
import { Action, type App, type View } from '../lib/view';
import {
  awakeGroup,
  button,
  confirmDialog,
  errorNotice,
  fieldRow,
  group,
  input,
  notice,
  pairingCode,
  row,
  spinner,
  textarea,
  warning,
} from '../lib/widgets';

/**
 * The stages Join reports. The SSH ones appear only when they are needed, and
 * the two about the code only with a host found on the network.
 */
export function stagesFor(current: string, needsSSH: boolean, found = false): string[] {
  const out = ['connecting'];
  if (found) out.push('compare', 'waiting_approval');
  // The manual step replaces the automatic one, which did not work.
  if (needsSSH) out.push(current === 'manual_ssh' ? 'manual_ssh' : 'enabling_ssh');
  out.push('verifying', 'service');
  return out;
}

/** The command a person types when boxherd could not turn SSH on itself. */
export function manualCommand(platform: string, command: string): string {
  if (platform === 'darwin') return `sudo ${command}`;
  return `sudo sh -c '${command}'`;
}

export function connectView(app: App): View {
  let view: ClientView | undefined;
  let join: JoinView = { state: 'idle' };
  let plan: JoinPlan | undefined;
  let confirming = false;
  let chosen: AwakeMode | undefined;
  const draft = { invite: '', alias: '', address: '' };
  // The address chosen, when not an invite.
  let address = '';
  let hosts: FoundHost[] | undefined;
  const search = new Action(app);
  const review = new Action(app);
  const connect = new Action(app);
  const action = new Action(app);

  const load = async () => {
    const before = join.state;
    join = await get<JoinView>('/api/join');
    view = await get<ClientView>('/api/client');
    if (before === 'running' && join.state === 'done') await app.reload();
    if (hosts === undefined && !view.paired && join.state !== 'running') void scan();
  };

  const scan = () =>
    search.run(async () => {
      hosts = [];
      hosts = (await post<{ hosts?: FoundHost[] }>('/api/scan')).hosts ?? [];
    });

  const target = () => (address ? { address } : { invite: draft.invite.trim() });

  const reviewChanges = (to = '') =>
    void review.run(async () => {
      address = to;
      await del('/api/join');
      join = { state: 'idle' };
      plan = await post<JoinPlan>('/api/join/plan', target());
      draft.alias ||= plan.alias;
    });

  // One box for both: type an address, or take a host from the menu beside it.
  const hostMenu: RowMenu = {
    key: 'hosts',
    name: '',
    entries: () => [
      ...(hosts ?? []).map((f) => ({
        // Two hosts may have one name: the address tells them apart.
        label: `${f.name} · ${f.addr} · ${f.tailscale ? 'Tailscale' : t('ui.connect.via_lan')}`,
        run: () => {
          draft.address = f.addr;
          reviewChanges(f.addr.includes(':') ? `[${f.addr}]:${f.port}` : `${f.addr}:${f.port}`);
        },
      })),
      ...(hosts?.length ? ['separator' as const] : []),
      { label: t('ui.connect.search'), run: () => void scan(), disabled: search.busy },
    ],
    changed: () => app.render(),
  };

  const found = (): string => {
    if (search.busy) return t('ui.connect.searching');
    if (!hosts?.length) return t('ui.connect.none');
    return t('ui.connect.count', { count: hosts.length });
  };

  const hostPicker = () => {
    const box = input(draft.address, (v) => (draft.address = v), {
      required: true,
      placeholder: t('ui.connect.address_hint'),
    });
    const picker = fieldRow(
      'ui.connect.address',
      'host-address',
      box,
      { hint: 'hosts-status', onsubmit: () => reviewChanges(draft.address.trim()) },
      button('▾', () => undefined, {
        class: 'picker',
        'aria-label': t('ui.connect.found'),
        'aria-haspopup': 'menu',
        title: t('ui.connect.found'),
      }),
      h('button', { type: 'submit', disabled: review.busy }, t('ui.connect.address_go')),
    );
    const open = picker.querySelector<HTMLButtonElement>('.picker');
    if (open) open.onclick = (e) => toggleMenu(hostMenu, e.currentTarget as Element);
    picker.setAttribute('data-menu-row', hostMenu.key);
    return group(
      'found',
      {
        footer: [
          h('p', { id: 'hosts-status', role: 'status' }, found()),
          errorNotice(search.error),
          address !== '' && errorNotice(review.error),
        ],
      },
      picker,
    );
  };

  // Connecting from a host gives the other host a way to its machines.
  const dual = () => app.state.is_host && warning('dual', t('ui.warn.dual'));

  const inviteForm = () =>
    group(
      'invite',
      {
        title: t('ui.connect.invite_title'),
        onsubmit: () => reviewChanges(),
        footer: [
          h('p', { id: 'invite-hint' }, t('ui.connect.invite_hint')),
          dual(),
          address === '' && errorNotice(review.error),
        ],
      },
      fieldRow(
        'ui.connect.invite',
        'invite',
        textarea(draft.invite, (v) => (draft.invite = v), {
          required: true,
          rows: 2,
          class: 'mono',
          spellcheck: 'false',
        }),
        { hint: 'invite-hint' },
      ),
      h(
        'div',
        { class: 'line end' },
        h(
          'button',
          { type: 'submit', class: 'primary', disabled: review.busy },
          t('ui.connect.review'),
        ),
      ),
    );

  const changes = (p: JoinPlan) =>
    group(
      'changes',
      {
        title: t('ui.connect.changes'),
        onsubmit: () =>
          void connect.run(async () => {
            join = await post<JoinView>('/api/join', { ...target(), alias: draft.alias.trim() });
          }),
        footer: [h('p', { id: 'alias-hint' }, t('ui.edit.alias_hint')), errorNotice(connect.error)],
      },
      ...[
        t(p.ssh_command ? 'ui.connect.change_ssh' : 'ui.connect.change_ssh_on'),
        t(p.lan ? 'ui.connect.change_key_lan' : 'ui.connect.change_key', {
          addrs: p.host_addrs.join(', '),
        }),
        t('ui.connect.change_service'),
        t('ui.connect.change_config'),
      ].map((text, i) => h('p', { class: 'pad', 'data-key': `change-${i}` }, text)),
      fieldRow(
        'ui.connect.alias',
        'alias',
        input(draft.alias, (v) => (draft.alias = v), { required: true }),
        { hint: 'alias-hint' },
      ),
      // In the box, above the buttons: read before connecting, however small the window.
      h(
        'div',
        { class: 'pad stack-sm', 'data-key': 'warnings' },
        warning('run-as', t('ui.warn.run_as', { user: app.state.user })),
        dual(),
      ),
      h(
        'div',
        { class: 'line' },
        button(t('ui.connect.back'), () => {
          plan = undefined;
          app.render();
        }),
        h(
          'button',
          { type: 'submit', class: 'primary', disabled: connect.busy },
          t('ui.connect.confirm'),
        ),
      ),
    );

  const progress = () => {
    const current = join.stage ?? 'connecting';
    const stages = stagesFor(
      current,
      Boolean(join.command) || current === 'enabling_ssh' || current === 'manual_ssh',
      Boolean(join.compare),
    );
    const at = stages.indexOf(current);
    return group(
      'progress',
      { title: t('ui.connect.progress') },
      h(
        'div',
        { class: 'pad', 'data-key': 'stages' },
        h(
          'ol',
          { class: 'steps', 'aria-live': 'polite' },
          stages.map((stage, i) =>
            h(
              'li',
              {
                'data-key': stage,
                class: i < at ? 'done' : i === at ? 'current' : '',
                'aria-current': i === at ? 'step' : false,
              },
              t(`ui.connect.stage_${stage}` as UiKey),
              i < at && ` ${t('ui.connect.stage_done')}`,
              i === at && ` ${t('ui.connect.stage_current')}`,
            ),
          ),
        ),
      ),
      current === 'manual_ssh' && manual(),
      join.compare && (current === 'compare' || current === 'waiting_approval') && codeCheck(),
      h(
        'div',
        { class: 'line end', 'data-key': 'cancel' },
        button(
          t('ui.connect.cancel'),
          () =>
            void action.run(async () => {
              await del('/api/join');
            }),
        ),
      ),
    );
  };

  const codeCheck = () => {
    const c = join.compare;
    if (!c) return false;
    const asking = join.stage === 'compare';
    return h(
      'div',
      { class: 'pad stack-sm', 'data-key': 'code' },
      h('h3', {}, asking ? t('ui.connect.compare_title', { host: c.host }) : c.host),
      h('p', { class: 'small muted' }, c.addr),
      pairingCode(c.code),
      h('p', {}, t(asking ? 'ui.connect.compare_body' : 'ui.connect.approval_body')),
      errorNotice(action.error),
      asking &&
        h(
          'div',
          { class: 'row end' },
          button(
            t('ui.connect.compare_confirm'),
            () =>
              void action.run(async () => {
                await post('/api/join/confirm', { code: c.code });
                await load();
              }),
            { class: 'primary', disabled: action.busy },
          ),
        ),
    );
  };

  const manual = () => {
    const mac = app.state.platform === 'darwin';
    return h(
      'div',
      { class: 'pad stack-sm', 'data-key': 'manual' },
      warning('manual-title', t('ui.connect.manual_title')),
      h('p', {}, t(mac ? 'ui.connect.manual_mac' : 'ui.connect.manual_linux')),
      join.command &&
        h('pre', { class: 'command' }, manualCommand(app.state.platform, join.command)),
      h('p', { class: 'small muted' }, t('ui.connect.manual_wait')),
    );
  };

  const failure = (): Child =>
    join.state === 'error' && join.error && notice('error', errorText(join.error));

  const fact = (label: UiKey, value: Child) =>
    row(label, h('span', {}, t(label)), h('span', { class: 'muted' }, value));

  const setAwake = (mode: AwakeMode) => {
    chosen = mode;
    void action.run(async () => {
      try {
        await put('/api/client/awake', { mode });
        await load();
      } finally {
        chosen = undefined;
      }
    });
  };

  const paired = (v: ClientView) => {
    const report = v.report;
    const running = report?.running ?? [];
    const caveat = join.result?.warning;
    return [
      join.state === 'done' && notice('ok', t('ui.connect.done', { name: v.alias })),
      caveat && notice('warn', errorText(caveat)),
      group(
        'status',
        {
          title: t('ui.client.paired', { addr: v.host_addr }),
          footer: [
            report?.awake_error &&
              warning('refused', t('ui.awake.refused', { detail: report.awake_error })),
            h('p', { 'data-key': 'limits' }, t('ui.awake.limits')),
          ],
        },
        fact('ui.client.name', v.alias),
        fact('ui.client.ssh', t(v.ssh_on ? 'ui.client.on' : 'ui.client.off')),
        fact(
          'ui.client.service',
          t(report?.service ? 'ui.client.running' : 'ui.client.not_running'),
        ),
        fact(
          'ui.claude.title',
          report && report.claude_version !== '' ? report.claude_version : t('ui.claude.missing'),
        ),
        fact(
          'ui.claude.login',
          t(report?.logged_in ? 'ui.claude.logged_in' : 'ui.claude.logged_out'),
        ),
        row(
          'awake',
          h('span', {}, t('ui.awake.label')),
          awakeGroup(chosen ?? v.awake, setAwake, action.busy),
        ),
      ),
      group(
        'jobs',
        { title: t('ui.client.jobs') },
        running.length === 0
          ? h('p', { class: 'pad muted' }, t('ui.client.no_jobs'))
          : h(
              'ul',
              { class: 'lines' },
              running.map((j) =>
                h(
                  'li',
                  { class: 'line', 'data-key': j.name },
                  h('strong', {}, j.name),
                  h(
                    'span',
                    { class: 'muted' },
                    t('ui.machine.running_for', { duration: since(j.started) }),
                  ),
                ),
              ),
            ),
      ),
      group(
        'disconnect',
        { title: t('ui.client.disconnect'), footer: [errorNotice(action.error)] },
        h(
          'div',
          { class: 'line prose' },
          h('span', {}, t('ui.client.disconnect_body')),
          button(
            t('ui.client.disconnect'),
            () => {
              confirming = true;
              app.render();
            },
            { class: 'danger', disabled: action.busy },
          ),
        ),
      ),
    ];
  };

  const unpaired = (): Child[] => {
    if (join.state === 'running') return [progress()];
    return [
      failure(),
      join.state === 'error' &&
        h(
          'div',
          { 'data-key': 'again' },
          button(t('ui.connect.again'), () => {
            plan = undefined;
            hosts = undefined;
            void action.run(async () => {
              await del('/api/join');
              await load();
            });
          }),
        ),
      ...(plan ? [changes(plan)] : [hostPicker(), inviteForm()]),
    ];
  };

  const disconnect = () => {
    confirming = false;
    void action.run(async () => {
      await post('/api/client/leave');
      await del('/api/join');
      plan = undefined;
      hosts = undefined;
      draft.invite = draft.address = '';
      await app.reload();
      await load();
    });
  };

  return {
    render: () => [
      h(
        'div',
        { class: 'page stack' },
        h('h1', {}, t(view?.paired ? 'ui.client.title' : 'ui.connect.title')),
        !view ? spinner() : view.paired && join.state !== 'running' ? paired(view) : unpaired(),
        // A host can also let others in from here, not only join another one.
        app.state.is_host && join.state !== 'running' && app.findable.group(),
      ),
      confirming &&
        confirmDialog(
          t('ui.client.disconnect_confirm'),
          t('ui.client.disconnect_effect'),
          t('ui.client.disconnect'),
          disconnect,
          () => {
            confirming = false;
            app.render();
          },
        ),
    ],
    poll: async () => {
      await load();
      // Until paired, a join may start at any moment, and a code must show at once.
      return join.state !== 'running' && view?.paired ? 4000 : 1000;
    },
  };
}
