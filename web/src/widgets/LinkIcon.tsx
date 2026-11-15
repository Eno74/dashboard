import { useState } from 'react';

/** Tries direct icons first, then Google's domain-only favicon lookup for public sites. */
export function LinkIcon({ url, title }: { url: string; title: string }) {
  const [attempt, setAttempt] = useState(0);
  const site = new URL(url);
  const hostname = site.hostname;
  const publicDomain = hostname.includes('.') && !/^[\d.]+$/.test(hostname)
    && !hostname.includes(':') && !hostname.endsWith('.local') && !hostname.endsWith('.localhost')
    && !hostname.endsWith('.ts.net') && !hostname.endsWith('.internal');
  // Largest first: apple-touch-icon is 180px; Google's lookup serves the site's
  // biggest declared icon up to sz; /favicon.ico is often only 16-32px.
  const icons = [
    new URL('/apple-touch-icon.png', site).href,
    ...(publicDomain ? [`https://www.google.com/s2/favicons?domain=${encodeURIComponent(hostname)}&sz=128`] : []),
    new URL('/favicon.ico', site).href,
  ];
  const icon = icons[attempt];
  return (
    <span className="link-icon" aria-hidden="true">
      {icon === undefined ? title.trim().slice(0, 1).toUpperCase() : (
        <img src={icon} alt="" width="32" height="32" loading="lazy" referrerPolicy="no-referrer" onError={() => setAttempt((value) => value + 1)} />
      )}
    </span>
  );
}
