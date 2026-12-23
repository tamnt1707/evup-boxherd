/* Text to paste elsewhere, and the button that puts it on the clipboard. */
import { h, type Child } from './dom';
import { t, type UiKey } from './i18n';
import type { App } from './view';
import { button } from './widgets';

export class Copier {
  /** The text last put on the clipboard, so that only its button says so. */
  private last = '';

  constructor(private readonly app: App) {}

  reset(): void {
    this.last = '';
  }

  async copy(text: string): Promise<void> {
    try {
      await navigator.clipboard.writeText(text);
      this.last = text;
    } catch {
      // Without clipboard access the text stays selectable.
    }
    this.app.render();
  }

  button(text: string, label: UiKey = 'ui.app.copy'): Child {
    return button(t(this.last === text ? 'ui.app.copied' : label), () => void this.copy(text));
  }

  /** Code in a row of its own. */
  row(key: string, text: string): HTMLElement {
    return h(
      'div',
      { class: 'line code', 'data-key': key },
      h('pre', { class: 'command' }, text),
      this.button(text),
    );
  }
}
