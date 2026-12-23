import { get, post, segment } from '../lib/api';
import { jobCommands, runCommand } from '../lib/commands';
import { Copier } from '../lib/copy';
import { h } from '../lib/dom';
import { ago } from '../lib/format';
import { errorText, t } from '../lib/i18n';
import { canRunJob } from '../lib/machine';
import { copyName, menuButton, menuRow, type MenuEntry, type RowMenu } from '../lib/menu';
import { inDetail, reveal } from '../lib/reveal';
import { pick, type Route } from '../lib/router';
import type { JobRef, Machine, Machines, Started } from '../lib/types';
import { Action, type App, type View } from '../lib/view';
import {
  button,
  errorNotice,
  field,
  form,
  group,
  iconButton,
  input,
  mark,
  modelSelect,
  notice,
  select,
  spinner,
  textarea,
} from '../lib/widgets';
import { jobView, type JobView } from './job';

/** Everything a job can be sent to: machines, their projects and tags. */
export function targets(machines: Machine[]): [string, string][] {
  const usable = machines.filter((m) => !m.pending_removal);
  const out: [string, string][] = [];
  const tags = new Set<string>();
  for (const m of usable) {
    out.push([m.alias, m.alias]);
    for (const p of m.projects) out.push([`${m.alias}:${p.name}`, `${m.alias}:${p.name}`]);
    for (const tag of [m.os, ...m.tags]) tags.add(tag);
  }
  for (const tag of [...tags].sort())
    out.push([`@${tag}`, t('ui.jobs.target_tag', { tag: `@${tag}` })]);
  return out;
}

export function jobsView(app: App, route: Route): View {
  let jobs: JobRef[] | undefined;
  let machines: Machine[] = [];
  let outcome: Started | undefined;
  let wanted: string | undefined;
  let shown: string | undefined;
  let detail: JobView | undefined;
  // The new-job form was asked for.
  let composing = false;
  // There was no job to show, so the form is shown. It stays when one appears,
  // rather than replacing what is being typed.
  let blank = false;
  const draft = { target: '', prompt: '', name: '', model: '', worktree: false };
  const start = new Action(app);
  const refresh = new Action(app);
  const copier = new Copier(app);

  /** Opens the detail of the job that is selected now. */
  const sync = () => {
    if (jobs?.length === 0 && wanted === undefined) blank = true;
    const next = pick(jobs?.map((j) => j.name) ?? [], wanted, shown);
    if (next === shown) return;
    detail?.dispose?.();
    shown = next;
    detail = next === undefined ? undefined : jobView(app, next);
  };

  const apply = (to: Route) => {
    wanted = to.page === 'job' ? to.name : undefined;
    composing = to.page === 'jobs' && to.to !== undefined;
    if (to.page === 'jobs' && to.to !== undefined) draft.target = to.to;
    blank = false;
    if (wanted === undefined) {
      detail?.dispose?.();
      detail = shown = undefined;
    }
    sync();
  };

  const open = () => {
    composing = true;
    app.render();
  };

  /** Back to the conversation, also when the address does not change. */
  const close = () => {
    composing = blank = false;
    app.render();
  };

  const formShown = () => composing || blank;

  const submit = () =>
    void start.run(async () => {
      outcome = undefined;
      const result = await post<Started>('/api/jobs', {
        ...draft,
        name: draft.name.trim(),
      });
      draft.prompt = draft.name = '';
      composing = false;
      const only = result.started[0];
      if (result.started.length === 1 && result.failed.length === 0 && only)
        app.navigate(`#/jobs/${segment(only)}`);
      else {
        // Stay on the form: it says what started and what did not.
        composing = true;
        outcome = result;
      }
    });

  const newJob = () =>
    h(
      'section',
      { class: 'stack detail', 'data-key': 'new' },
      h('a', { class: 'back', href: '#/jobs', onclick: close }, `← ${t('ui.job.back')}`),
      h('header', { class: 'head' }, h('h1', {}, t('ui.jobs.new'))),
      machines.length === 0
        ? h(
            'p',
            { class: 'muted' },
            `${t('ui.jobs.no_machines')} `,
            h('a', { href: '#/machines' }, t('ui.nav.machines')),
          )
        : form(
            submit,
            field(
              'ui.jobs.target',
              'target',
              select(
                draft.target,
                [['', t('ui.jobs.target_choose')], ...targets(machines)],
                (v) => {
                  draft.target = v;
                  app.render();
                },
                { required: true },
              ),
            ),
            field(
              'ui.jobs.prompt',
              'prompt',
              // The command below says what the form does.
              textarea(
                draft.prompt,
                (v) => {
                  draft.prompt = v;
                  app.render();
                },
                { required: true, rows: 5 },
              ),
            ),
            field(
              'ui.model.label',
              'model',
              modelSelect(draft.model, 'ui.model.default', (v) => {
                draft.model = v;
                app.render();
              }),
            ),
            field(
              'ui.jobs.name',
              'job-name',
              input(draft.name, (v) => {
                draft.name = v;
                app.render();
              }),
              'ui.edit.alias_hint',
            ),
            draft.target.includes(':') &&
              h(
                'label',
                { class: 'check', 'data-key': 'worktree' },
                h('input', {
                  type: 'checkbox',
                  checked: draft.worktree,
                  onchange: (e: Event) => {
                    draft.worktree = (e.target as HTMLInputElement).checked;
                    app.render();
                  },
                }),
                h('span', {}, t('ui.jobs.worktree')),
              ),
            notice('warn', t('ui.warn.run_as_remote')),
            errorNotice(start.error),
            h(
              'div',
              { 'data-key': 'submit' },
              h(
                'button',
                { type: 'submit', class: 'primary', disabled: start.busy },
                t(start.busy ? 'ui.jobs.starting' : 'ui.jobs.start'),
              ),
            ),
          ),
      machines.length > 0 &&
        group('cli', { title: t('ui.cli.title') }, copier.row('run', runCommand(draft))),
      outcome &&
        notice(
          outcome.failed.length ? 'warn' : 'ok',
          h('p', {}, t('ui.jobs.started', { names: outcome.started.join(', ') || '—' })),
          outcome.failed.map((f) =>
            h(
              'p',
              { 'data-key': f.machine },
              t('ui.jobs.failed_on', { machine: f.machine, reason: errorText(f.error) }),
            ),
          ),
        ),
    );

  /** Opens the job, then does there what its own screen would. */
  const onDetail = (name: string, then?: (opened: JobView) => void) => {
    app.navigate(`#/jobs/${segment(name)}`);
    apply({ page: 'job', name });
    if (detail) then?.(detail);
    app.render();
  };

  const entries = (j: JobRef): MenuEntry[] => {
    const running = j.state === 'running';
    const machine = machines.find((m) => m.alias === j.machine);
    // A reply has to reach the machine; the conversation's own button knows too.
    const unreachable = !machine || machine.status === 'offline' || machine.pending_removal;
    return [
      { label: t('ui.menu.open'), run: () => onDetail(j.name) },
      {
        label: t('ui.job.reply'),
        disabled: running || unreachable,
        run: () => {
          reveal(inDetail(j.name, '#reply'));
          onDetail(j.name);
        },
      },
      {
        label: t('ui.job.stop'),
        danger: true,
        disabled: !running,
        run: () => onDetail(j.name, (d) => d.askStop()),
      },
      {
        label: t('ui.menu.new_job_here'),
        disabled: !machine || !canRunJob(machine),
        run: () => {
          draft.target = j.machine;
          reveal('#prompt');
          open();
        },
      },
      {
        label: t('ui.menu.copy_command'),
        // The next thing to do with it: wait for it, or answer it.
        run: () => void copier.copy(jobCommands(j.name, j.state)[0] ?? ''),
      },
      { label: t('ui.menu.copy_name'), run: () => copyName(j.name) },
    ];
  };

  const rowMenu = (j: JobRef): RowMenu => ({
    key: `job:${j.name}`,
    name: j.name,
    // The newest state of the job, not the one the row was drawn with.
    entries: () => entries(jobs?.find((now) => now.name === j.name) ?? j),
    changed: () => app.render(),
  });

  const row = (j: JobRef) => {
    const menu = rowMenu(j);
    return h(
      'li',
      { 'data-key': j.name, ...menuRow(menu) },
      h(
        'a',
        {
          class: 'item',
          href: `#/jobs/${segment(j.name)}`,
          'aria-current': !formShown() && j.name === shown ? 'true' : false,
          onclick: close,
        },
        mark(j.state, t(`ui.state.${j.state}`)),
        h('strong', {}, j.name),
        h('span', { class: 'figure' }, ago(j.updated)),
        h('span', { class: 'note' }, j.prompt),
        h('span', { class: 'note' }, j.project ? `${j.machine}:${j.project}` : j.machine),
      ),
      menuButton(menu),
    );
  };

  const list = (all: JobRef[]) =>
    all.length === 0
      ? h(
          'div',
          { class: 'empty stack', 'data-key': 'empty' },
          h('p', { class: 'muted' }, t('ui.jobs.empty')),
          machines.length > 0 && button(t('ui.jobs.new'), open, { class: 'primary' }),
        )
      : h('ul', { class: 'items', 'data-key': 'items' }, all.map(row));

  apply(route);

  return {
    render: () => [
      h(
        'div',
        { class: wanted !== undefined || composing ? 'panes open' : 'panes' },
        h(
          'section',
          { class: 'pane-list', 'aria-label': t('ui.jobs.list') },
          h(
            'header',
            { class: 'head' },
            h('h1', { class: 'grow' }, t('ui.jobs.title')),
            iconButton(
              'refresh',
              t('ui.machines.refresh'),
              () =>
                void refresh.run(async () => {
                  await post('/api/machines/refresh');
                }),
            ),
            machines.length > 0 &&
              button(`+ ${t('ui.jobs.new_short')}`, open, {
                class: 'primary',
                'aria-label': t('ui.jobs.new'),
              }),
          ),
          jobs ? list(jobs) : spinner(),
        ),
        h(
          'div',
          {
            class: formShown() ? 'pane-detail' : 'pane-detail chat',
            'data-key': formShown() ? 'new' : `detail ${shown ?? ''}`,
            'data-follow': !formShown() && `job ${shown ?? ''}`,
          },
          jobs && formShown() ? newJob() : detail?.render(),
        ),
      ),
    ],
    poll: async () => {
      machines = (await get<Machines>('/api/machines')).machines;
      jobs = (await get<{ jobs: JobRef[] }>('/api/jobs')).jobs;
      app.tally({
        machines: machines.length,
        running: jobs.filter((j) => j.state === 'running').length,
      });
      sync();
      if (formShown()) return 3000;
      return Math.min(3000, (await detail?.poll?.()) ?? 3000);
    },
    select: apply,
    dispose: () => detail?.dispose?.(),
  };
}
