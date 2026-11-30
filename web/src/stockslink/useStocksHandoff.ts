import { useEffect, useState } from 'react';
import { caches } from '../lib/cache.ts';
import { requestRefresh } from '../lib/refresh.ts';
import { stocksServiceHref, useShownHash } from '../lib/route.ts';
import { useActiveAccount } from '../lib/session.ts';
import { useCached } from '../lib/useCached.ts';

/**
 * Moves a #/stocks address (a bookmark, a typed address, the back button) to the same page of the
 * stocks service once the service took over, replacing this history entry so back does not return
 * here. True while it leaves or still asks the server where stocks live: the caller then shows
 * nothing instead of this dashboard's own stocks page. A failed check keeps the own page.
 */
export function useStocksHandoff(): boolean {
  const link = useCached(caches.stocksLink);
  const hash = useShownHash();
  const { session } = useActiveAccount();
  const [checked, setChecked] = useState(false);
  const ready = session.kind !== 'checking';
  const url = link.data?.url ?? null;

  // Asked on every visit even with a cached answer, so turning the switch on or off reaches open tabs.
  useEffect(() => {
    if (!ready) return;
    let live = true;
    void requestRefresh('stocksLink').finally(() => {
      if (live) setChecked(true);
    });
    return () => {
      live = false;
    };
  }, [ready]);

  useEffect(() => {
    if (url !== null) location.replace(stocksServiceHref(url, hash));
  }, [url, hash]);

  return url !== null || (link.data === null && !checked);
}
