import { type MouseEvent, useEffect, useRef } from 'react';
import { createPortal } from 'react-dom';
import { caches } from '../lib/cache.ts';
import type { MarketIndexCode } from '../stocks/model.ts';
import { diveIntoWidget } from '../space/portalTransition.ts';
import { requestRefresh, trackRefreshTarget } from '../lib/refresh.ts';
import { STOCKS_HASH } from '../lib/route.ts';
import { formatIndex, formatPrice, formatRate } from '../stocks/stocks.ts';
import { liveLabelOf, useLive, useLiveSymbols, withLiveTick } from '../stocks/live.ts';
import { useCached } from '../lib/useCached.ts';
import { CacheStatus } from './CacheStatus.tsx';
import { CardState } from './Card.tsx';
import { FlashPrice, LiveLabel, StockChange } from './StockChange.tsx';
import { StocksSummaryCard } from './StocksSummaryCard.tsx';
import type { WidgetProps } from './types.ts';

const WIDGET_INDICES: readonly MarketIndexCode[] = ['KOSPI', 'KOSDAQ', 'SPX', 'COMP'];
const INTERACTIVE = 'button, a, input, select, textarea, label';

/**
 * The stocks widget: the stocks service's summary card once the service took over, else this
 * dashboard's own watchlist. Until the hand-off is known it shows neither, so neither calls the other's API.
 */
export function StocksWidget(props: WidgetProps) {
  const link = useCached(caches.stocksLink);

  useEffect(() => {
    const stop = trackRefreshTarget('stocksLink', {});
    void requestRefresh('stocksLink');
    return stop;
  }, []);

  const url = link.data?.url ?? null;
  if (url !== null) return <StocksSummaryCard url={url} headerActionsTarget={props.headerActionsTarget} />;
  // An unreachable server on the first load keeps this dashboard's own widget and its cached data.
  if (link.data === null && link.error === null) return <CardState kind="loading">불러오는 중입니다.</CardState>;
  return <OwnStocksWidget {...props} />;
}

/** Watchlist and indices; double-click opens the stocks page. */
function OwnStocksWidget({ headerActionsTarget }: WidgetProps) {
  const watchlist = useCached(caches.stocksWatchlist);
  const quotes = useCached(caches.stocksQuotes);
  const indices = useCached(caches.stocksIndices);

  useEffect(() => {
    const stop = trackRefreshTarget('stocksMarket', {});
    void requestRefresh('stocksMarket');
    return stop;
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

  const quoteOf = new Map((quotes.data ?? []).map((q) => [q.symbol, q]));
  const symbols = watchlist.data;
  useLiveSymbols(symbols ?? []);
  const live = useLive();
  const now = Date.now();

  return (
    // biome-ignore lint/a11y/noStaticElementInteractions: double-click is a mouse shortcut for the header open button
    <div className="stocks-widget" onDoubleClick={(event) => open(event)}>
      {headerActionsTarget ? createPortal(openButton, headerActionsTarget) : openButton}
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
            const cached = quoteOf.get(symbol);
            const quote = cached && withLiveTick(cached, live.ticks.get(symbol));
            // Only a late feed is labeled here; the stocks page shows every mode.
            const delayed = live.status?.symbols[symbol] === 'delayed';
            return (
              <li key={symbol} className="stocks-widget-row">
                <span className="stocks-widget-name" title={quote?.name ?? symbol}>
                  {quote?.name ?? symbol} {delayed && <LiveLabel label={liveLabelOf(live, symbol, now)} />}
                </span>
                <span className="stocks-widget-price">
                  <FlashPrice value={quote?.price ?? null}>{quote ? formatPrice(quote.price, quote.currency) : '—'}</FlashPrice>
                </span>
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
