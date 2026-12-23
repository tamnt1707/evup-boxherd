import { get, post, segment } from '../lib/api';
import { h } from '../lib/dom';
import { ago } from '../lib/format';
import { errorText, t } from '../lib/i18n';
import type { JobRef, Machine, Machines, Started } from '../lib/types';
import { Action, type App, type View } from '../lib/view';
import {
  button,
  errorNotice,
  field,
  form,
  input,
  jobChip,
  notice,
  select,
  spinner,
  textarea,
} from '../lib/widgets';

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

export function jobsView(app: App): View {
  let jobs: JobRef[] | undefined;
  let machines: Machine[] = [];
  let outcome: Started | undefined;
  const draft = { target: '', prompt: '', name: '', worktree: false };
  const start = new Action(app);

  const submit = () =>
    void start.run(async () => {
      outcome = undefined;
      const result = await post<Started>('/api/jobs', {
        ...draft,
        name: draft.name.trim(),
      });
      draft.prompt = draft.name = '';
      const only = result.started[0];
      if (result.started.length === 1 && result.failed.length === 0 && only)
        app.navigate(`#/jobs/${segment(only)}`);
      else outcome = result;
    });

  const newJob = () =>
    h(
      'section',
      { class: 'card stack' },
      h('h2', {}, t('ui.jobs.new')),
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
              textarea(draft.prompt, (v) => (draft.prompt = v), { required: true, rows: 5 }),
            ),
            field(
              'ui.jobs.name',
              'job-name',
              input(draft.name, (v) => (draft.name = v)),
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

  const list = (all: JobRef[]) =>
    h(
      'section',
      { class: 'card stack' },
      h('h2', {}, t('ui.jobs.list')),
      all.length === 0
        ? h('p', { class: 'muted' }, t('ui.jobs.empty'))
        : h(
            'ul',
            { class: 'list' },
            all.map((j) =>
              h(
                'li',
                { class: 'stack-xs', 'data-key': j.name },
                h(
                  'div',
                  { class: 'row between' },
                  h('a', { href: `#/jobs/${segment(j.name)}` }, h('strong', {}, j.name)),
                  jobChip(j.state),
                ),
                h('p', { class: 'clamp' }, j.prompt),
                h(
                  'p',
                  { class: 'small muted' },
                  `${j.project ? `${j.machine}:${j.project}` : j.machine} · `,
                  t('ui.jobs.updated', { when: ago(j.updated) }),
                ),
              ),
            ),
          ),
    );

  return {
    render: () => [
      h(
        'div',
        { class: 'stack' },
        h(
          'div',
          { class: 'row between' },
          h('h1', {}, t('ui.jobs.title')),
          button(t('ui.machines.refresh'), () => void post('/api/machines/refresh')),
        ),
        jobs ? h('div', { class: 'columns' }, newJob(), list(jobs)) : spinner(),
      ),
    ],
    poll: async () => {
      machines = (await get<Machines>('/api/machines')).machines;
      jobs = (await get<{ jobs: JobRef[] }>('/api/jobs')).jobs;
      return 3000;
    },
  };
}
