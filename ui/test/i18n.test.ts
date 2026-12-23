import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';

const root = join(import.meta.dirname, '..');
const locales = join(root, '..', 'internal', 'i18n', 'locales');

const read = (lang: string, file: string): Record<string, string> =>
  JSON.parse(readFileSync(join(locales, lang, file), 'utf8')) as Record<string, string>;

const en = read('en', 'ui.json');
const vi = read('vi', 'ui.json');

function sources(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
    const path = join(dir, entry.name);
    return entry.isDirectory() ? sources(path) : [readFileSync(path, 'utf8')];
  });
}

const code = [
  ...sources(join(root, 'src')),
  ...['web.go', 'api.go'].map((f) => readFileSync(join(root, '..', 'internal', 'web', f), 'utf8')),
].join('\n');

const placeholders = (text: string) => [...text.matchAll(/\{\w+\}/g)].map((m) => m[0]).sort();

describe('UI catalogs', () => {
  it('has the same keys in English and Vietnamese', () => {
    expect(Object.keys(vi).sort()).toEqual(Object.keys(en).sort());
  });

  it('only has flat "ui." keys with text', () => {
    for (const [key, value] of [...Object.entries(en), ...Object.entries(vi)]) {
      expect(key).toMatch(/^ui\.[\w.]+$/);
      expect(value.trim(), key).not.toBe('');
    }
  });

  it('keeps the same placeholders in both languages', () => {
    for (const [key, value] of Object.entries(en))
      expect(placeholders(vi[key] ?? ''), key).toEqual(placeholders(value));
  });

  it('defines every key the code names', () => {
    const literal = [...code.matchAll(/['"`](ui\.[\w.]+)['"`]/g)].map((m) => m[1] ?? '');
    expect(literal.length).toBeGreaterThan(100);
    expect(literal.filter((key) => !(key in en))).toEqual([]);
  });

  it('defines keys for every value of the built keys', () => {
    const groups: Record<string, string[]> = {
      'ui.status.': ['ready', 'working', 'attention', 'offline', 'checking', 'removing'],
      'ui.state.': ['running', 'done', 'failed', 'stopped', 'lost'],
      'ui.awake.': ['off', 'jobs', 'always'],
      'ui.settings.theme_': ['system', 'light', 'dark'],
      'ui.claude.login_': ['token', 'own'],
      'ui.settings.update_': ['downloading', 'verifying', 'installing'],
      'ui.connect.stage_': [
        'connecting',
        'compare',
        'waiting_approval',
        'enabling_ssh',
        'manual_ssh',
        'verifying',
        'service',
      ],
    };
    // A new template must be listed above.
    const templates = [...code.matchAll(/`(ui\.[\w.]*)\$\{/g)].map((m) => m[1] ?? '');
    for (const prefix of templates.filter((p) => p !== 'ui.err.'))
      expect(Object.keys(groups)).toContain(prefix);
    for (const [prefix, values] of Object.entries(groups))
      for (const value of values) expect(en).toHaveProperty([prefix + value]);
  });

  it('has a translation for every error code of the web API', () => {
    const cli = read('en', 'cli.json');
    const go = [
      'web.go',
      'api.go',
      'machines.go',
      'ops.go',
      'jobs.go',
      'client.go',
      'system.go',
      'discovery.go',
    ]
      .map((f) => readFileSync(join(root, '..', 'internal', 'web', f), 'utf8'))
      .join('\n');
    const codes = [...go.matchAll(/core\.E\("(\w+)"/g)].map((m) => m[1] ?? '');
    // elevate_failed is only seen by Join, which answers with the manual step.
    const missing = codes.filter(
      (c) => c !== 'elevate_failed' && !(`ui.err.${c}` in en) && !(`err.${c}` in cli),
    );
    expect(missing).toEqual([]);
  });
});

describe('source rules', () => {
  it('keeps colors in the token file', () => {
    const css = readFileSync(join(root, 'src', 'styles', 'app.css'), 'utf8');
    expect(css).not.toMatch(/#[0-9a-f]{3,8}\b|rgba?\(|hsla?\(/i);
  });
});
