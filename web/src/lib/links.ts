import type { Link } from './model.ts';

/** True for absolute http(s) URLs; other schemes are never rendered as links. */
export function isWebUrl(value: string): boolean {
  try {
    const { protocol } = new URL(value);
    return protocol === 'https:' || protocol === 'http:';
  } catch {
    return false;
  }
}

/** Trims every entry. Returns an error message for the first invalid one, otherwise the trimmed list. */
export function validateLinks(links: Link[]): { links: Link[] } | { error: string } {
  const cleaned: Link[] = [];
  for (const [index, link] of links.entries()) {
    const title = link.title.trim();
    const url = link.url.trim();
    if (title === '') return { error: `${index + 1}번째 링크의 이름이 비어 있습니다.` };
    if (!isWebUrl(url)) return { error: `${index + 1}번째 링크의 주소는 http(s)://로 시작하는 올바른 URL이어야 합니다.` };
    const { home, monitor } = link;
    cleaned.push(link.icon === undefined ? { title, url, home, monitor } : { title, url, home, icon: link.icon, monitor });
  }
  return { links: cleaned };
}

/** The list with the item at from moved to index to. */
export function moveItem<T>(items: readonly T[], from: number, to: number): T[] {
  const next = [...items];
  const [moved] = next.splice(from, 1);
  if (moved !== undefined) next.splice(to, 0, moved);
  return next;
}
