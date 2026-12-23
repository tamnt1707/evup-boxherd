import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';

const css = readFileSync(join(import.meta.dirname, '..', 'src', 'styles', 'tokens.css'), 'utf8');

function tokens(selector: string): Record<string, string> {
  const start = css.indexOf(selector);
  expect(start, selector).toBeGreaterThanOrEqual(0);
  const body = css.slice(css.indexOf('{', start) + 1, css.indexOf('}', start));
  return Object.fromEntries(
    [...body.matchAll(/--([\w-]+):\s*([^;]+);/g)].map((m) => [m[1], m[2]]),
  ) as Record<string, string>;
}

function luminance(hex: string): number {
  const [r = 0, g = 0, b = 0] = [1, 3, 5].map((i) => {
    const c = parseInt(hex.slice(i, i + 2), 16) / 255;
    return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

function contrast(a: string, b: string): number {
  const [hi = 0, lo = 0] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return (hi + 0.05) / (lo + 0.05);
}

const light = tokens(':root {');
const dark = tokens(":root[data-theme='dark']");

const textPairs = [
  ...['bg', 'surface', 'surface-2'].flatMap((bg) => ['text', 'muted'].map((fg) => [fg, bg])),
  ['accent', 'surface'],
  ['accent', 'bg'],
  ['on-accent', 'accent'],
  ['danger', 'surface'],
  ['danger', 'danger-soft'],
  ...['ok', 'working', 'warn', 'danger', 'off'].map((c) => [c, `${c}-soft`]),
  ...['ok', 'working', 'warn', 'danger'].map((c) => ['text', `${c}-soft`]),
] as [string, string][];

describe.each([
  ['light', light],
  ['dark', dark],
])('%s theme', (_, theme) => {
  const color = (name: string) => theme[name] ?? '';

  it.each(textPairs)('%s on %s meets WCAG AA for text', (fg, bg) => {
    expect(contrast(color(fg), color(bg))).toBeGreaterThanOrEqual(4.5);
  });

  it('keeps control borders and meters visible', () => {
    expect(contrast(color('control-border'), color('surface'))).toBeGreaterThanOrEqual(3);
    for (const fill of ['accent', 'warn', 'danger'])
      expect(contrast(color(fill), color('surface-2'))).toBeGreaterThanOrEqual(3);
  });
});

it('uses the same dark colors when following the system', () => {
  expect(tokens(":root[data-theme='system']")).toEqual(dark);
});
