import { BAD_SHAPE, JSON_HEADERS, readJson, ServerError, TIMEOUT_MS } from '../lib/api.ts';

/** Google result URL with a safely encoded query. */
export function searchUrl(query: string): string {
  const target = new URL('https://www.google.com/search');
  target.searchParams.set('q', query);
  return target.toString();
}

/**
 * GET /api/search/suggest?q=: Google autocomplete for the search box. Unlike `request`, a
 * failure is not reported to the server-reach tracker: an offline start screen just gets no suggestions.
 */
export async function getSearchSuggestions(query: string, signal: AbortSignal): Promise<string[]> {
  const response = await fetch(`/api/search/suggest?q=${encodeURIComponent(query)}`, {
    headers: JSON_HEADERS,
    credentials: 'same-origin',
    signal: AbortSignal.any([signal, AbortSignal.timeout(TIMEOUT_MS)]),
  });
  if (!response.ok) throw new ServerError(response.status);
  const body = await readJson(response);
  if (!Array.isArray(body) || !body.every((s) => typeof s === 'string')) throw new Error(BAD_SHAPE);
  return body;
}
