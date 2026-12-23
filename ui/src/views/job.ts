import { get, post, segment, toApiError } from '../lib/api';
import { steps } from '../lib/activity';
import { h, type Child } from '../lib/dom';
import { agentNote, jobCommands } from '../lib/commands';
import { Copier } from '../lib/copy';
import { toEnd } from '../lib/follow';
import { since } from '../lib/format';
import { errorText, t } from '../lib/i18n';
import type { Events, Job, JobState, Turn } from '../lib/types';
import { Action, type App, type View } from '../lib/view';
import {
  button,
  confirmDialog,
  errorNotice,
  field,
  form,
  jobChip,
  modelSelect,
  notice,
  spinner,
  textarea,
} from '../lib/widgets';

/** A conversation, with what the menu of its row can ask of it. */
export interface JobView extends View {
  /** Asks before the job is stopped. */
  askStop(): void;
}

export function jobView(app: App, name: string): JobView {
  let data: Job | undefined;
  let loadError: Action['error'];
  const log = { turn: 0, offset: 0, lines: [] as unknown[] };
  const reply = new Action(app);
  const stop = new Action(app);
  const copier = new Copier(app);
  let prompt = '';
  let model = '';
  let confirming = false;
  const path = `/api/jobs/${segment(name)}`;

  const load = async () => {
    data = await get<Job>(path);
    const last = data.job?.turns?.at(-1);
    if (!last) return;
    if (log.turn !== last.n) Object.assign(log, { turn: last.n, offset: 0, lines: [] });
    // The log is only needed to show what a running turn is doing.
    if (last.state === 'running' && !data.error) {
      const from = log.offset;
      const events = await get<Events>(`${path}/events?turn=${last.n}&offset=${from}`);
      // A button and the poll can load at once; only one may add the lines.
      if (log.turn === last.n && log.offset === from) {
        log.offset = events.offset;
        log.lines.push(...events.lines);
      }
    }
  };

  const confirm = (asking: boolean) => {
    confirming = asking;
    app.render();
  };

  const halt = () =>
    void stop.run(async () => {
      await post(`${path}/stop`);
      await load();
    });

  const activity = () => {
    const found = steps(log.lines).slice(-40);
    return (
      found.length > 0 &&
      h(
        'details',
        { open: true },
        h('summary', {}, t('ui.job.activity')),
        h(
          'ul',
          { class: 'list-plain activity', 'data-follow': `activity ${name}` },
          found.map((s) =>
            h(
              'li',
              { class: 'small' },
              s.kind === 'text'
                ? s.text
                : [
                    t('ui.job.used_tool', { tool: s.tool }),
                    s.detail && h('code', {}, ` ${s.detail}`),
                  ],
            ),
          ),
        ),
      )
    );
  };

  const answer = (turn: Turn): Child[] => {
    switch (turn.state) {
      case 'running':
        return [
          h('p', { role: 'status' }, t('ui.job.working', { duration: since(turn.started) })),
          activity(),
        ];
      case 'lost':
        return [notice('error', t('ui.job.lost_hint'))];
      case 'failed':
        return [
          notice(
            'error',
            turn.signed_out
              ? errorText({ code: 'login_required', args: { machine: data?.ref.machine ?? '' } })
              : (turn.error ?? t('ui.job.no_answer')),
          ),
        ];
      case 'stopped':
        return [
          h('p', { class: 'muted' }, t('ui.job.stopped_hint')),
          turn.result && h('p', { class: 'body' }, turn.result),
        ];
      default:
        return [h('p', { class: 'body' }, turn.result ?? t('ui.job.no_answer'))];
    }
  };

  const turnBlock = (turn: Turn) =>
    h(
      'li',
      { class: 'stack-sm', 'data-key': String(turn.n) },
      h(
        'div',
        { class: 'turn you' },
        h('h3', {}, t('ui.job.you')),
        h('p', { class: 'body' }, turn.prompt),
      ),
      h(
        'div',
        { class: 'turn stack-sm' },
        h(
          'div',
          { class: 'row between' },
          h(
            'h3',
            {},
            t('ui.job.claude'),
            turn.model && h('span', { class: 'small muted' }, ` · ${turn.model}`),
          ),
          jobChip(turn.state),
        ),
        answer(turn),
        turn.denials?.length
          ? notice(
              'warn',
              h('strong', {}, t('ui.job.denied')),
              h(
                'ul',
                {},
                turn.denials.map((d) => h('li', {}, h('code', {}, d))),
              ),
              h('p', { class: 'small' }, t('ui.job.denied_hint')),
            )
          : null,
      ),
    );

  /** The same from a terminal. */
  const commandLine = (job: Job, state: JobState) =>
    h(
      'section',
      { class: 'box', 'data-key': 'cli' },
      h(
        'details',
        {
          // It is the last thing above the reply box, which would cover it.
          ontoggle: (e: Event) => {
            const details = e.target as HTMLDetailsElement;
            if (details.open) toEnd(details);
          },
        },
        h('summary', { class: 'pad' }, t('ui.cli.title')),
        jobCommands(job.ref.name, state).map((command) => copier.row(command, command)),
      ),
    );

  const conversation = (job: Job): Child[] => {
    const state = job.job?.state ?? job.ref.state;
    const running = state === 'running';
    return [
      h(
        'header',
        { class: 'head' },
        h(
          'div',
          { class: 'grow' },
          h('h1', {}, job.ref.name),
          h(
            'p',
            { class: 'muted small' },
            t('ui.job.on', { machine: job.ref.machine }),
            job.job?.dir && h('span', { class: 'mono' }, ` · ${job.job.dir}`),
          ),
        ),
        h(
          'div',
          { class: 'row end' },
          jobChip(state),
          // In sight, not inside "Command line": it is how an agent takes over.
          copier.button(agentNote(job.ref.name, job.ref.machine, state), 'ui.cli.agent'),
        ),
      ),
      job.error && notice('warn', t('ui.job.stale', { reason: errorText(job.error) })),
      job.job
        ? h('ol', { class: 'list-plain stack' }, (job.job.turns ?? []).map(turnBlock))
        : h('p', {}, job.ref.prompt),
      errorNotice(stop.error),
      running &&
        h(
          'div',
          { 'data-key': 'stop' },
          button(t(stop.busy ? 'ui.job.stopping' : 'ui.job.stop'), halt, {
            class: 'danger',
            disabled: stop.busy,
          }),
        ),
      commandLine(job, state),
      // Stays at the bottom of the pane while the conversation scrolls.
      h(
        'section',
        { class: 'composer', 'data-key': 'reply' },
        h(
          'div',
          { class: 'box pad' },
          form(
            () =>
              void reply.run(async () => {
                await post(`${path}/reply`, { prompt, model });
                prompt = model = '';
                await load();
              }),
            field(
              'ui.job.reply_label',
              'reply',
              textarea(prompt, (v) => (prompt = v), { required: true, rows: 2 }),
            ),
            running && h('p', { class: 'small muted' }, t('ui.job.reply_wait')),
            errorNotice(reply.error),
            h(
              'div',
              { class: 'row between', 'data-key': 'send' },
              modelSelect(model, 'ui.model.keep', (v) => (model = v), {
                id: 'reply-model',
                'aria-label': t('ui.model.label'),
              }),
              h(
                'button',
                {
                  type: 'submit',
                  class: 'primary',
                  disabled: running || reply.busy || !job.job,
                },
                t(reply.busy ? 'ui.job.sending' : 'ui.job.reply'),
              ),
            ),
          ),
        ),
      ),
    ];
  };

  return {
    askStop: () => confirm(true),
    render: () => [
      h(
        'div',
        { class: 'stack detail' },
        h('a', { class: 'back', href: '#/jobs' }, `← ${t('ui.job.back')}`),
        errorNotice(loadError),
        data ? conversation(data) : loadError ? null : spinner(),
      ),
      confirming &&
        confirmDialog(
          t('ui.job.stop_confirm', { name }),
          t('ui.job.stop_body'),
          t('ui.job.stop'),
          () => {
            confirm(false);
            halt();
          },
          () => confirm(false),
        ),
    ],
    poll: async () => {
      try {
        await load();
        loadError = undefined;
      } catch (error) {
        loadError = toApiError(error);
        app.fail(loadError);
      }
      return data?.job?.state === 'running' ? 2000 : 8000;
    },
  };
}
