import type { Role } from './types';

export type Route =
  | { page: 'welcome' | 'machines' | 'jobs' | 'connect' | 'settings' }
  | { page: 'machine' | 'job'; name: string };

export function parseRoute(hash: string): Route {
  const [page = '', name] = hash.replace(/^#\/?/, '').split('/');
  if (page === 'machines' && name) return { page: 'machine', name: decodeURIComponent(name) };
  if (page === 'jobs' && name) return { page: 'job', name: decodeURIComponent(name) };
  if (page === 'machines' || page === 'jobs' || page === 'connect' || page === 'settings')
    return { page };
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
