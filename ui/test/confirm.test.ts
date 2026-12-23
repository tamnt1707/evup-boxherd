// @vitest-environment jsdom
import { beforeAll, describe, expect, it, vi } from 'vitest';
import en from '../../internal/i18n/locales/en/ui.json';
import { setCatalog } from '../src/lib/i18n';
import { confirmDialog } from '../src/lib/widgets';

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
