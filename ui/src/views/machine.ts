import { del, get, patch, post, put, segment } from '../lib/api';
import { h, type Child } from '../lib/dom';
import { Copier } from '../lib/copy';
import { forgetPress } from '../lib/feedback';
import { since } from '../lib/format';
import { errorText, t } from '../lib/i18n';
import {
  busy,
  canRunJob,
  currentJob,
  hardware,
  measurements,
  problemText,
  signedIn,
} from '../lib/machine';
import type { AwakeMode, JobRef, Machine, Machines, Operation, Project } from '../lib/types';
import { Action, type App, type View } from '../lib/view';
import {
  awakeGroup,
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

/** The detail of a machine, with what the menu of its row can ask of it. */
export interface MachineView extends View {
  /** Sets up Claude Code, unless that could only fail for want of a login. */
  setUp(machine: Machine): void;
  setAwake(mode: AwakeMode): void;
  /** Asks before the machine is removed or forgotten. */
  ask(what: 'remove' | 'forget'): void;
  /** Asks before the login named is removed from the machine. */
  askLogout(login: Login): void;
}

type Login = 'token' | 'own' | '';

export function machineView(app: App, name: string): MachineView {
  let data: Machines | undefined;
  let jobs: JobRef[] = [];
  let draft: Draft | undefined;
  let saved = false;
  let operation: Operation | undefined;
  let useToken = app.state.has_token;
  let confirming: 'remove' | 'forget' | 'logout' | undefined;
  let chosen: AwakeMode | undefined;
  const project = { name: '', path: '', allow: '' };
  /**
   * The login the logout question is about: the question and the request name
   * the same one, whatever a poll brings meanwhile.
   */
  let asked: Login = '';
  /** What opening a terminal to sign in came to. */
  let terminal: { opened: boolean; command: string } | undefined;
  const copier = new Copier(app);
  const actions = {
    awake: new Action(app),
    setup: new Action(app),
    project: new Action(app),
    edit: new Action(app),
    remove: new Action(app),
    logout: new Action(app),
    signIn: new Action(app),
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
      { class: 'section', 'data-key': 'projects' },
      h('h2', {}, t('ui.project.title')),
      h(
        'div',
        { class: 'box' },
        m.projects.length === 0
          ? h('p', { class: 'pad muted' }, t('ui.project.empty'))
          : h(
              'ul',
              { class: 'lines' },
              m.projects.map((p) => projectRow(m, p)),
            ),
        h('details', { class: 'pad' }, h('summary', {}, t('ui.project.add')), addProject(m)),
      ),
    );

  const addProject = (m: Machine) =>
    h(
      'div',
      { class: 'stack' },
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
      { class: 'line', 'data-key': p.name },
      h(
        'div',
        { class: 'grow' },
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

  const settingUp = () => actions.setup.busy || operation?.state === 'running';

  const setUp = () => {
    // The work goes on after the request: the button follows it, not this.
    forgetPress();
    void actions.setup.run(async () => {
      operation = await post<Operation>(`${path}/setup`, {
        use_token: useToken && app.state.has_token,
      });
    });
  };

  /** With the machine's own login chosen and none there, setup cannot work. */
  const needsSignIn = (m: Machine) =>
    !(useToken && app.state.has_token) && m.report !== undefined && !m.report.logged_in;

  const signInThere = () =>
    void actions.signIn.run(async () => {
      terminal = undefined;
      copier.reset();
      operation = undefined;
      terminal = await post<{ opened: boolean; command: string }>(`${path}/login/terminal`);
    });

  /** The sign-in of the machine's own account, which needs a person. */
  const inTerminal = (m: Machine): Child[] => [
    h(
      'p',
      { class: 'small muted', role: 'status', 'data-key': 'steps' },
      t(
        !terminal
          ? 'ui.claude.sign_in_steps'
          : terminal.opened
            ? 'ui.claude.sign_in_opened'
            : 'ui.claude.sign_in_manual',
      ),
    ),
    errorNotice(actions.signIn.error),
    h(
      'div',
      { 'data-key': 'sign-in' },
      button(t('ui.claude.sign_in'), signInThere, {
        class: 'primary',
        disabled: actions.signIn.busy || m.status === 'offline' || m.pending_removal,
      }),
    ),
    h(
      'div',
      { class: 'box', 'data-key': 'login-command' },
      copier.row('command', terminal?.command ?? `boxherd setup ${m.alias} --login`),
    ),
  ];

  /** How to sign in and the button that does it. */
  const signIn = (m: Machine): Child[] => {
    const hasToken = app.state.has_token;
    return [
      h(
        'fieldset',
        { class: 'stack-sm' },
        h('legend', {}, t('ui.claude.method')),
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
      needsSignIn(m)
        ? inTerminal(m)
        : [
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
              { 'data-key': 'setup' },
              button(t('ui.claude.setup'), setUp, {
                class: 'primary',
                'data-state': settingUp() && 'busy',
                disabled: settingUp() || m.status === 'offline',
              }),
            ),
          ],
    ];
  };

  const signOut = (m: Machine): Child[] => [
    busy(m) && h('p', { class: 'small muted' }, t('ui.claude.logout_busy')),
    errorNotice(actions.logout.error),
    operation?.state !== 'error' && setupStatus(),
    h(
      'div',
      { 'data-key': 'logout' },
      button(t('ui.claude.logout'), () => askLogout(m.report?.login ?? ''), {
        class: 'danger',
        disabled: actions.logout.busy || m.status === 'offline' || m.pending_removal || busy(m),
      }),
    ),
  ];

  const loginName = (m: Machine): string => {
    const report = m.report;
    if (!report) return t('ui.claude.unknown');
    if (!report.logged_in) return t('ui.claude.logged_out');
    return t(report.login ? `ui.claude.login_${report.login}` : 'ui.claude.logged_in');
  };

  const claude = (m: Machine) => {
    const report = m.report;
    const line = (label: string, value: string) =>
      h('div', { class: 'line' }, h('span', {}, label), h('span', { class: 'muted' }, value));
    return h(
      'section',
      { class: 'section', 'data-key': 'claude' },
      h('h2', {}, t('ui.claude.title')),
      h(
        'div',
        { class: 'box' },
        line(
          t('ui.claude.version'),
          report ? report.claude_version || t('ui.claude.missing') : t('ui.claude.unknown'),
        ),
        line(t('ui.claude.login'), loginName(m)),
        h('div', { class: 'pad stack-sm' }, signedIn(m) ? signOut(m) : signIn(m)),
      ),
    );
  };

  const askLogout = (login: Login) => {
    asked = login;
    show('logout');
  };

  const logOut = () => {
    confirming = undefined;
    void actions.logout.run(async () => {
      await post(`${path}/logout`, { login: asked });
      await load();
    });
  };

  const edit = (d: Draft) =>
    h(
      'section',
      { class: 'section', 'data-key': 'edit' },
      h('h2', {}, t('ui.edit.title')),
      h(
        'div',
        { class: 'box pad stack' },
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
      ),
    );

  const recentJobs = () => {
    const mine = jobs.filter((j) => j.machine === name).slice(0, 6);
    return h(
      'section',
      { class: 'section', 'data-key': 'recent' },
      h('h2', {}, t('ui.jobs.recent')),
      h(
        'div',
        { class: 'box' },
        mine.length === 0
          ? h('p', { class: 'pad muted' }, t('ui.jobs.empty'))
          : h(
              'ul',
              { class: 'lines' },
              mine.map((j) =>
                h(
                  'li',
                  { class: 'line', 'data-key': j.name },
                  h('a', { href: `#/jobs/${segment(j.name)}` }, j.name),
                  jobChip(j.state),
                ),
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
      { class: 'section', 'data-key': 'remove' },
      h('h2', {}, t('ui.remove.title')),
      h('p', { class: 'muted' }, t('ui.remove.body')),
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

  const show = (what: 'remove' | 'forget' | 'logout' | undefined) => {
    confirming = what;
    app.render();
  };

  const setAwake = (mode: AwakeMode) => {
    chosen = mode;
    void actions.awake.run(async () => {
      try {
        await put(`${path}/awake`, { mode });
        await load();
      } finally {
        chosen = undefined;
      }
    });
  };

  const machineSettings = (m: Machine) =>
    h(
      'section',
      { class: 'section', 'data-key': 'settings' },
      h('h2', {}, t('ui.settings.title')),
      h(
        'div',
        { class: 'box' },
        h(
          'div',
          { class: 'line' },
          h('span', {}, t('ui.awake.label')),
          awakeGroup(
            chosen ?? m.report?.awake ?? 'jobs',
            setAwake,
            actions.awake.busy || m.status === 'offline',
          ),
        ),
        h(
          'div',
          { class: 'line' },
          h('span', {}, t('ui.detail.terminal')),
          h('code', { class: 'mono' }, `ssh ${m.alias}`),
        ),
        h(
          'div',
          { class: 'pad stack-sm' },
          errorNotice(actions.awake.error),
          m.report?.awake_error &&
            notice('warn', t('ui.awake.refused', { detail: m.report.awake_error })),
          h('p', { class: 'small muted' }, t('ui.awake.limits')),
        ),
      ),
    );

  /** The one thing to do next with this machine. */
  const headAction = (m: Machine) => {
    // Setting up has its own button, beside the choice of login it goes with.
    if (!canRunJob(m)) return button(t('ui.machine.run_job'), () => undefined, { disabled: true });
    return h(
      'a',
      { class: 'button', href: `#/jobs?to=${segment(m.alias)}` },
      t('ui.machine.run_job'),
    );
  };

  const page = (m: Machine, checked: boolean): Child[] => [
    h(
      'header',
      { class: 'head' },
      h(
        'div',
        { class: 'grow' },
        h('h1', {}, m.alias),
        h('p', { class: 'muted small' }, `${hardware(m)} · `, statusChip(m, checked)),
        (m.description || m.tags.length > 0) &&
          h(
            'p',
            { class: 'muted small' },
            [m.description, ...m.tags.map((tag) => `@${tag}`)].filter(Boolean).join(' · '),
          ),
      ),
      headAction(m),
    ),
    m.pending_removal && notice('warn', t('ui.detail.pending')),
    checked && problemText(m),
    measurements(m),
    currentJob(m),
    claude(m),
    projects(m),
    machineSettings(m),
    recentJobs(),
    draft && edit(draft),
    removal(m),
  ];

  return {
    setUp: (machine) => {
      if (!settingUp() && !needsSignIn(machine)) setUp();
    },
    setAwake,
    ask: show,
    askLogout,
    render: () => {
      const machine = data?.machines.find((m) => m.alias === name);
      return [
        h(
          'div',
          { class: 'stack detail' },
          h('a', { class: 'back', href: '#/machines' }, `← ${t('ui.detail.back')}`),
          !data
            ? spinner()
            : machine
              ? page(machine, data.checked)
              : notice('warn', t('ui.detail.not_found', { name })),
        ),
        confirming === 'remove' &&
          confirmDialog(
            t('ui.remove.confirm', { name }),
            t('ui.remove.body'),
            t('ui.remove.action', { name }),
            () => leave(false),
            () => show(undefined),
          ),
        confirming === 'logout' &&
          confirmDialog(
            t('ui.claude.logout_confirm', { name }),
            // Not knowing the login, warn of the wider effect.
            t(asked === 'token' ? 'ui.claude.logout_token' : 'ui.claude.logout_own'),
            t('ui.claude.logout'),
            logOut,
            () => show(undefined),
          ),
        confirming === 'forget' &&
          confirmDialog(
            t('ui.remove.forget_confirm', { name }),
            t('ui.remove.forget_body'),
            t('ui.remove.forget_action'),
            () => leave(true),
            () => show(undefined),
          ),
      ];
    },
    poll: async () => {
      await load();
      jobs = (await get<{ jobs: JobRef[] }>('/api/jobs')).jobs;
      app.tally({ running: jobs.filter((j) => j.state === 'running').length });
      if (operation?.state === 'running') {
        operation = await get<Operation>(`/api/operations/${operation.id}`);
        return 1500;
      }
      return data?.checked ? 3000 : 1000;
    },
  };
}
