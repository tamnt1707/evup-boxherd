/*
 * The context menu of a list row, as on macOS. It lives in the body, outside
 * what morph patches, so the polling leaves it and its focus alone.
 */
import type { Props } from './dom';
import { h } from './dom';
import { t } from './i18n';
import { button } from './widgets';

export interface MenuItem {
  label: string;
  run: () => void;
  disabled?: boolean;
  danger?: boolean;
  /** Set on a choice out of several; true marks the current one. */
  checked?: boolean;
}

export type MenuEntry = MenuItem | { group: string; items: MenuItem[] } | 'separator';

export interface RowMenu {
  /** Tells the row from every other one, for example "machine:gpu". */
  key: string;
  name: string;
  /** Read when the menu opens. */
  entries: () => MenuEntry[];
  /** Redraws the row, whose button says whether its menu is open. */
  changed: () => void;
}

/** Room left between the menu and the edge of the window. */
const EDGE = 4;

let open: { key: string; el: HTMLElement; close: (restore: boolean) => void } | undefined;

const rowOf = (key: string): HTMLElement | null =>
  document.querySelector(`[data-menu-row=${JSON.stringify(key)}]`);

export function closeMenu(restore = false): void {
  open?.close(restore);
}

/** After a render: a menu whose row is gone has nothing to act on. */
export function syncMenu(): void {
  if (open && !rowOf(open.key)) closeMenu();
}

function place(el: HTMLElement, x: number, y: number): void {
  const { width, height } = el.getBoundingClientRect();
  const fit = (at: number, size: number, room: number) =>
    Math.max(EDGE, Math.min(at, room - size - EDGE));
  el.style.left = `${fit(x, width, window.innerWidth)}px`;
  el.style.top = `${fit(y, height, window.innerHeight)}px`;
}

function openMenu(menu: RowMenu, x: number, y: number): void {
  closeMenu();

  const enabled = () =>
    [...el.querySelectorAll<HTMLElement>('[role^="menuitem"]')].filter(
      (item) => item.getAttribute('aria-disabled') !== 'true',
    );

  const itemOf = ({ label, run, disabled, danger, checked }: MenuItem): HTMLElement => {
    const el = button(
      label,
      () => {
        if (disabled) return;
        closeMenu(true);
        run();
      },
      {
        role: checked === undefined ? 'menuitem' : 'menuitemradio',
        tabindex: -1,
        class: danger ? 'danger' : false,
        'aria-checked': checked === undefined ? false : String(checked),
        'aria-disabled': disabled ? 'true' : false,
      },
    );
    // As on macOS, the pointer and the keys move the same highlight.
    el.onpointerenter = () => {
      if (!disabled) el.focus();
    };
    return el;
  };

  const el = h(
    'div',
    {
      class: 'menu',
      role: 'menu',
      tabindex: -1,
      'aria-label': t('ui.menu.actions', { name: menu.name }),
    },
    menu.entries().map((entry) => {
      if (entry === 'separator') return h('div', { role: 'separator' });
      if ('items' in entry)
        return h(
          'div',
          { role: 'group', 'aria-label': entry.group },
          h('div', { class: 'menu-title', 'aria-hidden': 'true' }, entry.group),
          entry.items.map(itemOf),
        );
      return itemOf(entry);
    }),
  );

  const move = (to: (at: number, count: number) => number) => {
    const all = enabled();
    const at = all.indexOf(document.activeElement as HTMLElement);
    all[(to(at, all.length) + all.length) % all.length]?.focus();
  };

  el.onkeydown = (event) => {
    const keys: Record<string, () => void> = {
      ArrowDown: () => move((at) => at + 1),
      ArrowUp: () => move((at, count) => (at < 0 ? count - 1 : at - 1)),
      Home: () => move(() => 0),
      End: () => move((_, count) => count - 1),
      Enter: () => (document.activeElement as HTMLElement).click(),
      ' ': () => (document.activeElement as HTMLElement).click(),
      Escape: () => closeMenu(true),
    };
    // Tab leaves the menu from the row it belongs to.
    if (event.key === 'Tab') closeMenu(true);
    else if (keys[event.key]) {
      event.preventDefault();
      event.stopPropagation();
      keys[event.key]?.();
    }
  };
  el.oncontextmenu = (event) => event.preventDefault();

  const inside = (target: EventTarget | null) => target instanceof Node && el.contains(target);
  const outside = (event: Event) => {
    if (inside(event.target)) return;
    // The row's own button closes the menu by its click.
    const own = event.target instanceof Element && event.target.closest('[aria-haspopup]');
    if (own && own.closest('[data-menu-row]') === rowOf(menu.key)) return;
    closeMenu();
  };
  // Only a scroll that moves the row: a conversation following its end beside
  // the list leaves the menu alone.
  const scrolled = (event: Event) => {
    const row = rowOf(menu.key);
    if (event.target instanceof Node && row && event.target.contains(row)) closeMenu();
  };
  const leave = () => closeMenu();
  document.addEventListener('pointerdown', outside, true);
  window.addEventListener('scroll', scrolled, true);
  window.addEventListener('resize', leave);
  window.addEventListener('blur', leave);
  window.addEventListener('hashchange', leave);

  open = {
    key: menu.key,
    el,
    close: (restore) => {
      open = undefined;
      document.removeEventListener('pointerdown', outside, true);
      window.removeEventListener('scroll', scrolled, true);
      window.removeEventListener('resize', leave);
      window.removeEventListener('blur', leave);
      window.removeEventListener('hashchange', leave);
      el.remove();
      if (restore) rowOf(menu.key)?.querySelector<HTMLElement>('a, input')?.focus();
      menu.changed();
    },
  };
  document.body.append(el);
  place(el, x, y);
  enabled()[0]?.focus();
  menu.changed();
}

/** Opens beside the element, for a press that has no place of its own. */
function openBeside(menu: RowMenu, el: Element): void {
  const box = el.getBoundingClientRect();
  openMenu(menu, box.left + 24, box.bottom);
}

/** What the list item of a row needs to have a menu. */
export const menuRow = (menu: RowMenu): Props => ({
  class: 'menu-row',
  'data-menu-row': menu.key,
  oncontextmenu: (event: Event) => {
    event.preventDefault();
    const { clientX, clientY } = event as MouseEvent;
    if (clientX || clientY) openMenu(menu, clientX, clientY);
    else openBeside(menu, event.currentTarget as Element);
  },
  onkeydown: (event: Event) => {
    const { key, shiftKey } = event as KeyboardEvent;
    if (key !== 'ContextMenu' && !(key === 'F10' && shiftKey)) return;
    event.preventDefault();
    openBeside(menu, event.currentTarget as Element);
  },
});

/** The "⋯" button of a row, for those who do not right-click. */
export const menuButton = (menu: RowMenu): HTMLElement => {
  const label = t('ui.menu.actions', { name: menu.name });
  const el = button('⋯', () => undefined, {
    class: 'more',
    title: label,
    'aria-label': label,
    'aria-haspopup': 'menu',
    'aria-expanded': open?.key === menu.key ? 'true' : 'false',
  });
  el.onclick = (event) => {
    if (open?.key === menu.key) closeMenu(true);
    else openBeside(menu, event.currentTarget as Element);
  };
  return el;
};

/** For a button other than "⋯": opens the menu under it, or closes it. */
export function toggleMenu(menu: RowMenu, el: Element): void {
  if (open?.key === menu.key) closeMenu(true);
  else openBeside(menu, el);
}

/** Puts a name on the clipboard. Without access to it, nothing happens. */
export function copyName(name: string): void {
  void navigator.clipboard.writeText(name).catch(() => undefined);
}
