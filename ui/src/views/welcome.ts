import { post } from '../lib/api';
import { h } from '../lib/dom';
import { t } from '../lib/i18n';
import { Action, type App, type View } from '../lib/view';
import { button, errorNotice, notice } from '../lib/widgets';

export function welcomeView(app: App): View {
  const choose = new Action(app);
  const becomeHost = () =>
    void choose.run(async () => {
      await post('/api/role', { role: 'host' });
      await app.reload();
      app.navigate('#/machines');
    });

  return {
    render: () => [
      h(
        'div',
        { class: 'page stack' },
        h('h1', {}, t('ui.role.title')),
        h('p', { class: 'muted' }, t('ui.role.intro')),
        notice(
          'warn',
          h('strong', {}, t('ui.warn.title')),
          h('p', {}, t('ui.warn.run_as', { user: app.state.user })),
        ),
        errorNotice(choose.error),
        h(
          'div',
          { class: 'stack' },
          h(
            'section',
            { class: 'box pad stack role' },
            h('h2', {}, t('ui.role.host_title')),
            h('p', { class: 'muted' }, t('ui.role.host_body')),
            button(t('ui.role.host_action'), becomeHost, {
              class: 'primary',
              disabled: choose.busy,
            }),
          ),
          h(
            'section',
            { class: 'box pad stack role' },
            h('h2', {}, t('ui.role.client_title')),
            h('p', { class: 'muted' }, t('ui.role.client_body')),
            button(t('ui.role.client_action'), () => app.navigate('#/connect')),
          ),
        ),
      ),
    ],
  };
}
