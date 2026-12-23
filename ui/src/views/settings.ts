import { post, put } from '../lib/api';
import { h } from '../lib/dom';
import { t } from '../lib/i18n';
import type { Lang, Theme } from '../lib/types';
import { Action, type App, type View } from '../lib/view';
import { button, errorNotice, field, form, input, notice, segmented, select } from '../lib/widgets';

export function settingsView(app: App): View {
  const preferences = new Action(app);
  const secret = new Action(app);
  const terminal = new Action(app);
  const role = new Action(app);
  let launch: { opened: boolean; command: string } | undefined;
  // The text last put on the clipboard, so that only its button says so.
  let copied = '';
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
      copied = '';
      launch = await post<{ opened: boolean; command: string }>('/api/token/terminal');
    });

  const copy = async (text: string) => {
    try {
      await navigator.clipboard.writeText(text);
      copied = text;
    } catch {
      // Without clipboard access the text stays selectable.
    }
    app.render();
  };

  const copyable = (text: string) => [
    h('pre', { class: 'command' }, text),
    h(
      'div',
      {},
      button(t(copied === text ? 'ui.app.copied' : 'ui.app.copy'), () => void copy(text)),
    ),
  ];

  const manual = (command: string) => [
    h('p', { class: 'small', role: 'status' }, t('ui.settings.token_manual')),
    ...copyable(command),
  ];

  const claudeDesktop = ({ config, file }: { config: string; file: string }) =>
    h(
      'section',
      { class: 'section', 'data-key': 'mcp' },
      h('h2', {}, t('ui.settings.mcp')),
      h(
        'div',
        { class: 'box pad stack' },
        h('p', {}, t('ui.settings.mcp_hint')),
        h('p', { class: 'small muted' }, t('ui.settings.mcp_file', { file })),
        ...copyable(config),
        h('p', { class: 'small' }, t('ui.settings.mcp_restart')),
      ),
    );

  // The button, then what to do next. Keyed, so the form below is left alone.
  const tokenGet = () =>
    h(
      'div',
      { class: 'stack-sm', 'data-key': 'token-get' },
      h('div', {}, button(t('ui.settings.token_get'), getToken, { disabled: terminal.busy })),
      errorNotice(terminal.error),
      launch?.opened && h('p', { class: 'small', role: 'status' }, t('ui.settings.token_opened')),
      launch && !launch.opened && manual(launch.command),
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
    h(
      'section',
      { class: 'section', 'data-key': 'host-too' },
      h('h2', {}, t('ui.settings.host_too')),
      h(
        'div',
        { class: 'box pad stack' },
        h('p', {}, t('ui.settings.host_too_body')),
        notice('warn', t('ui.warn.dual')),
        errorNotice(role.error),
        h('div', {}, button(t('ui.settings.host_too'), becomeHost, { disabled: role.busy })),
      ),
    );

  const themes: Theme[] = ['system', 'light', 'dark'];

  const language = () => {
    const control = select(
      chosen.lang ?? app.state.lang,
      [
        ['', t('ui.settings.lang_system')],
        ['en', t('ui.settings.lang_en')],
        ['vi', t('ui.settings.lang_vi')],
      ],
      (v) => change({ lang: v as Lang | '' }),
      { id: 'language' },
    );
    return h(
      'div',
      { class: 'line' },
      h('label', { for: 'language' }, t('ui.settings.language')),
      control,
    );
  };

  return {
    render: () => [
      h(
        'div',
        { class: 'page stack' },
        h('h1', {}, t('ui.settings.title')),
        errorNotice(preferences.error),
        h(
          'div',
          { class: 'box' },
          language(),
          h(
            'div',
            { class: 'line' },
            h('span', {}, t('ui.settings.theme')),
            segmented(
              t('ui.settings.theme'),
              themes.map((theme) => [theme, t(`ui.settings.theme_${theme}`)]),
              chosen.theme ?? app.state.theme,
              (theme) => change({ theme }),
            ),
          ),
        ),
        app.state.is_client && !app.state.is_host && hostToo(),
        app.state.is_host &&
          h(
            'section',
            { class: 'section', 'data-key': 'token' },
            h('h2', {}, t('ui.settings.token')),
            h(
              'div',
              { class: 'box pad stack' },
              h('p', {}, t('ui.settings.token_hint')),
              h('p', { class: 'small muted' }, t('ui.settings.token_shared')),
              notice(
                app.state.has_token ? 'ok' : 'info',
                t(app.state.has_token ? 'ui.settings.token_stored' : 'ui.settings.token_none'),
              ),
              errorNotice(secret.error),
              tokenGet(),
              form(
                () => storeToken(token),
                field(
                  'ui.settings.token_field',
                  'claude-token',
                  input(token, (v) => (token = v), {
                    type: 'password',
                    autocomplete: 'new-password',
                    required: true,
                  }),
                ),
                h(
                  'div',
                  { class: 'row' },
                  h(
                    'button',
                    { type: 'submit', class: 'primary', disabled: secret.busy },
                    t('ui.settings.token_save'),
                  ),
                  app.state.has_token &&
                    button(t('ui.settings.token_remove'), () => storeToken(''), {
                      class: 'danger',
                      disabled: secret.busy,
                    }),
                  saved && h('span', { role: 'status' }, t('ui.app.saved')),
                ),
              ),
            ),
          ),
        app.state.mcp && claudeDesktop(app.state.mcp),
        h('p', { class: 'small muted' }, t('ui.settings.about', { version: app.state.version })),
      ),
    ],
  };
}
