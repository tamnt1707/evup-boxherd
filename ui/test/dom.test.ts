// @vitest-environment jsdom
import { describe, expect, it, vi } from 'vitest';
import { h, morph } from '../src/lib/dom';

const mount = (...nodes: Node[]) => {
  const root = document.createElement('div');
  document.body.replaceChildren(root);
  morph(root, nodes);
  return root;
};

describe('h', () => {
  it('adds data as text, never as markup', () => {
    const el = h('p', {}, '<img src=x onerror=alert(1)>');
    expect(el.children).toHaveLength(0);
    expect(el.textContent).toBe('<img src=x onerror=alert(1)>');
  });
});

describe('morph', () => {
  it('keeps the focused input and what was typed into it', () => {
    const view = (value: string, label: string) =>
      h('form', {}, h('label', {}, label), h('input', { value }));
    const root = mount(view('', 'a'));
    const field = root.querySelector('input');
    field?.focus();
    if (field) field.value = 'Tiếng Việt';
    morph(root, [view('Tiếng Việt', 'b')]);
    expect(root.querySelector('input')).toBe(field);
    expect(document.activeElement).toBe(field);
    expect(field?.value).toBe('Tiếng Việt');
    expect(root.querySelector('label')?.textContent).toBe('b');
  });

  it('moves keyed rows instead of rewriting them', () => {
    const list = (...keys: string[]) =>
      h(
        'ul',
        {},
        keys.map((k) => h('li', { 'data-key': k }, k)),
      );
    const root = mount(list('a', 'b'));
    const b = root.querySelector('[data-key="b"]');
    morph(root, [list('b', 'c')]);
    expect(root.querySelector('[data-key="b"]')).toBe(b);
    expect(root.textContent).toBe('bc');
  });

  it('leaves a disclosure as the user set it', () => {
    const view = () => h('details', { open: true }, h('summary', {}, 's'));
    const root = mount(view());
    root.querySelector('details')?.removeAttribute('open');
    morph(root, [view()]);
    expect(root.querySelector('details')?.hasAttribute('open')).toBe(false);
  });

  it('updates handlers and select values', () => {
    const first = vi.fn();
    const second = vi.fn();
    const view = (value: string, onclick: () => void) =>
      h(
        'div',
        {},
        h('button', { onclick }),
        h('select', { value }, h('option', { value: '1' }), h('option', { value: '2' })),
      );
    const root = mount(view('1', first));
    morph(root, [view('2', second)]);
    root.querySelector('button')?.click();
    expect(first).not.toHaveBeenCalled();
    expect(second).toHaveBeenCalledOnce();
    expect(root.querySelector('select')?.value).toBe('2');
  });
});
