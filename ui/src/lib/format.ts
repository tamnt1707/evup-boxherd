import { locale, t } from './i18n';

export function number(value: number, digits = 0): string {
  return new Intl.NumberFormat(locale(), { maximumFractionDigits: digits }).format(value);
}

export function bytes(value: number): string {
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit++;
  }
  return `${number(value, value < 100 ? 1 : 0)} ${units[unit] ?? ''}`;
}

export function percent(part: number, whole: number): number {
  return whole > 0 ? Math.min(100, Math.max(0, (100 * part) / whole)) : 0;
}

export function duration(seconds: number): string {
  const s = Math.max(0, Math.floor(seconds));
  if (s < 60) return t('ui.duration.seconds', { s });
  if (s < 3600) return t('ui.duration.minutes', { m: Math.floor(s / 60) });
  if (s < 86400)
    return t('ui.duration.hours', { h: Math.floor(s / 3600), m: Math.floor((s % 3600) / 60) });
  return t('ui.duration.days', { d: Math.floor(s / 86400), h: Math.floor((s % 86400) / 3600) });
}

export const since = (time: string, now = Date.now()): string =>
  duration((now - Date.parse(time)) / 1000);

/** "3 minutes ago", in the current language. */
export function ago(time: string, now = Date.now()): string {
  const seconds = Math.round((Date.parse(time) - now) / 1000);
  const relative = new Intl.RelativeTimeFormat(locale(), { numeric: 'always' });
  const size = Math.abs(seconds);
  if (size < 60) return relative.format(seconds, 'second');
  if (size < 3600) return relative.format(Math.round(seconds / 60), 'minute');
  if (size < 86400) return relative.format(Math.round(seconds / 3600), 'hour');
  return relative.format(Math.round(seconds / 86400), 'day');
}

export function countdown(until: string, now = Date.now()): string {
  const s = Math.max(0, Math.ceil((Date.parse(until) - now) / 1000));
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
}

/** Milliseconds until the figure of countdown(until) changes. */
export const untilNextSecond = (until: string, now = Date.now()): number =>
  (Date.parse(until) - now) % 1000 || 1000;
