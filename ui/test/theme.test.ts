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

type Rgb = [number, number, number];

const encode = (c: number) => (c <= 0.0031308 ? 12.92 * c : 1.055 * c ** (1 / 2.4) - 0.055);
const decode = (c: number) => (c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4);

/** "oklch(L C H / a)" as gamma-encoded sRGB and its alpha. */
function parse(value: string): [Rgb, number] {
  const match = /^oklch\(([\d.]+) ([\d.]+) ([\d.]+)(?: \/ ([\d.]+))?\)$/.exec(value);
  expect(match, value).not.toBeNull();
  const [L = 0, C = 0, H = 0, alpha = 1] = (match ?? [])
    .slice(1)
    .filter((n: string | undefined) => n !== undefined)
    .map(Number);
  const a = C * Math.cos((H * Math.PI) / 180);
  const b = C * Math.sin((H * Math.PI) / 180);
  const l = (L + 0.3963377774 * a + 0.2158037573 * b) ** 3;
  const m = (L - 0.1055613458 * a - 0.0638541728 * b) ** 3;
  const s = (L - 0.0894841775 * a - 1.291485548 * b) ** 3;
  const rgb = [
    4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s,
    -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s,
    -0.0041960863 * l - 0.7034186147 * m + 1.707614701 * s,
  ].map((c) => encode(Math.min(1, Math.max(0, c)))) as Rgb;
  return [rgb, alpha];
}

function luminance([r, g, b]: Rgb): number {
  return 0.2126 * decode(r) + 0.7152 * decode(g) + 0.0722 * decode(b);
}

/** Contrast of fg, which may be translucent, painted over bg. */
function contrast(fg: string, bg: string): number {
  const [under] = parse(bg);
  const [over, alpha] = parse(fg);
  const painted = over.map((c, i) => c * alpha + (under[i] ?? 0) * (1 - alpha)) as Rgb;
  const [hi = 0, lo = 0] = [luminance(painted), luminance(under)].sort((x, y) => y - x);
  return (hi + 0.05) / (lo + 0.05);
}

const light = tokens(':root {');
const dark = tokens(":root[data-theme='dark']");

// bg: the page, card: boxes and fields, muted: the selected row and pressed controls.
const surfaces = ['background', 'card', 'muted'];
const inks = [
  'foreground',
  'muted-foreground',
  'signal',
  'success',
  'warning',
  'info',
  'destructive',
];
const textPairs = [
  ...surfaces.flatMap((bg) => inks.map((fg) => [fg, bg])),
  ['primary-foreground', 'primary'],
] as [string, string][];

describe.each([
  ['light', light],
  ['dark', dark],
])('%s theme', (_, theme) => {
  const color = (name: string) => theme[name] ?? '';

  it.each(textPairs)('%s on %s meets WCAG AA for text', (fg, bg) => {
    expect(contrast(color(fg), color(bg))).toBeGreaterThanOrEqual(4.5);
  });

  it('keeps control borders, focus rings and meters visible', () => {
    for (const bg of ['background', 'card']) {
      expect(contrast(color('input'), color(bg))).toBeGreaterThanOrEqual(3);
      expect(contrast(color('ring'), color(bg))).toBeGreaterThanOrEqual(3);
    }
    for (const fill of ['foreground', 'warning', 'destructive'])
      expect(contrast(color(fill), color('muted'))).toBeGreaterThanOrEqual(3);
  });
});

it('uses the same dark colors when following the system', () => {
  expect(tokens(":root[data-theme='system']")).toEqual(dark);
});
