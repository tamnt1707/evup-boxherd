import { del, post, put } from '../lib/api';
import { Copier } from '../lib/copy';
import { h } from '../lib/dom';
import { t, type UiKey } from '../lib/i18n';
import { AUTHOR, SOURCE, SPONSOR } from '../lib/links';
import type { CommandState, Lang, Theme } from '../lib/types';
import { Action, type App, type View } from '../lib/view';
import {
  button,
  errorNotice,
  fieldRow,
  group,
  input,
  row,
  segmented,
  select,
  warning,
} from '../lib/widgets';

export function settingsView(app: App): View {
  const preferences = new Action(app);
  const secret = new Action(app);
  const terminal = new Action(app);
  const role = new Action(app);
  const install = new Action(app);
  // What to run by hand, when this machine cannot ask for the password.
  let manual: string | undefined;
  let launch: { opened: boolean; command: string } | undefined;
  let name: string | undefined;
  const copier = new Copier(app);
  let token = '';
  let saved = false;
  // What was just picked, shown while it is being saved.
  let chosen: { lang?: Lang | ''; theme?: Theme } = {};

  const change = (values: { lang?: Lang | ''; theme?: Theme }) => {
    chosen = values;
    void preferences.run(async () => {
      try {
        await put('/api/settings', values);
        await app.reload();
      } finally {
        chosen = {};
      }
    });
  };

  const storeToken = (value: string) =>
    void secret.run(async () => {
      saved = false;
      await put('/api/token', { token: value });
      token = '';
      saved = value !== '';
      await app.reload();
    });

  const getToken = () =>
    void terminal.run(async () => {
      launch = undefined;
      copier.reset();
      launch = await post<{ opened: boolean; command: string }>('/api/token/terminal');
    });

  const claudeDesktop = ({ config, file }: { config: string; file: string }) =>
    group(
      'mcp',
      {
        title: t('ui.settings.mcp'),
        footer: [
          h('p', {}, t('ui.settings.mcp_hint')),
          h('p', {}, t('ui.settings.mcp_file', { file })),
          h('p', {}, t('ui.settings.mcp_restart')),
        ],
      },
      copier.row('mcp-config', config),
    );

  const changeCommand = (request: () => Promise<{ manual?: string }>) =>
    void install.run(async () => {
      manual = undefined;
      copier.reset();
      try {
        manual = (await request()).manual;
      } finally {
        // Also after a failure: the state may no longer be what was shown.
        await app.reload();
      }
    });

  const commandLine = ({ state, path, target = '', shadow }: CommandState) => {
    const installed = state === 'installed' || state === 'self';
    const action = (
      label: UiKey,
      request: () => Promise<{ manual?: string }>,
      props: { class?: string } = {},
    ) => button(t(label), () => changeCommand(request), { ...props, disabled: install.busy });
    const set = (replace: boolean) => () => post<{ manual?: string }>('/api/command', { replace });
    return group(
      'command',
      {
        title: t('ui.settings.command'),
        footer: [
          h('p', {}, t('ui.settings.command_hint', { path })),
          state === 'self' && h('p', {}, t('ui.settings.command_self', { path })),
          state === 'link' && h('p', {}, t('ui.settings.command_link', { path, target })),
          state === 'file' && h('p', {}, t('ui.settings.command_file', { path })),
          state === 'unavailable' && h('p', {}, t('ui.settings.command_unavailable')),
          shadow && warning('shadow', t('ui.settings.command_shadow', { shadow })),
          errorNotice(install.error),
        ],
      },
      row(
        'command-state',
        h('span', {}, t('ui.settings.command_name')),
        h(
          'span',
          { class: installed ? 'state on' : 'state' },
          h('span', { class: 'dot', 'aria-hidden': 'true' }),
          t(
            installed
              ? 'ui.settings.command_installed'
              : state === 'link' || state === 'file'
                ? 'ui.settings.command_other'
                : 'ui.settings.command_none',
          ),
        ),
        state === 'none' && action('ui.settings.command_install', set(false)),
        state === 'link' && action('ui.settings.command_replace', set(true)),
        state === 'installed' &&
          action('ui.settings.command_remove', () => del('/api/command'), { class: 'danger' }),
      ),
      manual &&
        h(
          'p',
          { class: 'pad', role: 'status', 'data-key': 'command-next' },
          t('ui.settings.command_manual'),
        ),
      manual && copier.row('command-manual', manual),
    );
  };

  const claude = () =>
    group(
      'token',
      {
        title: t('ui.settings.claude'),
        footer: [
          h('p', {}, t('ui.settings.token_hint')),
          h('p', {}, t('ui.settings.token_shared')),
          errorNotice(secret.error),
          errorNotice(terminal.error),
        ],
      },
      row(
        'token-state',
        h('span', {}, t('ui.settings.token')),
        h(
          'span',
          { class: app.state.has_token ? 'state on' : 'state' },
          h('span', { class: 'dot', 'aria-hidden': 'true' }),
          t(app.state.has_token ? 'ui.settings.token_stored' : 'ui.settings.token_none'),
        ),
        app.state.has_token &&
          button(t('ui.settings.token_remove'), () => storeToken(''), {
            class: 'danger',
            disabled: secret.busy,
          }),
      ),
      fieldRow(
        'ui.settings.token_field',
        'claude-token',
        input(token, (v) => (token = v), {
          type: 'password',
          autocomplete: 'new-password',
          required: true,
        }),
        { onsubmit: () => storeToken(token) },
        h(
          'button',
          { type: 'submit', class: 'primary', disabled: secret.busy },
          t('ui.settings.token_save'),
        ),
        saved && h('span', { role: 'status' }, t('ui.app.saved')),
      ),
      row(
        'token-get',
        h('span', {}, t('ui.settings.token_missing')),
        button(t('ui.settings.token_get'), getToken, { disabled: terminal.busy }),
      ),
      // What to do next, under the button that asked for it.
      launch &&
        h(
          'p',
          { class: 'pad', role: 'status', 'data-key': 'token-next' },
          t(launch.opened ? 'ui.settings.token_opened' : 'ui.settings.token_manual'),
        ),
      launch && !launch.opened && copier.row('token-command', launch.command),
    );

  const becomeHost = () =>
    void role.run(async () => {
      await post('/api/role', { role: 'host' });
      await app.reload();
      app.navigate('#/machines');
    });

  // Only for a machine that is a client and nothing else: with no role yet, the
  // first screen offers the choice.
  const hostToo = () =>
    group(
      'host-too',
      {
        title: t('ui.settings.host_too'),
        footer: [warning('dual', t('ui.warn.dual')), errorNotice(role.error)],
      },
      h(
        'div',
        { class: 'line prose' },
        h('span', {}, t('ui.settings.host_too_body')),
        button(t('ui.settings.host_too'), becomeHost, { disabled: role.busy }),
      ),
    );

  const rename = new Action(app);
  const saveName = () =>
    void rename.run(async () => {
      await put('/api/settings', { name: name ?? '' });
      name = undefined;
      await app.reload();
    });

  const newMachines = () => {
    const { findable } = app;
    const on = findable.state.on;
    return group(
      'find',
      {
        title: t('ui.find.title'),
        footer: [
          h('p', {}, t('ui.find.hint')),
          h('p', {}, t('ui.find.name_hint')),
          errorNotice(findable.action.error),
          errorNotice(rename.error),
        ],
      },
      fieldRow(
        'ui.find.name',
        'host-name',
        input(name ?? app.state.name ?? '', (v) => (name = v), { maxlength: 64 }),
        { onsubmit: saveName },
        h('button', { type: 'submit', disabled: rename.busy }, t('ui.app.save')),
      ),
      row(
        'find-switch',
        h('span', {}, t('ui.find.switch')),
        segmented(
          t('ui.find.switch'),
          [
            ['off', t('ui.find.off')],
            ['on', t('ui.find.on')],
          ],
          on ? 'on' : 'off',
          (v) => findable.set(v === 'on'),
          findable.action.busy,
        ),
      ),
      on && h('div', { class: 'pad stack-sm', 'data-key': 'find-how' }, ...findable.instructions()),
    );
  };

  const themes: Theme[] = ['system', 'light', 'dark'];

  const appearance = () =>
    group(
      'appearance',
      // Under the box, so that clearing it does not move the control in use.
      { footer: [errorNotice(preferences.error)] },
      row(
        'language',
        h('label', { for: 'language' }, t('ui.settings.language')),
        select(
          chosen.lang ?? app.state.lang,
          [
            ['', t('ui.settings.lang_system')],
            ['en', t('ui.settings.lang_en')],
            ['vi', t('ui.settings.lang_vi')],
          ],
          (v) => change({ lang: v as Lang | '' }),
          { id: 'language' },
        ),
      ),
      row(
        'theme',
        h('span', {}, t('ui.settings.theme')),
        segmented(
          t('ui.settings.theme'),
          themes.map((theme) => [theme, t(`ui.settings.theme_${theme}`)]),
          chosen.theme ?? app.state.theme,
          (theme) => change({ theme }),
        ),
      ),
    );

  const external = (href: string, text: string) =>
    h('a', { href, target: '_blank', rel: 'noopener noreferrer' }, text);

  const about = () =>
    group(
      'about',
      { title: t('ui.settings.about') },
      row('version', h('span', {}, t('ui.settings.version')), h('span', {}, app.state.version)),
      row('author', h('span', {}, t('ui.settings.author')), external(AUTHOR, 'TamNT')),
      row(
        'sponsor',
        h('span', {}, t('ui.settings.sponsor')),
        external(SPONSOR, t('ui.settings.kofi')),
      ),
      row('license', h('span', {}, t('ui.settings.license')), external(SOURCE, 'Apache 2.0')),
    );

  return {
    render: () => [
      h(
        'div',
        { class: 'page stack' },
        h('h1', {}, t('ui.settings.title')),
        appearance(),
        app.state.is_client && !app.state.is_host && hostToo(),
        app.state.is_host && newMachines(),
        app.state.is_host && claude(),
        app.state.mcp && claudeDesktop(app.state.mcp),
        app.state.command && commandLine(app.state.command),
        about(),
        app.updates.render(),
      ),
    ],
  };
}
