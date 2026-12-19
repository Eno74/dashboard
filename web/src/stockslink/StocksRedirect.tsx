import { useEffect, useState } from 'react';
import { AccessPanel } from '../dashboard/AccessPanel.tsx';
import { DivePage } from '../layout/DivePage.tsx';
import { caches } from '../lib/cache.ts';
import { requestRefresh } from '../lib/refresh.ts';
import { stocksServiceHref, useShownHash } from '../lib/route.ts';
import { useActiveAccount } from '../lib/session.ts';
import { useCached } from '../lib/useCached.ts';
import { ErrorState } from '../widgets/CacheStatus.tsx';
import { Card, CardState } from '../widgets/Card.tsx';

/**
 * The #/stocks view: moves the address (a bookmark, a typed address, the back button) to the same
 * page of the stocks service, replacing this history entry so back does not return here. Shows
 * nothing while it leaves or still asks the server where the service lives; a failed check shows
 * the access check or the error instead.
 */
export function StocksRedirect() {
  const link = useCached(caches.stocksLink);
  const hash = useShownHash();
  const { session, account } = useActiveAccount();
  const [checked, setChecked] = useState(false);
  const ready = session.kind !== 'checking';
  const url = link.data?.url ?? null;

  // Asked on every visit even with a cached answer, so a changed address reaches open tabs.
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

  if (url !== null || !checked) return null;
  return (
    <DivePage className="stocks-redirect-page" bar={<h1>주식</h1>}>
      {account === null ? (
        <AccessPanel session={session} />
      ) : (
        <Card title="주식 서비스">
          {link.error === null
            ? <CardState kind="error">주식 서비스 주소를 가져오지 못했습니다.</CardState>
            : <ErrorState error={link.error} />}
        </Card>
      )}
    </DivePage>
  );
}
