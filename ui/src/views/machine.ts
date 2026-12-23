import { del, get, patch, post, put, segment } from '../lib/api';
import { h, type Child } from '../lib/dom';
import { since } from '../lib/format';
import { errorText, t } from '../lib/i18n';
import { currentJob, lastSeen, measurements, osName, problemText } from '../lib/machine';
import type { AwakeMode, JobRef, Machine, Machines, Operation, Project } from '../lib/types';
import { Action, type App, type View } from '../lib/view';
import {
  awakeSelect,
  button,
  confirmDialog,
  errorNotice,
  field,
  form,
  input,
  jobChip,
  notice,
  spinner,
  statusChip,
  textarea,
} from '../lib/widgets';

interface Draft {
  alias: string;
  description: string;
  tags: string;
}

export const splitList = (text: string, separator: RegExp): string[] =>
  text
    .split(separator)
    .map((s) => s.trim())
    .filter(Boolean);

export function machineView(app: App, name: string): View {
  let data: Machines | undefined;
  let jobs: JobRef[] = [];
  let draft: Draft | undefined;
  let saved = false;
  let operation: Operation | undefined;
  let useToken = app.state.has_token;
  let confirming: 'remove' | 'forget' | undefined;
  let chosen: AwakeMode | undefined;
  const project = { name: '', path: '', allow: '' };
  const actions = {
    awake: new Action(app),
    setup: new Action(app),
    project: new Action(app),
    edit: new Action(app),
    remove: new Action(app),
  };
  const path = `/api/machines/${segment(name)}`;

  const load = async () => {
    data = await get<Machines>('/api/machines');
    const machine = data.machines.find((m) => m.alias === name);
    if (machine)
      draft ??= {
        alias: machine.alias,
        description: machine.description,
        tags: machine.tags.join(', '),
      };
  };

  const projects = (m: Machine) =>
    h(
      'section',
      { class: 'card stack' },
      h('h2', {}, t('ui.project.title')),
      m.projects.length === 0
        ? h('p', { class: 'muted' }, t('ui.project.empty'))
        : h(
            'ul',
            { class: 'list' },
            m.projects.map((p) => projectRow(m, p)),
          ),
      errorNotice(actions.project.error),
      form(
        () =>
          void actions.project.run(async () => {
            await post(`${path}/projects`, {
              name: project.name.trim(),
              path: project.path.trim(),
              allow: splitList(project.allow, /\n/),
            });
            project.name = project.path = project.allow = '';
            await load();
          }),
        notice('warn', t('ui.project.trust')),
        field(
          'ui.project.name',
          'project-name',
          input(project.name, (v) => (project.name = v), { required: true }),
          'ui.edit.alias_hint',
        ),
        field(
          'ui.project.path',
          'project-path',
          input(project.path, (v) => (project.path = v), { required: true }),
          'ui.project.path_hint',
        ),
        field(
          'ui.project.allow',
          'project-allow',
          textarea(project.allow, (v) => (project.allow = v), { rows: 3, spellcheck: 'false' }),
          'ui.project.allow_hint',
        ),
        h(
          'div',
          {},
          h(
            'button',
            { type: 'submit', disabled: actions.project.busy || m.status === 'offline' },
            t('ui.project.add'),
          ),
        ),
      ),
    );

  const projectRow = (m: Machine, p: Project) =>
    h(
      'li',
      { class: 'row between', 'data-key': p.name },
      h(
        'div',
        {},
        h('strong', {}, `${m.alias}:${p.name}`),
        h('p', { class: 'mono muted' }, p.path),
        h(
          'p',
          { class: 'small' },
          p.allow?.length ? p.allow.join(', ') : t('ui.project.allow_none'),
        ),
      ),
      button(
        t('ui.project.remove'),
        () =>
          void actions.project.run(async () => {
            await del(`${path}/projects/${segment(p.name)}`);
            await load();
          }),
        {
          class: 'danger',
          'aria-label': t('ui.project.remove_named', { name: p.name }),
          disabled: actions.project.busy,
        },
      ),
    );

  const radio = (checked: boolean, label: string, onchange: () => void, disabled: boolean) =>
    h(
      'label',
      { class: 'check' },
      h('input', { type: 'radio', name: 'login', checked, onchange, disabled }),
      h('span', {}, label),
    );

  const setupStatus = (): Child => {
    if (!operation) return null;
    if (operation.state === 'running')
      return notice('info', t('ui.claude.setting_up', { duration: since(operation.started) }));
    if (operation.error) return notice('error', errorText(operation.error));
    return notice('ok', t('ui.claude.done', { version: operation.result?.version ?? '' }));
  };

  const claude = (m: Machine) => {
    const report = m.report;
    const running = actions.setup.busy || operation?.state === 'running';
    const hasToken = app.state.has_token;
    return h(
      'section',
      { class: 'card stack' },
      h('h2', {}, t('ui.claude.title')),
      h(
        'dl',
        { class: 'facts' },
        h('dt', {}, t('ui.claude.version')),
        h(
          'dd',
          {},
          report ? report.claude_version || t('ui.claude.missing') : t('ui.claude.unknown'),
        ),
        h('dt', {}, t('ui.claude.login')),
        h(
          'dd',
          {},
          report
            ? t(report.logged_in ? 'ui.claude.logged_in' : 'ui.claude.logged_out')
            : t('ui.claude.unknown'),
        ),
      ),
      h(
        'fieldset',
        { class: 'stack-sm' },
        h('legend', {}, t('ui.claude.login')),
        radio(useToken && hasToken, t('ui.claude.use_token'), () => (useToken = true), !hasToken),
        !hasToken &&
          h(
            'p',
            { class: 'small muted' },
            `${t('ui.claude.no_token')} `,
            h('a', { href: '#/settings' }, t('ui.claude.add_token')),
          ),
        radio(!(useToken && hasToken), t('ui.claude.keep_login'), () => (useToken = false), false),
      ),
      !(useToken && hasToken) &&
        h(
          'div',
          { class: 'stack-sm', 'data-key': 'login-command' },
          h('p', { class: 'small muted' }, t('ui.claude.login_command')),
          h('code', { class: 'mono' }, `boxherd setup ${m.alias} --login`),
        ),
      h('p', { class: 'small muted' }, t('ui.claude.setup_hint')),
      errorNotice(actions.setup.error),
      setupStatus(),
      h(
        'div',
        {},
        button(
          t('ui.claude.setup'),
          () =>
            void actions.setup.run(async () => {
              operation = await post<Operation>(`${path}/setup`, {
                use_token: useToken && hasToken,
              });
            }),
          { class: 'primary', disabled: running || m.status === 'offline' },
        ),
      ),
    );
  };

  const edit = (d: Draft) =>
    h(
      'section',
      { class: 'card stack' },
      h('h2', {}, t('ui.edit.title')),
      errorNotice(actions.edit.error),
      form(
        () => {
          saved = false;
          void actions.edit.run(async () => {
            const result = await patch<{ alias: string }>(path, {
              alias: d.alias.trim(),
              description: d.description,
              tags: splitList(d.tags, /[,\s]+/),
            });
            saved = true;
            if (result.alias !== name) app.navigate(`#/machines/${segment(result.alias)}`);
            else await load();
          });
        },
        field(
          'ui.edit.alias',
          'alias',
          input(d.alias, (v) => (d.alias = v), { required: true }),
          'ui.edit.alias_hint',
        ),
        field(
          'ui.edit.description',
          'description',
          input(d.description, (v) => (d.description = v), { spellcheck: 'true' }),
        ),
        field(
          'ui.edit.tags',
          'tags',
          input(d.tags, (v) => (d.tags = v)),
        ),
        h(
          'div',
          { class: 'row' },
          h('button', { type: 'submit', disabled: actions.edit.busy }, t('ui.app.save')),
          saved && h('span', { role: 'status' }, t('ui.app.saved')),
        ),
      ),
    );

  const recentJobs = () => {
    const mine = jobs.filter((j) => j.machine === name).slice(0, 6);
    return h(
      'section',
      { class: 'card stack' },
      h('h2', {}, t('ui.jobs.recent')),
      mine.length === 0
        ? h('p', { class: 'muted' }, t('ui.jobs.empty'))
        : h(
            'ul',
            { class: 'list' },
            mine.map((j) =>
              h(
                'li',
                { class: 'row between', 'data-key': j.name },
                h('a', { href: `#/jobs/${segment(j.name)}` }, j.name),
                jobChip(j.state),
              ),
            ),
          ),
    );
  };

  const leave = (forget: boolean) => {
    confirming = undefined;
    void actions.remove.run(async () => {
      const result = await del<{ pending: boolean }>(forget ? `${path}?forget=1` : path);
      if (result.pending) await load();
      else app.navigate('#/machines');
    });
  };

  const removal = (m: Machine) =>
    h(
      'section',
      { class: 'card stack' },
      h('h2', {}, t('ui.remove.title')),
      h('p', {}, t('ui.remove.body')),
      errorNotice(actions.remove.error),
      h(
        'div',
        { class: 'row' },
        button(t('ui.remove.action', { name }), () => show('remove'), {
          class: 'danger',
          disabled: actions.remove.busy || m.pending_removal,
        }),
        (m.status === 'offline' ||
          m.pending_removal ||
          actions.remove.error?.code === 'cleanup_unverified') &&
          button(t('ui.remove.forget'), () => show('forget'), { disabled: actions.remove.busy }),
      ),
    );

  const show = (what: 'remove' | 'forget' | undefined) => {
    confirming = what;
    app.render();
  };

  const page = (m: Machine, checked: boolean): Child[] => [
    h('div', { class: 'row between' }, h('h1', {}, m.alias), statusChip(m, checked)),
    m.pending_removal && notice('warn', t('ui.detail.pending')),
    h(
      'div',
      { class: 'columns' },
      h(
        'section',
        { class: 'card stack' },
        h('h2', {}, t('ui.detail.system')),
        h(
          'p',
          { class: 'muted' },
          [osName(m.os), m.arch].join(' · '),
          m.description && ` — ${m.description}`,
        ),
        checked && problemText(m),
        measurements(m),
        currentJob(m),
        h('p', { class: 'small muted' }, lastSeen(m)),
        h('p', { class: 'small muted' }, t('ui.detail.ssh_hint', { name: m.alias })),
        h(
          'div',
          { class: 'row' },
          h('label', { for: 'awake' }, t('ui.awake.label')),
          awakeSelect(
            chosen ?? m.report?.awake ?? 'jobs',
            (mode) => {
              chosen = mode;
              void actions.awake.run(async () => {
                try {
                  await put(`${path}/awake`, { mode });
                  await load();
                } finally {
                  chosen = undefined;
                }
              });
            },
            { id: 'awake', disabled: actions.awake.busy || m.status === 'offline' },
          ),
        ),
        errorNotice(actions.awake.error),
        m.report?.awake_error &&
          notice('warn', t('ui.awake.refused', { detail: m.report.awake_error })),
        h('p', { class: 'small muted' }, t('ui.awake.limits')),
      ),
      claude(m),
      projects(m),
      recentJobs(),
      draft && edit(draft),
      removal(m),
    ),
  ];

  return {
    render: () => {
      const machine = data?.machines.find((m) => m.alias === name);
      return [
        h(
          'div',
          { class: 'stack' },
          h('a', { href: '#/machines' }, `← ${t('ui.detail.back')}`),
          !data
            ? spinner()
            : machine
              ? page(machine, data.checked)
              : notice('warn', t('ui.detail.not_found', { name })),
        ),
        confirming === 'remove' &&
          confirmDialog(
            t('ui.remove.confirm', { name }),
            t('ui.remove.action', { name }),
            () => leave(false),
            () => show(undefined),
          ),
        confirming === 'forget' &&
          confirmDialog(
            t('ui.remove.forget_confirm', { name }),
            t('ui.remove.forget_action'),
            () => leave(true),
            () => show(undefined),
          ),
      ];
    },
    poll: async () => {
      await load();
      jobs = (await get<{ jobs: JobRef[] }>('/api/jobs')).jobs;
      if (operation?.state === 'running') {
        operation = await get<Operation>(`/api/operations/${operation.id}`);
        return 1500;
      }
      return data?.checked ? 3000 : 1000;
    },
  };
}
