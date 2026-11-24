import { useEffect, useState } from 'react';
import { nextHackathonTickMs } from './hackathons.ts';
import type { Hackathon } from './model.ts';

/**
 * Current time for a contest listing, resampled at the next moment an item ends or a D-day label changes,
 * and whenever the page becomes visible again (timers do not run while the device sleeps).
 */
export function useNow(items: readonly Hackathon[]): number {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    const timer = setTimeout(() => setNow(Date.now()), nextHackathonTickMs(items, now));
    return () => clearTimeout(timer);
  }, [items, now]);
  useEffect(() => {
    const onVisible = () => { if (document.visibilityState === 'visible') setNow(Date.now()); };
    document.addEventListener('visibilitychange', onVisible);
    return () => document.removeEventListener('visibilitychange', onVisible);
  }, []);
  return now;
}
