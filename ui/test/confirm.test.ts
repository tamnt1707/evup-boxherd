// @vitest-environment jsdom
import { beforeAll, describe, expect, it, vi } from 'vitest';
import en from '../../internal/i18n/locales/en/ui.json';
import { setCatalog } from '../src/lib/i18n';
import { h } from '../src/lib/dom';
import { confirmDialog, dialog } from '../src/lib/widgets';

beforeAll(() => setCatalog('en', en));

describe('a question before something hard to undo', () => {
  it('says what will happen and keeps the safe button first and focused', () => {
    const el = confirmDialog('Remove box?', 'Keys are removed.', 'Remove box', vi.fn(), vi.fn());

    expect(el.classList.contains('alert')).toBe(true);
    expect(el.querySelector('p')?.textContent).toBe('Keys are removed.');
    expect(el.getAttribute('aria-describedby')).toBe('dialog-text');
    const [cancel, action] = el.querySelectorAll('button');
    expect(cancel?.hasAttribute('autofocus')).toBe(true);
    expect(action?.textContent).toBe('Remove box');
  });
});

describe('the close button of a dialog', () => {
  it('closes, comes after the content, and is not on an alert', () => {
    const close = vi.fn();
    const el = dialog('Title', close, h('button', {}, 'Inside'));
    const buttons = [...el.querySelectorAll('button')];
    expect(buttons.map((b) => b.textContent)).toEqual(['Inside', '×']);
    buttons[1]?.click();
    expect(close).toHaveBeenCalledOnce();
    const alert = confirmDialog('Remove?', 'Gone.', 'Remove', vi.fn(), vi.fn());
    expect(alert.querySelector('.dialog-x')).toBeNull();
  });
});
