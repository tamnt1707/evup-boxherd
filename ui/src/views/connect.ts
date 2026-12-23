import { del, get, post, put } from '../lib/api';
import { h, type Child } from '../lib/dom';
import { since } from '../lib/format';
import { errorText, t, type UiKey } from '../lib/i18n';
import type { AwakeMode, ClientView, JoinPlan, JoinView } from '../lib/types';
import { Action, type App, type View } from '../lib/view';
import {
  awakeGroup,
  button,
  confirmDialog,
  errorNotice,
  field,
  form,
  input,
  notice,
  spinner,
  textarea,
} from '../lib/widgets';

/** The stages Join reports. The SSH ones appear only when they are needed. */
export function stagesFor(current: string, needsSSH: boolean): string[] {
  const out = ['connecting'];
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
  const draft = { invite: '', alias: '' };
  const review = new Action(app);
  const connect = new Action(app);
  const action = new Action(app);

  const load = async () => {
    const before = join.state;
    join = await get<JoinView>('/api/join');
    view = await get<ClientView>('/api/client');
    if (before === 'running' && join.state === 'done') await app.reload();
  };

  const reviewChanges = () =>
    void review.run(async () => {
      await del('/api/join');
      join = { state: 'idle' };
      plan = await post<JoinPlan>('/api/join/plan', { invite: draft.invite.trim() });
      draft.alias ||= plan.alias;
    });

  const inviteForm = () =>
    h(
      'section',
      { class: 'box pad', 'data-key': 'invite' },
      form(
        reviewChanges,
        field(
          'ui.connect.invite',
          'invite',
          textarea(draft.invite, (v) => (draft.invite = v), {
            required: true,
            rows: 4,
            class: 'mono',
            spellcheck: 'false',
          }),
          'ui.connect.invite_hint',
        ),
        errorNotice(review.error),
        h(
          'div',
          {},
          h(
            'button',
            { type: 'submit', class: 'primary', disabled: review.busy },
            t('ui.connect.review'),
          ),
        ),
      ),
    );

  const changes = (p: JoinPlan) =>
    h(
      'section',
      { class: 'box pad stack', 'data-key': 'changes' },
      h('h2', {}, t('ui.connect.changes')),
      h(
        'ul',
        {},
        h('li', {}, t(p.ssh_command ? 'ui.connect.change_ssh' : 'ui.connect.change_ssh_on')),
        h('li', {}, t('ui.connect.change_key', { addrs: p.host_addrs.join(', ') })),
        h('li', {}, t('ui.connect.change_service')),
        h('li', {}, t('ui.connect.change_config')),
      ),
      notice('warn', t('ui.warn.run_as', { user: app.state.user })),
      form(
        () =>
          void connect.run(async () => {
            join = await post<JoinView>('/api/join', {
              invite: draft.invite.trim(),
              alias: draft.alias.trim(),
            });
          }),
        field(
          'ui.connect.alias',
          'alias',
          input(draft.alias, (v) => (draft.alias = v), { required: true }),
          'ui.edit.alias_hint',
        ),
        errorNotice(connect.error),
        h(
          'div',
          { class: 'row between' },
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
      ),
    );

  const progress = () => {
    const current = join.stage ?? 'connecting';
    const stages = stagesFor(
      current,
      Boolean(join.command) || current === 'enabling_ssh' || current === 'manual_ssh',
    );
    const at = stages.indexOf(current);
    return h(
      'section',
      { class: 'box pad stack', 'data-key': 'progress' },
      h('h2', {}, t('ui.connect.progress')),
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
      current === 'manual_ssh' && manual(),
      h(
        'div',
        {},
        button(t('ui.connect.cancel'), () => void del('/api/join')),
      ),
    );
  };

  const manual = () => {
    const mac = app.state.platform === 'darwin';
    return notice(
      'warn',
      h(
        'div',
        { class: 'stack-sm' },
        h('strong', {}, t('ui.connect.manual_title')),
        h('p', {}, t(mac ? 'ui.connect.manual_mac' : 'ui.connect.manual_linux')),
        join.command &&
          h('pre', { class: 'command' }, manualCommand(app.state.platform, join.command)),
        h('p', { class: 'small' }, t('ui.connect.manual_wait')),
      ),
    );
  };

  const failure = (): Child =>
    join.state === 'error' && join.error && notice('error', errorText(join.error));

  const fact = (label: UiKey, value: Child) =>
    h(
      'div',
      { class: 'line', 'data-key': label },
      h('span', {}, t(label)),
      h('span', { class: 'muted' }, value),
    );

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
    const warning = join.result?.warning;
    return [
      join.state === 'done' && notice('ok', t('ui.connect.done', { name: v.alias })),
      warning && notice('warn', errorText(warning)),
      h(
        'section',
        { class: 'section', 'data-key': 'status' },
        h('h2', {}, t('ui.client.paired', { addr: v.host_addr })),
        h(
          'div',
          { class: 'box' },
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
          h(
            'div',
            { class: 'line', 'data-key': 'awake' },
            h('span', {}, t('ui.awake.label')),
            awakeGroup(chosen ?? v.awake, setAwake, action.busy),
          ),
          h(
            'div',
            { class: 'pad stack-sm', 'data-key': 'limits' },
            report?.awake_error &&
              notice('warn', t('ui.awake.refused', { detail: report.awake_error })),
            h('p', { class: 'small muted' }, t('ui.awake.limits')),
          ),
        ),
      ),
      h(
        'section',
        { class: 'section', 'data-key': 'jobs' },
        h('h2', {}, t('ui.client.jobs')),
        h(
          'div',
          { class: 'box' },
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
      ),
      h(
        'section',
        { class: 'section', 'data-key': 'disconnect' },
        h('h2', {}, t('ui.client.disconnect')),
        h('p', { class: 'muted' }, t('ui.client.disconnect_body')),
        errorNotice(action.error),
        h(
          'div',
          {},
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
      // Connecting from a host gives the other host a way to its machines.
      app.state.is_host && h('div', { 'data-key': 'dual' }, notice('warn', t('ui.warn.dual'))),
      failure(),
      join.state === 'error' &&
        h(
          'div',
          { 'data-key': 'again' },
          button(t('ui.connect.again'), () => {
            plan = undefined;
            void action.run(async () => {
              await del('/api/join');
              await load();
            });
          }),
        ),
      plan ? changes(plan) : inviteForm(),
    ];
  };

  const disconnect = () => {
    confirming = false;
    void action.run(async () => {
      await post('/api/client/leave');
      await del('/api/join');
      plan = undefined;
      draft.invite = '';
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
      ),
      confirming &&
        confirmDialog(
          t('ui.client.disconnect_confirm'),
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
      return join.state === 'running' ? 1000 : 4000;
    },
  };
}
