import { get, takeToken, toApiError } from './lib/api';
import { setUpWindow } from './lib/chrome';
import { h, morph } from './lib/dom';
import { following } from './lib/follow';
import { errorText, setCatalog, t, type UiKey } from './lib/i18n';
import { closeMenu, syncMenu } from './lib/menu';
import { applyReveal } from './lib/reveal';
import { guardRoute, navPages, parseRoute, section, type Page, type Route } from './lib/router';
import type { ApiError, AppState, JobRef, Lang, Machines, Roles } from './lib/types';
import type { App, View } from './lib/view';
import { button, notice, spinner } from './lib/widgets';
import { connectView } from './views/connect';
import { Findable } from './views/findable';
import { jobsView } from './views/jobs';
import { machinesView } from './views/machines';
import { settingsView } from './views/settings';
import { Updates } from './views/updates';
import { welcomeView } from './views/welcome';

const root = document.querySelector<HTMLElement>('#app') ?? document.body;

let state: AppState | undefined;
let route: Route = { page: 'welcome' };
let view: View | undefined;
let shownSection = '';
let generation = 0;
let timer: number | undefined;
let expired = false;
let problem: ApiError | undefined;
const counts: { machines?: number; running?: number } = {};

async function loadCatalog(lang: Lang): Promise<void> {
  setCatalog(lang, await get<Record<string, string>>(`/api/i18n/${lang}`));
  document.documentElement.lang = lang;
}

async function reload(): Promise<void> {
  state = await get<AppState>('/api/state');
  document.documentElement.setAttribute('data-theme', state.theme);
  await loadCatalog(state.lang || state.system_lang);
}

function fail(error: ApiError): void {
  if (error.code === 'unauthorized') {
    expired = true;
    window.clearTimeout(timer);
    render();
  }
}

const app: App = {
  get state(): AppState {
    if (!state) throw new Error('state not loaded');
    return state;
  },
  render,
  reload,
  navigate: (hash) => {
    location.hash = hash;
  },
  tally: (found) => {
    Object.assign(counts, found);
  },
  fail,
  get findable(): Findable {
    return findable;
  },
  get updates(): Updates {
    return updates;
  },
};

const findable = new Findable(app);
const updates = new Updates(app);

function create(r: Route): View {
  switch (r.page) {
    case 'welcome':
      return welcomeView(app);
    case 'machines':
      return machinesView(app);
    case 'machine':
      return machinesView(app, r.name);
    case 'jobs':
    case 'job':
      return jobsView(app, r);
    case 'connect':
      return connectView(app);
    case 'settings':
      // Each visit asks again; the server answers a repeat from what it knows.
      void updates.check();
      return settingsView(app);
  }
}

/** Each sidebar item: its label and the screens it stands for. */
const LINKS: Record<Page, [UiKey, string[]]> = {
  welcome: ['ui.nav.welcome', ['welcome', 'connect']],
  machines: ['ui.nav.machines', ['machines', 'machine']],
  jobs: ['ui.nav.jobs', ['jobs', 'job']],
  connect: ['ui.nav.connect', ['connect']],
  settings: ['ui.nav.settings', ['settings']],
};

function navigation(): HTMLElement {
  const roles = { is_host: state?.is_host ?? false, is_client: state?.is_client ?? false };
  return h(
    'div',
    { class: 'side', 'data-key': 'side' },
    h(
      'span',
      { class: 'brand' },
      h('img', { src: '/favicon.svg', alt: '', width: 20, height: 20 }),
      t('ui.app.name'),
    ),
    h(
      'nav',
      { class: 'nav', 'aria-label': t('ui.nav.label') },
      navPages(roles).map((page) => {
        const [label, pages] = LINKS[page];
        return h(
          'a',
          {
            href: `#/${page}`,
            'aria-current': pages.includes(route.page) ? 'page' : false,
            'data-key': page,
          },
          t(label),
          badge(page),
        );
      }),
    ),
    updates.card(),
    (roles.is_host || roles.is_client) &&
      h(
        'p',
        { class: 'host' },
        thisMachine(roles),
        findable.state.on && h('span', { class: 'findable' }, t('ui.nav.findable')),
      ),
  );
}

function badge(page: string): HTMLElement | false {
  if (page === 'settings' && updates.available) {
    const label = t('ui.nav.update');
    return h('span', { class: 'update-mark', title: label }, h('span', { class: 'sr' }, label));
  }
  if (page === 'machines' && counts.machines !== undefined)
    return h('span', {}, String(counts.machines));
  if (page === 'jobs' && counts.running) {
    const label = t('ui.nav.running', { count: counts.running });
    return h(
      'span',
      { title: label },
      h('span', { 'aria-hidden': 'true' }, String(counts.running)),
      h('span', { class: 'sr' }, label),
    );
  }
  return false;
}

function thisMachine({ is_host, is_client }: Roles): string {
  const mac = state?.platform === 'darwin';
  if (is_host && is_client) return t(mac ? 'ui.nav.both_mac' : 'ui.nav.both_machine');
  if (is_host) return t(mac ? 'ui.nav.host_mac' : 'ui.nav.host_machine');
  return t(mac ? 'ui.nav.client_mac' : 'ui.nav.client_machine');
}

function page(): Node[] {
  if (expired)
    return [
      h(
        'main',
        { id: 'main' },
        h(
          'div',
          { class: 'box pad page stack' },
          h('h1', {}, t('ui.app.unauthorized_title')),
          h('p', {}, t('ui.app.unauthorized_body')),
        ),
      ),
    ];
  const error = problem && notice('error', errorText(problem));
  if (!state || !view)
    return [
      h(
        'main',
        { id: 'main' },
        error ? [error, button(t('ui.app.retry'), () => void start())] : spinner(),
      ),
    ];
  const screen = section(route);
  const content = h(
    'main',
    {
      id: 'main',
      tabindex: -1,
      class: screen === 'machines' || screen === 'jobs' ? 'split' : false,
      'data-key': screen,
    },
    error,
    view.render(),
  );
  const skip = h(
    'a',
    {
      class: 'skip',
      href: '#main',
      onclick: (e: Event) => {
        e.preventDefault();
        document.querySelector<HTMLElement>('#main')?.focus();
      },
    },
    t('ui.app.skip'),
  );
  // Over whatever is shown: a machine asking to join does not wait for a screen.
  return [skip, navigation(), content, findable.render()].filter((n) => n instanceof Node);
}

let opener: HTMLElement | undefined;

function render(): void {
  const wasOpen = Boolean(root.querySelector('dialog'));
  const focused = document.activeElement;
  following(root, () => morph(root, page()));
  const dialogs = [...root.querySelectorAll('dialog')];
  for (const dialog of dialogs) {
    if (dialog.open) continue;
    if (!wasOpen && focused instanceof HTMLElement) opener = focused;
    dialog.showModal();
  }
  if (dialogs.length === 0 && wasOpen) opener?.focus();
  // A dialog takes over; a menu under it could not be used.
  if (dialogs.length > 0) closeMenu();
  else syncMenu();
  applyReveal(root);
}

const isExpired = (): boolean => expired;

/** Polls the current screen. The next call starts only after this one ends. */
async function poll(current: number): Promise<void> {
  window.clearTimeout(timer);
  if (!view?.poll || expired) return;
  let delay = 5000;
  try {
    delay = await view.poll();
    problem = undefined;
  } catch (error) {
    problem = toApiError(error);
    fail(problem);
  }
  // fail() may have ended the session during the await.
  if (current !== generation || isExpired()) return;
  render();
  timer = window.setTimeout(() => void poll(current), delay);
}

function open(): void {
  if (!state) return;
  const wanted = parseRoute(location.hash);
  route = guardRoute(wanted, state);
  if (route.page !== wanted.page) history.replaceState(null, '', `#/${route.page}`);
  if (view?.select && shownSection === section(route)) view.select(route);
  else {
    view?.dispose?.();
    view = create(route);
  }
  shownSection = section(route);
  problem = undefined;
  document.title = t('ui.app.name');
  render();
  void poll(++generation);
}

/** Counts for the sidebar, on a screen that does not load these lists. */
async function countAll(): Promise<void> {
  if (!state?.is_host || !['connect', 'settings'].includes(shownSection)) return;
  const { machines } = await get<Machines>('/api/machines');
  const { jobs } = await get<{ jobs: JobRef[] }>('/api/jobs');
  app.tally({
    machines: machines.length,
    running: jobs.filter((j) => j.state === 'running').length,
  });
  render();
}

async function start(): Promise<void> {
  problem = undefined;
  try {
    // The server has written the chosen language into the page.
    await loadCatalog(document.documentElement.lang === 'vi' ? 'vi' : 'en');
    render();
    await reload();
    // A new session starts its screens again.
    shownSection = '';
    open();
    void findable.watch();
    void updates.watch();
    await countAll();
  } catch (error) {
    problem = toApiError(error);
    fail(problem);
    render();
  }
}

window.addEventListener('hashchange', () => {
  if (takeToken(location, history)) {
    expired = false;
    void start();
  } else {
    open();
    window.scrollTo(0, 0);
  }
});
// Keeps countdowns and running times moving between polls.
window.setInterval(() => {
  if (state && !expired && !document.hidden) render();
}, 1000);

setUpWindow();
takeToken(location, history);
void start();
