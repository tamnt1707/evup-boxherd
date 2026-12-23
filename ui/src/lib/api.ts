import type { ApiError } from './types';

export class RequestError extends Error {
  constructor(
    readonly detail: ApiError,
    readonly status: number,
  ) {
    super(detail.code);
  }
}

const KEY = 'boxherd-token';

/**
 * Takes the session token from the address bar, where "boxherd ui" put it, and
 * keeps it for this tab only. Reports whether the address carried one.
 */
export function takeToken(
  location: Location,
  history: History,
  storage: Storage = sessionStorage,
): boolean {
  const match = /^#token=([\w-]+)$/.exec(location.hash);
  if (!match?.[1]) return false;
  storage.setItem(KEY, match[1]);
  history.replaceState(null, '', location.pathname + '#/');
  return true;
}

export async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = {
    Authorization: `Bearer ${sessionStorage.getItem(KEY) ?? ''}`,
  };
  const init: RequestInit = { method, headers };
  if (body !== undefined) {
    headers['Content-Type'] = 'application/json';
    init.body = JSON.stringify(body);
  }
  let response: Response;
  let data: unknown;
  try {
    response = await fetch(path, init);
    data = await response.json();
  } catch {
    throw new RequestError({ code: 'server_gone' }, 0);
  }
  if (!response.ok) {
    const error = (data as { error?: ApiError }).error ?? { code: 'internal' };
    throw new RequestError(error, response.status);
  }
  return data as T;
}

export const get = <T>(path: string) => request<T>('GET', path);
export const post = <T>(path: string, body?: unknown) => request<T>('POST', path, body);
export const put = <T>(path: string, body: unknown) => request<T>('PUT', path, body);
export const patch = <T>(path: string, body: unknown) => request<T>('PATCH', path, body);
export const del = <T>(path: string) => request<T>('DELETE', path);

export const segment = encodeURIComponent;

export function toApiError(error: unknown): ApiError {
  if (error instanceof RequestError) return error.detail;
  return { code: 'internal', args: { detail: String(error) } };
}
