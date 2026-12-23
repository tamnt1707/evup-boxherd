import { h, type Child } from './dom';
import { ago, bytes, duration, number, since } from './format';
import { errorText, t } from './i18n';
import type { Machine, Machines } from './types';
import { machineLook, meters, PROBLEMS, sparkline } from './widgets';

export interface Totals {
  total: number;
  online: number;
  working: number;
  attention: number;
  offline: number;
  memory: number;
}

const GIB = 1024 ** 3;

export function memoryBytes(machine: Machine): number {
  const report = machine.report;
  return report?.metrics?.mem_total_bytes ?? (report?.memory_gb ?? 0) * GIB;
}

export function totals({ machines, checked }: Machines): Totals {
  const sum: Totals = {
    total: machines.length,
    online: 0,
    working: 0,
    attention: 0,
    offline: 0,
    memory: 0,
  };
  for (const machine of machines) {
    sum.memory += memoryBytes(machine);
    if (!checked || machine.status === '') continue;
    if (machine.status === 'offline') sum.offline++;
    else sum.online++;
    if (machine.status === 'working') sum.working++;
    if (machine.status === 'attention') sum.attention++;
  }
  return sum;
}

export const osName = (os: string): string => ({ darwin: 'macOS', linux: 'Linux' })[os] ?? os;

/** "3 online · 1 needs attention" */
export function summary(machines: Machines): string {
  if (machines.machines.length === 0) return '';
  if (!machines.checked) return t('ui.machines.checking');
  const { online, attention } = totals(machines);
  const parts = [t('ui.summary.online', { count: online })];
  if (attention > 0)
    parts.push(
      t(attention === 1 ? 'ui.summary.attention_one' : 'ui.summary.attention_many', {
        count: attention,
      }),
    );
  return parts.join(' · ');
}

/** Whether setting up Claude Code is what a machine needs. */
export const needsSetup = (machine: Machine): boolean =>
  machine.status === 'attention' && (machine.problem ?? '') in PROBLEMS;

/** Whether a job can be run there now. */
export const canRunJob = (machine: Machine): boolean =>
  !needsSetup(machine) && machine.status !== 'offline' && !machine.pending_removal;

/** Claude Code is installed, current and signed in: there is nothing to set up. */
export const signedIn = ({ report }: Machine): boolean =>
  report !== undefined && report.logged_in && !report.problem && report.claude_version !== '';

/** Whether a job runs there, which keeps it from being logged out. */
export const busy = (machine: Machine): boolean => (machine.report?.running?.length ?? 0) > 0;

/** The one figure a list row shows, chosen by the status. */
export function rowFigure(machine: Machine, checked: boolean): string {
  const look = machineLook(machine, checked);
  switch (look) {
    case 'checking':
      return '';
    case 'removing':
      return t('ui.status.removing');
    case 'offline':
      return machine.last_seen ? ago(machine.last_seen) : t('ui.machine.never_seen');
    case 'attention':
      return t(PROBLEMS[machine.problem ?? ''] ?? 'ui.status.attention');
    default: {
      const cpu = machine.report?.metrics?.cpu_percent;
      return cpu === undefined ? t(`ui.status.${look}`) : `${t('ui.metric.cpu')} ${number(cpu)}%`;
    }
  }
}

const running = (machine: Machine) =>
  machine.status === 'offline' ? [] : (machine.report?.running ?? []);

export const system = (machine: Machine): string => [osName(machine.os), machine.arch].join(' · ');

/** "Linux · amd64 · 64 GB" */
export function hardware(machine: Machine): string {
  const memory = memoryBytes(machine);
  return memory > 0 ? `${system(machine)} · ${bytes(memory)}` : system(machine);
}

/** The second line of a list row: what runs there, else what the machine is. */
export function rowNote(machine: Machine, now = Date.now()): string {
  const [job] = running(machine);
  if (job)
    return `${job.name} · ${t('ui.machine.running_for', { duration: since(job.started, now) })}`;
  return machine.description || system(machine);
}

/** Why a machine needs attention. Never guesses why. */
export function problemText(machine: Machine): Child {
  if (machine.status !== 'attention' || !machine.problem) return null;
  return h(
    'p',
    { class: 'small' },
    errorText({ code: machine.problem, args: { name: machine.alias, machine: machine.alias } }),
  );
}

export function lastSeen(machine: Machine): string {
  if (!machine.last_seen) return t('ui.machine.never_seen');
  if (machine.status !== 'offline') return t('ui.machine.seen_now');
  return t('ui.machine.last_seen', { when: ago(machine.last_seen) });
}

/** Live numbers, or why there are none. */
export function measurements(machine: Machine): Child {
  const seen = h('p', { class: 'small muted' }, lastSeen(machine));
  if (machine.status === 'offline')
    return h(
      'div',
      { class: 'box pad', 'data-key': 'unreachable' },
      h('p', {}, t('ui.machine.offline_note')),
      seen,
      h('p', { class: 'small muted' }, t('ui.metric.last_known')),
    );
  const metrics = machine.report?.metrics;
  if (!metrics)
    return h(
      'div',
      { class: 'box pad', 'data-key': 'unmeasured' },
      h('p', { class: 'muted' }, t('ui.metric.unavailable')),
      seen,
    );
  const spark = sparkline(machine.history.map((s) => s.cpu_percent));
  return h(
    'div',
    { class: 'box', 'data-key': 'measured' },
    meters(metrics),
    h(
      'div',
      { class: 'pad' },
      h(
        'div',
        { class: 'row between small' },
        h(
          'span',
          {},
          h('span', { class: 'muted' }, `${t('ui.metric.latency')}: `),
          machine.latency_ms === undefined
            ? '—'
            : t('ui.metric.ms', { value: number(machine.latency_ms) }),
        ),
        spark &&
          h(
            'span',
            { class: 'row' },
            h('span', { class: 'muted' }, t('ui.metric.history_short')),
            spark,
          ),
      ),
      h(
        'p',
        { class: 'small muted' },
        t('ui.metric.cpus', { count: metrics.cpus }),
        ' · ',
        t('ui.metric.load', { load: number(metrics.load1, 1) }),
        ' · ',
        t('ui.metric.uptime', { duration: duration(metrics.uptime_seconds) }),
      ),
      seen,
    ),
  );
}

export function currentJob(machine: Machine): Child {
  const jobs = running(machine);
  return (
    jobs.length > 0 &&
    h(
      'div',
      { class: 'box', 'data-key': 'current' },
      jobs.map((job) =>
        h(
          'div',
          { class: 'line', 'data-key': job.name },
          h(
            'span',
            {},
            h('span', { class: 'muted' }, `${t('ui.machine.current_job')}: `),
            h('a', { href: `#/jobs/${encodeURIComponent(job.name)}` }, job.name),
          ),
          h(
            'span',
            { class: 'muted' },
            t('ui.machine.running_for', { duration: since(job.started) }),
          ),
        ),
      ),
    )
  );
}
