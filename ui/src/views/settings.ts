import { put } from '../lib/api';
import { h } from '../lib/dom';
import { t } from '../lib/i18n';
import type { Lang, Theme } from '../lib/types';
import { Action, type App, type View } from '../lib/view';
import { button, errorNotice, field, form, input, notice, select } from '../lib/widgets';

export function settingsView(app: App): View {
  const preferences = new Action(app);
  const secret = new Action(app);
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

  const themes: Theme[] = ['system', 'light', 'dark'];

  return {
    render: () => [
      h(
        'div',
        { class: 'stack narrow' },
        h('h1', {}, t('ui.settings.title')),
        errorNotice(preferences.error),
        h(
          'section',
          { class: 'card stack' },
          field(
            'ui.settings.language',
            'language',
            select(
              chosen.lang ?? app.state.lang,
              [
                ['', t('ui.settings.lang_system')],
                ['en', t('ui.settings.lang_en')],
                ['vi', t('ui.settings.lang_vi')],
              ],
              (v) => change({ lang: v as Lang | '' }),
            ),
          ),
          h(
            'fieldset',
            { class: 'row' },
            h('legend', {}, t('ui.settings.theme')),
            themes.map((theme) =>
              h(
                'label',
                { class: 'check', 'data-key': theme },
                h('input', {
                  type: 'radio',
                  name: 'theme',
                  value: theme,
                  checked: (chosen.theme ?? app.state.theme) === theme,
                  onchange: () => change({ theme }),
                }),
                h('span', {}, t(`ui.settings.theme_${theme}`)),
              ),
            ),
          ),
        ),
        app.state.role === 'host' &&
          h(
            'section',
            { class: 'card stack', 'data-key': 'token' },
            h('h2', {}, t('ui.settings.token')),
            h('p', {}, t('ui.settings.token_hint')),
            h('p', { class: 'small muted' }, t('ui.settings.token_shared')),
            notice(
              app.state.has_token ? 'ok' : 'info',
              t(app.state.has_token ? 'ui.settings.token_stored' : 'ui.settings.token_none'),
            ),
            errorNotice(secret.error),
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
        h('p', { class: 'small muted' }, t('ui.settings.about', { version: app.state.version })),
      ),
    ],
  };
}
