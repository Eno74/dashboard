import { type MouseEvent, useEffect, useRef } from 'react';
import { createPortal } from 'react-dom';
import { caches } from '../lib/cache.ts';
import type { MarketIndexCode } from '../stocks/model.ts';
import { diveIntoWidget } from '../space/portalTransition.ts';
import { requestRefresh, trackRefreshTarget } from '../lib/refresh.ts';
import { STOCKS_HASH } from '../lib/route.ts';
import { formatIndex, formatPrice, formatRate, portfolioTotals } from '../stocks/stocks.ts';
import { useCached } from '../lib/useCached.ts';
import { CacheStatus } from './CacheStatus.tsx';
import { CardState } from './Card.tsx';
import { StockChange } from './StockChange.tsx';
import type { WidgetProps } from './types.ts';

const WIDGET_INDICES: readonly MarketIndexCode[] = ['KOSPI', 'KOSDAQ', 'SPX', 'COMP'];
const INTERACTIVE = 'button, a, input, select, textarea, label';

/** Watchlist, indices and portfolio summary; double-click opens the stocks page. */
export function StocksWidget({ headerActionsTarget }: WidgetProps) {
  const watchlist = useCached(caches.stocksWatchlist);
  const quotes = useCached(caches.stocksQuotes);
  const indices = useCached(caches.stocksIndices);
  const portfolio = useCached(caches.stocksPortfolio);

  useEffect(() => {
    const stopMarket = trackRefreshTarget('stocksMarket', {});
    const stopPortfolio = trackRefreshTarget('stocksPortfolio', {});
    void requestRefresh('stocksMarket');
    void requestRefresh('stocksPortfolio');
    return () => {
      stopMarket();
      stopPortfolio();
    };
  }, []);

  const diving = useRef<AbortController | null>(null);
  useEffect(() => () => diving.current?.abort(), []);

  function open(event: MouseEvent<HTMLElement>, fromButton = false) {
    if (!fromButton && event.target instanceof Element && event.target.closest(INTERACTIVE)) return;
    const frame = event.currentTarget.closest<HTMLElement>('.widget-frame');
    if (!frame || diving.current) return;
    const controller = new AbortController();
    diving.current = controller;
    void diveIntoWidget(frame, STOCKS_HASH, controller.signal).finally(() => {
      if (diving.current === controller) diving.current = null;
    });
  }

  const openButton = (
    <button
      type="button"
      className="stocks-widget-open"
      aria-label="주식 화면 열기"
      title="주식 화면 열기 (위젯 더블클릭)"
      onClick={(event) => open(event, true)}
    >
      <svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="1.7" aria-hidden="true">
        <path d="M14 4h6v6M20 4l-7 7M10 20H4v-6M4 20l7-7" />
      </svg>
    </button>
  );

  const holdingsCount = portfolio.data?.accounts.reduce((n, a) => n + a.holdings.length, 0) ?? 0;
  const totals = portfolio.data !== null && holdingsCount > 0 ? portfolioTotals(portfolio.data) : null;
  const quoteOf = new Map((quotes.data ?? []).map((q) => [q.symbol, q]));
  const symbols = watchlist.data;

  return (
    // biome-ignore lint/a11y/noStaticElementInteractions: double-click is a mouse shortcut for the header open button
    <div className="stocks-widget" onDoubleClick={(event) => open(event)}>
      {headerActionsTarget ? createPortal(openButton, headerActionsTarget) : openButton}
      {totals !== null && (
        <p className="stocks-widget-summary">
          <span>총 평가 {formatPrice(totals.value, 'KRW')}</span>{' '}
          <StockChange change={totals.profit} rate={totals.rate} currency="KRW" />
          {totals.excludedUsd && <small className="stocks-widget-note"> 달러 보유분 제외</small>}
        </p>
      )}
      {indices.data !== null && (
        <ul className="stocks-widget-indices">
          {WIDGET_INDICES.map((code) => {
            const index = indices.data?.find((i) => i.code === code);
            if (index === undefined) return null;
            const ok = index.error === null && index.value !== null;
            return (
              <li key={code} className="stocks-widget-index">
                <span className="stocks-widget-index-name">{index.name}</span>
                {ok && index.value !== null ? (
                  <>
                    <span>{formatIndex(index.value)}</span>
                    <StockChange change={index.change} rate={index.changeRate} />
                  </>
                ) : (
                  <span className="stock-flat">—</span>
                )}
              </li>
            );
          })}
        </ul>
      )}
      {watchlist.error !== null && quotes.data === null && <CacheStatus cached={watchlist} label="관심 종목" />}
      <CacheStatus cached={quotes} label="주식 시세" />
      {symbols === null && quotes.data === null && quotes.error === null && watchlist.error === null && (
        <CardState kind="empty">아직 자료를 가져오지 않았습니다.</CardState>
      )}
      {symbols !== null && symbols.length === 0 && (
        <CardState kind="empty">관심 종목이 없습니다. 위젯을 더블클릭해 주식 화면에서 추가하세요.</CardState>
      )}
      {symbols !== null && symbols.length > 0 && (
        <ul className="stocks-widget-list">
          {symbols.map((symbol) => {
            const quote = quoteOf.get(symbol);
            return (
              <li key={symbol} className="stocks-widget-row">
                <span className="stocks-widget-name" title={quote?.name ?? symbol}>{quote?.name ?? symbol}</span>
                <span className="stocks-widget-price">{quote ? formatPrice(quote.price, quote.currency) : '—'}</span>
                <span className="stocks-widget-rate">
                  {quote ? <StockChange change={quote.change} rate={quote.changeRate} /> : <span className="stock-flat">{formatRate(null)}</span>}
                </span>
              </li>
            );
          })}
        </ul>
      )}
    </div>
  );
}
