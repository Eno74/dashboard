import { useEffect } from 'react';
import { caches } from '../lib/cache.ts';
import { isWebUrl } from '../lib/links.ts';
import { requestRefresh } from '../lib/refresh.ts';
import { useCached } from '../lib/useCached.ts';
import { CacheStatus } from './CacheStatus.tsx';
import { LinkIcon } from './LinkIcon.tsx';

/**
 * Start-screen links. Shows the last cached list immediately; the refresh
 * request runs after the first render and a failure only adds an error line.
 */
export function LinkList() {
  const cached = useCached(caches.links);

  useEffect(() => {
    void requestRefresh('links');
  }, []);

  const links = (cached.data ?? []).filter((link) => isWebUrl(link.url));

  return (
    <nav className="links" aria-label="링크">
      {links.length > 0 && (
        <ul>
          {links.map((link, index) => (
            // biome-ignore lint/suspicious/noArrayIndexKey: the list is replaced as a whole and has no id
            <li key={`${index}:${link.url}`}>
              <a href={link.url} rel="noopener noreferrer">
                <LinkIcon key={link.url} url={link.url} title={link.title} />
                <span className="link-title">{link.title}</span>
              </a>
            </li>
          ))}
        </ul>
      )}
      <CacheStatus cached={cached} />
    </nav>
  );
}
