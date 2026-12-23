import type en from '../../../internal/i18n/locales/en/ui.json';
import type { ApiError, Lang } from './types';

/** Keys of the UI catalog, so that a misspelled key fails the type check. */
export type UiKey = keyof typeof en;

let catalog: Record<string, string> = {};
let language: Lang = 'en';

export function setCatalog(lang: Lang, entries: Record<string, string>): void {
  language = lang;
  catalog = entries;
}

export const currentLang = (): Lang => language;
export const locale = (): string => (language === 'vi' ? 'vi-VN' : 'en-GB');

function fill(text: string, args: Record<string, string | number>): string {
  return text.replace(/\{(\w+)\}/g, (all, name: string) =>
    name in args ? String(args[name]) : all,
  );
}

export function t(key: UiKey, args: Record<string, string | number> = {}): string {
  return fill(catalog[key] ?? key, args);
}

/**
 * Translates an error code from the API. UI wording wins over the wording the
 * command line uses for the same code.
 */
export function errorText(error: ApiError): string {
  const text = catalog[`ui.err.${error.code}`] ?? catalog[`err.${error.code}`];
  if (text === undefined) return t('ui.err.generic', { code: error.code });
  return fill(text, error.args ?? {});
}
