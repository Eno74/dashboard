import { type FormEvent, useEffect, useMemo, useState } from 'react';
import { createPortal } from 'react-dom';
import { caches } from '../lib/cache.ts';
import { cryptoMarketsOf, formatCryptoPrice, parseCryptoMarkets } from '../lib/markets.ts';
import { requestRefresh, trackRefreshTarget } from '../lib/refresh.ts';
import { useCached } from '../lib/useCached.ts';
import { CacheStatus } from './CacheStatus.tsx';
import { CardState } from './Card.tsx';
import { StockChange } from './StockChange.tsx';
import type { WidgetProps } from './types.ts';

/** Upbit tickers of the markets in this widget's config, refreshed every 10 seconds while visible. */
export function CryptoWidget({ instance, onConfigChange, headerActionsTarget }: WidgetProps) {
  const markets = cryptoMarketsOf(instance.config);
  const marketsKey = markets.join(',');
  const cached = useCached(caches.crypto);
  const [draft, setDraft] = useState<string | null>(null);
  const [draftError, setDraftError] = useState<string | null>(null);

  // One options object per market list, so the tracker sees exactly this widget's markets.
  const options = useMemo(() => ({ markets: marketsKey.split(',') }), [marketsKey]);
  useEffect(() => {
    const stop = trackRefreshTarget('crypto', options);
    void requestRefresh('crypto', options);
    return stop;
  }, [options]);

  function save(event: FormEvent) {
    event.preventDefault();
    const parsed = parseCryptoMarkets(draft ?? '');
    if ('error' in parsed) {
      setDraftError(parsed.error);
      return;
    }
    onConfigChange({ ...instance.config, markets: parsed.markets });
    setDraft(null);
    setDraftError(null);
  }

  const editButton = (
    <button
      type="button"
      className="pill pill-quiet"
      onClick={() => {
        setDraft(draft === null ? markets.map((m) => (m.startsWith('KRW-') ? m.slice(4) : m)).join(', ') : null);
        setDraftError(null);
      }}
    >
      {draft === null ? '편집' : '닫기'}
    </button>
  );

  const tickerOf = new Map((cached.data ?? []).map((t) => [t.market, t]));

  return (
    <div className="crypto-widget">
      {headerActionsTarget ? createPortal(editButton, headerActionsTarget) : editButton}
      {draft !== null && (
        <form className="crypto-widget-form" onSubmit={save}>
          <label>
            마켓 (쉼표로 구분, 원화 마켓은 기호만)
            <input value={draft} onChange={(e) => setDraft(e.target.value)} placeholder="BTC, ETH, BTC-XRP" />
          </label>
          {draftError !== null && <p className="cache-error" role="alert">{draftError}</p>}
          <div className="actions">
            <button type="submit" className="pill pill-primary">저장</button>
          </div>
        </form>
      )}
      <CacheStatus cached={cached} label="업비트 시세" />
      {cached.data === null && cached.error === null && <CardState kind="empty">아직 자료를 가져오지 않았습니다.</CardState>}
      {cached.data !== null && (
        <ul className="crypto-widget-list">
          {markets.map((market) => {
            const ticker = tickerOf.get(market);
            const label = market.startsWith('KRW-') ? market.slice(4) : market;
            return (
              <li key={market} className="crypto-widget-row">
                <span className="crypto-widget-name" title={market}>{label}</span>
                <span>{ticker ? formatCryptoPrice(ticker.price, market) : '—'}</span>
                <span className="crypto-widget-rate">
                  {ticker ? <StockChange change={ticker.change} rate={ticker.changeRate} /> : <span className="stock-flat">—</span>}
                </span>
              </li>
            );
          })}
        </ul>
      )}
    </div>
  );
}
