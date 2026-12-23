import { h, type Child } from './dom';
import { ago, duration, number, since } from './format';
import { errorText, t } from './i18n';
import type { Machine, Machines } from './types';
import { meters, sparkline } from './widgets';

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

/** Why a machine needs attention, or that it cannot be reached. Never guesses why. */
export function problemText(machine: Machine): Child {
  if (machine.status === 'offline')
    return h('p', { class: 'small muted' }, t('ui.machine.offline_note'));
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

/** Live numbers. Nothing is shown for a machine that cannot be reached. */
export function measurements(machine: Machine): Child {
  if (machine.status === 'offline')
    return h('p', { class: 'small muted' }, t('ui.metric.last_known'));
  const metrics = machine.report?.metrics;
  if (!metrics) return h('p', { class: 'small muted' }, t('ui.metric.unavailable'));
  const spark = sparkline(machine.history.map((s) => s.cpu_percent));
  return h(
    'div',
    { class: 'stack-sm' },
    meters(metrics),
    h(
      'div',
      { class: 'row between small' },
      h(
        'span',
        { class: 'muted' },
        `${t('ui.metric.latency')}: `,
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
  );
}

export function currentJob(machine: Machine): Child {
  const running = machine.status === 'offline' ? [] : (machine.report?.running ?? []);
  return (
    running.length > 0 &&
    h(
      'div',
      { class: 'stack-sm' },
      running.map((job) =>
        h(
          'p',
          { class: 'small', 'data-key': job.name },
          h('span', { class: 'muted' }, `${t('ui.machine.current_job')}: `),
          h('a', { href: `#/jobs/${encodeURIComponent(job.name)}` }, job.name),
          ' · ',
          t('ui.machine.running_for', { duration: since(job.started) }),
        ),
      ),
    )
  );
}
