import { get, post, segment } from '../lib/api';
import { h } from '../lib/dom';
import { t } from '../lib/i18n';
import { rowFigure, rowNote, summary } from '../lib/machine';
import { pick, type Route } from '../lib/router';
import type { Machine, Machines } from '../lib/types';
import { Action, type App, type View } from '../lib/view';
import {
  button,
  errorNotice,
  iconButton,
  machineLook,
  mark,
  spinner,
  statusLabel,
} from '../lib/widgets';
import { AddMachine } from './addMachine';
import { machineView } from './machine';

export function machinesView(app: App, name?: string): View {
  let data: Machines | undefined;
  let wanted = name;
  let shown: string | undefined;
  let detail: View | undefined;
  const action = new Action(app);
  const add = new AddMachine(app);

  /** Opens the detail of the machine that is selected now. */
  const sync = () => {
    const next = pick(data?.machines.map((m) => m.alias) ?? [], wanted, shown);
    if (next === shown) return;
    detail?.dispose?.();
    shown = next;
    detail = next === undefined ? undefined : machineView(app, next);
  };

  const row = (m: Machine, checked: boolean) => {
    const look = machineLook(m, checked);
    return h(
      'li',
      { 'data-key': m.alias },
      h(
        'a',
        {
          class: 'item',
          href: `#/machines/${segment(m.alias)}`,
          'aria-current': m.alias === shown ? 'true' : false,
        },
        mark(look, statusLabel(m, checked)),
        h('strong', {}, m.alias),
        h('span', { class: 'figure' }, rowFigure(m, checked)),
        h('span', { class: 'note' }, rowNote(m)),
      ),
    );
  };

  const list = (machines: Machines) => {
    if (machines.machines.length === 0)
      return h(
        'div',
        { class: 'empty stack', 'data-key': 'empty' },
        h('h2', {}, t('ui.machines.empty_title')),
        h('p', { class: 'muted' }, t('ui.machines.empty_body')),
        button(t('ui.machines.add'), () => void add.start(), { class: 'primary' }),
      );
    return h(
      'ul',
      { class: 'items', 'data-key': 'items' },
      machines.machines.map((m) => row(m, machines.checked)),
    );
  };

  return {
    render: () => [
      h(
        'div',
        { class: wanted === undefined ? 'panes' : 'panes open' },
        h(
          'section',
          { class: 'pane-list', 'aria-label': t('ui.machines.title') },
          h(
            'header',
            { class: 'head' },
            h(
              'div',
              { class: 'grow' },
              h('h1', {}, t('ui.machines.title')),
              h('p', { class: 'small muted', role: 'status' }, data && summary(data)),
            ),
            iconButton(
              'refresh',
              t('ui.machines.refresh'),
              () =>
                void action.run(async () => {
                  await post('/api/machines/refresh');
                }),
              { disabled: action.busy },
            ),
            button(`+ ${t('ui.machines.add_short')}`, () => void add.start(), {
              class: 'primary',
              'aria-label': t('ui.machines.add'),
            }),
          ),
          errorNotice(action.error),
          errorNotice(data?.error),
          data ? list(data) : spinner(),
        ),
        h('div', { class: 'pane-detail', 'data-key': `detail ${shown ?? ''}` }, detail?.render()),
      ),
      add.render(),
    ],
    poll: async () => {
      await add.poll();
      data = await get<Machines>('/api/machines');
      app.tally({ machines: data.machines.length });
      sync();
      const delay = data.checked && !data.refreshing ? 3000 : 1000;
      return Math.min(delay, (await detail?.poll?.()) ?? delay);
    },
    select: (route: Route) => {
      wanted = route.page === 'machine' ? route.name : undefined;
      // Without a name, start again from the top of the list.
      if (wanted === undefined) {
        detail?.dispose?.();
        detail = shown = undefined;
      }
      sync();
    },
    dispose: () => {
      detail?.dispose?.();
      if (add.open) add.close();
    },
  };
}
