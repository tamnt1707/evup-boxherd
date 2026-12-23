import type { Role } from './types';

export type Route =
  | { page: 'welcome' | 'machines' | 'connect' | 'settings' }
  // "to" opens the new-job form with that target chosen.
  | { page: 'jobs'; to?: string }
  | { page: 'machine' | 'job'; name: string };

export function parseRoute(hash: string): Route {
  const [path = '', query] = hash.replace(/^#\/?/, '').split('?');
  const [page = '', name] = path.split('/');
  if (page === 'machines' && name) return { page: 'machine', name: decodeURIComponent(name) };
  if (page === 'jobs' && name) return { page: 'job', name: decodeURIComponent(name) };
  if (page === 'jobs') {
    const to = new URLSearchParams(query).get('to');
    return to ? { page, to } : { page };
  }
  if (page === 'machines' || page === 'connect' || page === 'settings') return { page };
  return { page: 'welcome' };
}

/** Sends a route that does not fit this machine's role to one that does. */
export function guardRoute(route: Route, role: Role): Route {
  if (route.page === 'settings') return route;
  if (role === 'host')
    return route.page === 'welcome' || route.page === 'connect' ? { page: 'machines' } : route;
  if (role === 'client') return { page: 'connect' };
  return route.page === 'connect' ? route : { page: 'welcome' };
}

/** Which screen a route belongs to: a list and its details are one screen. */
export const section = (route: Route): string =>
  route.page === 'machine' ? 'machines' : route.page === 'job' ? 'jobs' : route.page;

/**
 * Which item of a list is open. The address decides; without one, the item
 * already open stays, so the list reordering does not move the reader.
 */
export function pick(
  names: string[],
  wanted: string | undefined,
  current: string | undefined,
): string | undefined {
  if (wanted !== undefined) return wanted;
  return current !== undefined && names.includes(current) ? current : names[0];
}
