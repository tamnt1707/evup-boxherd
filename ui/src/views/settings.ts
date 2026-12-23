import { post, put } from '../lib/api';
import { h } from '../lib/dom';
import { t } from '../lib/i18n';
import type { Lang, Theme } from '../lib/types';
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

  const copyButton = (text: string) =>
    button(t(copied === text ? 'ui.app.copied' : 'ui.app.copy'), () => void copy(text));

  // Something to paste elsewhere, in a row of its own.
  const codeRow = (key: string, text: string) =>
    h(
      'div',
      { class: 'line code', 'data-key': key },
      h('pre', { class: 'command' }, text),
      copyButton(text),
    );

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
      codeRow('mcp-config', config),
    );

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
      launch && !launch.opened && codeRow('token-command', launch.command),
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

  return {
    render: () => [
      h(
        'div',
        { class: 'page stack' },
        h('h1', {}, t('ui.settings.title')),
        appearance(),
        app.state.is_client && !app.state.is_host && hostToo(),
        app.state.is_host && claude(),
        app.state.mcp && claudeDesktop(app.state.mcp),
        h('p', { class: 'version' }, t('ui.settings.about', { version: app.state.version })),
      ),
    ],
  };
}
