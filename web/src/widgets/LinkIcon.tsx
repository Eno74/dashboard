import { useState } from 'react';

/**
 * The link's custom icon when it has one, else direct site icons first, then
 * Google's domain-only favicon lookup for public sites; the title's first letter
 * when none loads. Give it a key of url and icon so a change starts over.
 */
export function LinkIcon({ url, title, icon }: { url: string; title: string; icon?: string }) {
  const [attempt, setAttempt] = useState(0);
  const icons = icon ? [icon, ...siteIcons(url)] : siteIcons(url);
  const current = icons[attempt];
  return (
    <span className="link-icon" aria-hidden="true">
      {current === undefined ? title.trim().slice(0, 1).toUpperCase() : (
        <img src={current} alt="" width="32" height="32" loading="lazy" referrerPolicy="no-referrer" onError={() => setAttempt((value) => value + 1)} />
      )}
    </span>
  );
}

function siteIcons(url: string): string[] {
  let site: URL;
  try {
    site = new URL(url);
  } catch {
    return [];
  }
  if (site.protocol !== 'https:' && site.protocol !== 'http:') return [];
  const hostname = site.hostname;
  const publicDomain = hostname.includes('.') && !/^[\d.]+$/.test(hostname)
    && !hostname.includes(':') && !hostname.endsWith('.local') && !hostname.endsWith('.localhost')
    && !hostname.endsWith('.ts.net') && !hostname.endsWith('.internal');
  // Largest first: apple-touch-icon is 180px; Google's lookup serves the site's
  // biggest declared icon up to sz; /favicon.ico is often only 16-32px.
  return [
    new URL('/apple-touch-icon.png', site).href,
    ...(publicDomain ? [`https://www.google.com/s2/favicons?domain=${encodeURIComponent(hostname)}&sz=128`] : []),
    new URL('/favicon.ico', site).href,
  ];
}
