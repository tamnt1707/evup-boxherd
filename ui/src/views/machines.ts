import { get, post, segment } from '../lib/api';
import { h } from '../lib/dom';
import { t } from '../lib/i18n';
import { busy, canRunJob, rowFigure, rowNote, signedIn, summary } from '../lib/machine';
import { copyName, menuButton, menuRow, type MenuEntry, type RowMenu } from '../lib/menu';
import { inDetail, reveal } from '../lib/reveal';
import { pick, type Route } from '../lib/router';
import type { AwakeMode, Machine, Machines } from '../lib/types';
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
import { machineView, type MachineView } from './machine';

export function machinesView(app: App, name?: string): View {
  let data: Machines | undefined;
  let wanted = name;
  let shown: string | undefined;
  let detail: MachineView | undefined;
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

  /** Opens the machine, then does there what its own screen would. */
  const onDetail = (alias: string, then?: (opened: MachineView) => void) => {
    app.navigate(`#/machines/${segment(alias)}`);
    wanted = alias;
    sync();
    if (detail) then?.(detail);
    app.render();
  };

  const entries = (m: Machine): MenuEntry[] => {
    const { alias } = m;
    const offline = m.status === 'offline';
    const unusable = offline || m.pending_removal;
    const awake = (mode: AwakeMode) => ({
      label: t(`ui.awake.${mode}`),
      checked: (m.report?.awake ?? 'jobs') === mode,
      disabled: unusable,
      run: () => {
        if ((m.report?.awake ?? 'jobs') === mode) return;
        reveal(inDetail(alias, '[data-key="settings"]'), { focus: false });
        onDetail(alias, (d) => d.setAwake(mode));
      },
    });
    /** Focuses a control of the machine's screen. */
    const edit = (label: string, control: string) => ({
      label,
      disabled: unusable,
      run: () => {
        reveal(inDetail(alias, control));
        onDetail(alias);
      },
    });
    return [
      { label: t('ui.menu.open'), run: () => onDetail(alias) },
      {
        label: t('ui.machine.run_job'),
        disabled: !canRunJob(m),
        run: () => app.navigate(`#/jobs?to=${segment(alias)}`),
      },
      edit(t('ui.project.add'), '#project-name'),
      edit(t('ui.menu.rename'), '#alias'),
      signedIn(m)
        ? {
            label: t('ui.claude.logout'),
            disabled: unusable || busy(m),
            run: () => onDetail(alias, (d) => d.askLogout(m.report?.login ?? '')),
          }
        : {
            label: t('ui.claude.setup'),
            disabled: unusable,
            run: () => {
              reveal(inDetail(alias, '[data-key="claude"]'), { focus: false });
              onDetail(alias, (d) => d.setUp(m));
            },
          },
      { group: t('ui.awake.label'), items: [awake('off'), awake('jobs'), awake('always')] },
      { label: t('ui.menu.copy_name'), run: () => copyName(alias) },
      'separator',
      {
        label: t('ui.remove.title'),
        danger: true,
        disabled: m.pending_removal,
        run: () => onDetail(alias, (d) => d.ask('remove')),
      },
      ...(unusable
        ? [
            {
              label: t('ui.remove.forget'),
              danger: true,
              run: () => onDetail(alias, (d) => d.ask('forget')),
            },
          ]
        : []),
    ];
  };

  const rowMenu = (m: Machine): RowMenu => ({
    key: `machine:${m.alias}`,
    name: m.alias,
    // The newest state of the machine, not the one the row was drawn with.
    entries: () => entries(data?.machines.find((now) => now.alias === m.alias) ?? m),
    changed: () => app.render(),
  });

  const row = (m: Machine, checked: boolean) => {
    const menu = rowMenu(m);
    const look = machineLook(m, checked);
    return h(
      'li',
      { 'data-key': m.alias, ...menuRow(menu) },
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
      menuButton(menu),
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
