/** Google result URL with a safely encoded query. */
export function searchUrl(query: string): string {
  const target = new URL('https://www.google.com/search');
  target.searchParams.set('q', query);
  return target.toString();
}
