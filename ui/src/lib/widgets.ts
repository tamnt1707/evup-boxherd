import { h, type Child, type Props } from './dom';
import { bytes, number, percent } from './format';
import { errorText, t, type UiKey } from './i18n';
import type { ApiError, AwakeMode, JobState, Machine, Metrics } from './types';

export type Look = 'ready' | 'working' | 'attention' | 'offline' | 'checking' | 'removing';

const ICONS: Record<Look | JobState | 'refresh', string> = {
  refresh: 'M13 8a5 5 0 1 1-1.6-3.7M13 2.5v3h-3',
  ready: 'M3 8.5l3.2 3.2L13 5',
  done: 'M3 8.5l3.2 3.2L13 5',
  working: 'M5 3.5l8 4.5-8 4.5z',
  running: 'M5 3.5l8 4.5-8 4.5z',
  attention: 'M8 2l7 12H1zM8 6.5v3.5M8 12v.2',
  failed: 'M4 4l8 8M12 4l-8 8',
  lost: 'M5.5 6a2.5 2.5 0 1 1 3.4 2.3c-.6.3-.9.8-.9 1.7M8 12.8v.2',
  offline: 'M3 8h10',
  stopped: 'M4.5 4.5h7v7h-7z',
  checking: 'M8 3a5 5 0 1 0 5 5M8 5v3l2 1',
  removing: 'M3 4.5h10M6 4.5V3h4v1.5M4.5 4.5l.7 8.5h5.6l.7-8.5',
};

export function icon(name: keyof typeof ICONS, size = 14): HTMLElement {
  return h(
    'svg',
    { viewBox: '0 0 16 16', width: size, height: size, 'aria-hidden': 'true' },
    h('path', {
      d: ICONS[name],
      fill: 'none',
      stroke: 'currentColor',
      'stroke-width': 2,
      'stroke-linecap': 'round',
      'stroke-linejoin': 'round',
    }),
  );
}

/** A status is always an icon and a word, never color alone. */
export function chip(look: Look | JobState, label: string): HTMLElement {
  return h('span', { class: `chip ${look}` }, icon(look), label);
}

export function machineLook(machine: Machine, checked: boolean): Look {
  if (machine.pending_removal) return 'removing';
  if (!checked || machine.status === '') return 'checking';
  return machine.status;
}

/** A status icon in a list, with its name for assistive technology. */
export function mark(look: Look | JobState, label: string): HTMLElement {
  return h(
    'span',
    { class: `mark ${look}`, title: label },
    icon(look, 14),
    h('span', { class: 'sr' }, label),
  );
}

export const PROBLEMS: Record<string, UiKey> = {
  claude_missing: 'ui.problem.claude_missing',
  claude_old: 'ui.problem.claude_old',
  claude_failing: 'ui.problem.claude_failing',
  logged_out: 'ui.problem.logged_out',
};

/** The status in words. "Needs attention" says nothing, so the reason stands for it. */
export function statusLabel(machine: Machine, checked: boolean): string {
  const look = machineLook(machine, checked);
  const reason = look === 'attention' ? PROBLEMS[machine.problem ?? ''] : undefined;
  return t(reason ?? `ui.status.${look}`);
}

export const statusChip = (machine: Machine, checked: boolean): HTMLElement => {
  const look = machineLook(machine, checked);
  return chip(look, statusLabel(machine, checked));
};

export const jobChip = (state: JobState): HTMLElement => chip(state, t(`ui.state.${state}`));

export function notice(kind: 'info' | 'ok' | 'warn' | 'error', ...children: Child[]): HTMLElement {
  return h(
    'div',
    { class: `notice ${kind}`, role: kind === 'error' ? 'alert' : 'status', 'data-key': kind },
    ...children,
  );
}

export const errorNotice = (error: ApiError | undefined): Child =>
  error && notice('error', errorText(error));

export const spinner = (): HTMLElement =>
  h('div', { class: 'spinner', role: 'progressbar', 'aria-label': t('ui.app.loading') });

export function button(label: Child, onclick: () => void, props: Props = {}): HTMLElement {
  return h('button', { type: 'button', onclick, ...props }, label);
}

/** A button that only shows an icon, named for everyone by its label. */
export const iconButton = (
  name: keyof typeof ICONS,
  label: string,
  onclick: () => void,
  props: Props = {},
): HTMLElement =>
  button(icon(name), onclick, { class: 'icon', title: label, 'aria-label': label, ...props });

export function meter(label: string, value: number, text: string): HTMLElement {
  const level = value >= 95 ? 'full' : value >= 85 ? 'high' : '';
  return h(
    'div',
    { class: 'meter-row' },
    h('span', {}, label),
    h(
      'svg',
      {
        class: 'meter',
        viewBox: '0 0 100 8',
        preserveAspectRatio: 'none',
        role: 'meter',
        'aria-label': label,
        'aria-valuemin': 0,
        'aria-valuemax': 100,
        'aria-valuenow': Math.round(value),
        'aria-valuetext': text,
      },
      h('rect', { class: level, x: 0, y: 0, width: value.toFixed(1), height: 8 }),
    ),
    h('span', { class: 'meter-value' }, text),
  );
}

export function meters(m: Metrics): HTMLElement {
  const of = (used: number, total: number) =>
    t('ui.metric.of', { used: bytes(used), total: bytes(total) });
  return h(
    'div',
    { class: 'lines' },
    meter(t('ui.metric.cpu'), m.cpu_percent, `${number(m.cpu_percent)}%`),
    meter(
      t('ui.metric.memory'),
      percent(m.mem_used_bytes, m.mem_total_bytes),
      of(m.mem_used_bytes, m.mem_total_bytes),
    ),
    meter(
      t('ui.metric.disk'),
      percent(m.disk_total_bytes - m.disk_free_bytes, m.disk_total_bytes),
      t('ui.metric.free', { free: bytes(m.disk_free_bytes) }),
    ),
  );
}

export function sparkline(values: number[]): Child {
  if (values.length < 2) return null;
  const step = 100 / (values.length - 1);
  const points = values
    .map((v, i) => `${(i * step).toFixed(1)},${(26 - (Math.min(v, 100) / 100) * 24).toFixed(1)}`)
    .join(' ');
  return h(
    'svg',
    {
      class: 'spark',
      viewBox: '0 0 100 28',
      preserveAspectRatio: 'none',
      role: 'img',
      'aria-label': t('ui.metric.history'),
    },
    h('title', {}, t('ui.metric.history')),
    h('polyline', { points, 'vector-effect': 'non-scaling-stroke' }),
  );
}

export function field(label: UiKey, id: string, control: HTMLElement, hint?: UiKey): HTMLElement {
  control.id = id;
  if (hint) control.setAttribute('aria-describedby', `${id}-hint`);
  return h(
    'div',
    { class: 'field', 'data-key': id },
    h('label', { for: id }, t(label)),
    control,
    hint && h('p', { class: 'small muted', id: `${id}-hint` }, t(hint)),
  );
}

export function select(
  value: string,
  options: [string, string][],
  onchange: (value: string) => void,
  props: Props = {},
): HTMLElement {
  return h(
    'select',
    {
      ...props,
      value,
      onchange: (e: Event) => onchange((e.target as HTMLSelectElement).value),
    },
    options.map(([v, label]) => h('option', { value: v, 'data-key': v }, label)),
  );
}

/** The aliases `claude --model` takes; "" is what `fallback` names. */
export const modelSelect = (
  value: string,
  fallback: UiKey,
  onchange: (model: string) => void,
  props: Props = {},
): HTMLElement =>
  select(
    value,
    [
      ['', t(fallback)],
      ['opus', 'Opus'],
      ['sonnet', 'Sonnet'],
      ['haiku', 'Haiku'],
      ['fable', 'Fable'],
    ],
    onchange,
    props,
  );

/** Keep awake as three buttons side by side. */
export function awakeGroup(
  mode: AwakeMode,
  onchange: (mode: AwakeMode) => void,
  disabled: boolean,
): HTMLElement {
  const modes: AwakeMode[] = ['off', 'jobs', 'always'];
  return segmented(
    t('ui.awake.label'),
    modes.map((m) => [m, t(`ui.awake.${m}`)]),
    mode,
    onchange,
    disabled,
  );
}

/** One choice out of a few, as buttons side by side. */
export function segmented<T extends string>(
  label: string,
  options: [T, string][],
  value: T,
  onchange: (value: T) => void,
  disabled = false,
): HTMLElement {
  return h(
    'div',
    { class: 'seg', role: 'group', 'aria-label': label },
    options.map(([v, text]) =>
      button(text, () => v !== value && onchange(v), {
        'aria-pressed': v === value ? 'true' : 'false',
        'data-key': v,
        disabled,
      }),
    ),
  );
}

export const input = (value: string, oninput: (value: string) => void, props: Props = {}) =>
  h('input', {
    type: 'text',
    autocomplete: 'off',
    spellcheck: 'false',
    ...props,
    value,
    oninput: (e: Event) => oninput((e.target as HTMLInputElement).value),
  });

export const textarea = (value: string, oninput: (value: string) => void, props: Props = {}) =>
  h('textarea', {
    ...props,
    value,
    oninput: (e: Event) => oninput((e.target as HTMLTextAreaElement).value),
  });

const submit = (onsubmit: () => void) => (e: Event) => {
  e.preventDefault();
  onsubmit();
};

export function form(onsubmit: () => void, ...children: Child[]): HTMLElement {
  return h('form', { class: 'stack', onsubmit: submit(onsubmit) }, ...children);
}

/**
 * One box of rows, as in macOS System Settings: a title above it, and below it
 * the text that explains it. With onsubmit the box is a form.
 */
export function group(
  key: string,
  { title, footer = [], onsubmit }: { title?: string; footer?: Child[]; onsubmit?: () => void },
  ...rows: Child[]
): HTMLElement {
  return h(
    'section',
    { class: 'section', 'data-key': key },
    title !== undefined && h('h2', {}, title),
    onsubmit
      ? h('form', { class: 'box', onsubmit: submit(onsubmit) }, ...rows)
      : h('div', { class: 'box' }, ...rows),
    footer.some(Boolean) && h('div', { class: 'footer' }, ...footer),
  );
}

/** A row of a group: what it is on the left, what to do with it on the right. */
export const row = (key: string, label: Child, ...control: Child[]): HTMLElement =>
  h('div', { class: 'line', 'data-key': key }, label, h('div', { class: 'control' }, ...control));

/** A row whose control takes the room the label leaves: a field. */
export function fieldRow(
  label: UiKey,
  id: string,
  control: HTMLElement,
  { hint, onsubmit }: { hint?: string; onsubmit?: () => void } = {},
  ...after: Child[]
): HTMLElement {
  control.id = id;
  if (hint) control.setAttribute('aria-describedby', hint);
  return h(
    onsubmit ? 'form' : 'div',
    { class: 'line', 'data-key': id, onsubmit: onsubmit && submit(onsubmit) },
    h('label', { for: id }, t(label)),
    h('div', { class: 'control grow' }, control, ...after),
  );
}

/** A warning beside its icon, outside any box of its own. */
export const warning = (key: string, text: string): HTMLElement =>
  h(
    'p',
    { class: 'warning', role: 'status', 'data-key': key },
    icon('attention'),
    h('span', {}, text),
  );

export function dialog(title: string, onclose: () => void, ...children: Child[]): HTMLElement {
  return keyedDialog('dialog', title, onclose, ...children);
}

/** A dialog that may be open together with another one needs a key of its own. */
export function keyedDialog(
  key: string,
  title: string,
  onclose: () => void,
  ...children: Child[]
): HTMLElement {
  return h(
    'dialog',
    {
      'data-key': key,
      'aria-labelledby': `${key}-title`,
      oncancel: (e: Event) => {
        e.preventDefault();
        onclose();
      },
    },
    h('div', { class: 'stack' }, h('h2', { id: `${key}-title` }, title), ...children),
    // Last in the page, first to the eye: it must not take the focus a dialog
    // gives its first control.
    button('×', onclose, { class: 'dialog-x', 'aria-label': t('ui.app.close') }),
  );
}

/** A yes-or-no question before something that is hard to undo. */
export function confirmDialog(
  question: string,
  consequence: string,
  action: string,
  yes: () => void,
  no: () => void,
): HTMLElement {
  const el = dialog(
    question,
    no,
    h('p', { id: 'dialog-text', class: 'muted' }, consequence),
    h(
      'div',
      { class: 'row end' },
      button(t('ui.app.cancel'), no, { autofocus: true }),
      button(action, yes, { class: 'danger' }),
    ),
  );
  // An alert is answered with its buttons, as in macOS.
  el.querySelector('.dialog-x')?.remove();
  el.classList.add('alert');
  el.setAttribute('aria-describedby', 'dialog-text');
  return el;
}

/** A six-digit code, in two halves, large enough to compare across a room. */
export const pairingCode = (code: string): HTMLElement =>
  h('p', { class: 'pairing-code' }, `${code.slice(0, 3)} ${code.slice(3)}`);
