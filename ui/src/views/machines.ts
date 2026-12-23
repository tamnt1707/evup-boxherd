import { get, post, put, segment } from '../lib/api';
import { h } from '../lib/dom';
import { bytes, number } from '../lib/format';
import { t, type UiKey } from '../lib/i18n';
import { currentJob, lastSeen, measurements, osName, problemText, totals } from '../lib/machine';
import type { AwakeMode, Machine, Machines } from '../lib/types';
import { Action, type App, type View } from '../lib/view';
import { awakeSelect, button, errorNotice, spinner, statusChip } from '../lib/widgets';
import { AddMachine } from './addMachine';

export function machinesView(app: App): View {
  let data: Machines | undefined;
  const action = new Action(app);
  const add = new AddMachine(app);
  const chosen = new Map<string, AwakeMode>();

  const load = async () => {
    data = await get<Machines>('/api/machines');
  };

  const setAwake = (alias: string, mode: AwakeMode) => {
    chosen.set(alias, mode);
    void action.run(async () => {
      try {
        await put(`/api/machines/${segment(alias)}/awake`, { mode });
        await load();
      } finally {
        chosen.delete(alias);
      }
    });
  };

  const card = (m: Machine, checked: boolean) => {
    const href = `#/machines/${segment(m.alias)}`;
    const id = `awake-${m.alias}`;
    return h(
      'li',
      { class: 'card machine', 'data-key': m.alias },
      h(
        'div',
        { class: 'row between' },
        h('h2', {}, h('a', { class: 'machine-name', href }, m.alias)),
        statusChip(m, checked),
      ),
      h(
        'div',
        {},
        m.description && h('p', {}, m.description),
        h(
          'p',
          { class: 'small muted' },
          [osName(m.os), m.arch, ...m.tags.map((tag) => `@${tag}`)].join(' · '),
        ),
      ),
      checked && problemText(m),
      measurements(m),
      currentJob(m),
      h(
        'div',
        { class: 'machine-foot stack-sm' },
        h(
          'div',
          { class: 'row between' },
          h(
            'div',
            { class: 'row' },
            h('label', { for: id }, t('ui.awake.label')),
            awakeSelect(
              chosen.get(m.alias) ?? m.report?.awake ?? 'jobs',
              (mode) => setAwake(m.alias, mode),
              { id, disabled: action.busy || m.status === 'offline' },
            ),
          ),
          h('a', { href, class: 'small' }, t('ui.machines.details')),
        ),
        h('p', { class: 'small muted' }, lastSeen(m)),
      ),
    );
  };

  const overview = (machines: Machines) => {
    const sum = totals(machines);
    const tiles: [UiKey, string][] = [
      ['ui.machines.total', number(sum.total)],
      ['ui.machines.online', number(sum.online)],
      ['ui.machines.working', number(sum.working)],
      ['ui.machines.attention', number(sum.attention)],
      ['ui.machines.offline', number(sum.offline)],
      ['ui.machines.memory', bytes(sum.memory)],
    ];
    return h(
      'dl',
      { class: 'tiles', 'aria-label': t('ui.machines.overview') },
      tiles.map(([label, value]) =>
        h('div', { class: 'tile', 'data-key': label }, h('dt', {}, t(label)), h('dd', {}, value)),
      ),
    );
  };

  const content = (machines: Machines) => {
    if (machines.machines.length === 0)
      return h(
        'div',
        { class: 'card stack empty', 'data-key': 'empty' },
        h('h2', {}, t('ui.machines.empty_title')),
        h('p', { class: 'muted' }, t('ui.machines.empty_body')),
        button(t('ui.machines.add'), () => void add.start(), { class: 'primary' }),
      );
    return h(
      'div',
      { class: 'stack', 'data-key': 'list' },
      overview(machines),
      !machines.checked && h('p', { role: 'status' }, t('ui.machines.checking')),
      h(
        'ul',
        { class: 'grid list-plain' },
        machines.machines.map((m) => card(m, machines.checked)),
      ),
      h('p', { class: 'small muted' }, t('ui.awake.limits')),
    );
  };

  return {
    render: () => [
      h(
        'div',
        { class: 'stack' },
        h(
          'div',
          { class: 'row between' },
          h('h1', {}, t('ui.machines.title')),
          h(
            'div',
            { class: 'row' },
            button(
              t('ui.machines.refresh'),
              () =>
                void action.run(async () => {
                  await post('/api/machines/refresh');
                }),
              { disabled: action.busy },
            ),
            button(t('ui.machines.add'), () => void add.start(), { class: 'primary' }),
          ),
        ),
        errorNotice(action.error),
        errorNotice(data?.error),
        data ? content(data) : spinner(),
      ),
      add.render(),
    ],
    poll: async () => {
      await add.poll();
      await load();
      return data?.checked && !data.refreshing ? 3000 : 1000;
    },
    dispose: () => {
      if (add.open) add.close();
    },
  };
}
