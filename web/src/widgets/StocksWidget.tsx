import { useEffect } from 'react';
import { createPortal } from 'react-dom';
import { caches } from '../lib/cache.ts';
import { requestRefresh, trackRefreshTarget } from '../lib/refresh.ts';
import { formatPrice, toneOf } from '../lib/markets.ts';
import { stocksServicePage } from '../lib/route.ts';
import { SUMMARY_NOT_OWNER } from '../stockslink/api.ts';
import type { SummaryWeather } from '../stockslink/model.ts';
import { useCached } from '../lib/useCached.ts';
import { CacheStatus, formatTime } from './CacheStatus.tsx';
import { CardState } from './Card.tsx';
import { StockChange } from './StockChange.tsx';
import type { WidgetProps } from './types.ts';

const WEATHER: Readonly<Record<SummaryWeather, { label: string; icon: string }>> = {
  clear: { label: '맑음', icon: '☀️' },
  partly: { label: '구름 조금', icon: '⛅' },
  rain: { label: '비', icon: '🌧️' },
};

/** +2, 0, −1 as the stocks pages write the five-step grade. */
function gradeText(grade: number): string {
  return grade > 0 ? `+${grade}` : grade < 0 ? `−${-grade}` : '0';
}

/**
 * The stocks widget: the owner's watchlist summary that this page's server fetched from the stocks
 * service, and links into the service in the same tab. The links stay when the summary cannot be
 * shown (another account, the service down).
 */
export function StocksWidget({ headerActionsTarget }: WidgetProps) {
  const link = useCached(caches.stocksLink);

  useEffect(() => {
    const stops = [trackRefreshTarget('stocksLink', {}), trackRefreshTarget('stocksSummary', {})];
    void requestRefresh('stocksLink');
    void requestRefresh('stocksSummary');
    return () => {
      for (const stop of stops) stop();
    };
  }, []);

  const url = link.data?.url ?? null;
  if (url !== null) return <StocksSummary url={url} headerActionsTarget={headerActionsTarget} />;
  if (link.error !== null) return <CardState kind="error">{link.error.message}</CardState>;
  return <CardState kind="loading">불러오는 중입니다.</CardState>;
}

function StocksSummary({ url, headerActionsTarget }: { url: string; headerActionsTarget?: HTMLElement | null }) {
  const summary = useCached(caches.stocksSummary);
  const home = stocksServicePage(url);
  const openLink = (
    <a className="stocks-widget-open" href={home} title="주식 서비스 열기">
      <span className="sr-only">주식 서비스 열기</span>
      <svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="1.7" aria-hidden="true">
        <path d="M14 4h6v6M20 4l-7 7M10 20H4v-6M4 20l7-7" />
      </svg>
    </a>
  );
  const notOwner = summary.error?.message === SUMMARY_NOT_OWNER;
  // A refused account shows no figures, not even ones cached before the refusal.
  const data = notOwner ? null : summary.data;
  const weather = data?.weather ? WEATHER[data.weather] : null;

  return (
    <div className="stocks-widget">
      {headerActionsTarget ? createPortal(openLink, headerActionsTarget) : openLink}
      {weather !== null && (
        <p className="stocks-widget-weather">
          시장 날씨 <span aria-hidden="true">{weather.icon}</span> {weather.label}
        </p>
      )}
      {notOwner && <CardState kind="empty">{SUMMARY_NOT_OWNER}</CardState>}
      {!notOwner && data === null && summary.error !== null && <CardState kind="error">{summary.error.message}</CardState>}
      {data !== null && <CacheStatus cached={summary} label="요약 자료" />}
      {data === null && summary.error === null && <CardState kind="loading">요약을 불러오는 중입니다.</CardState>}
      {data !== null && data.items.length === 0 && (
        <CardState kind="empty">관심 종목이 없습니다. 주식 서비스에서 추가하세요.</CardState>
      )}
      {data !== null && data.items.length > 0 && (
        <ul className="stocks-widget-list">
          {data.items.map((item) => (
            <li key={item.symbol}>
              <a className="stocks-widget-link" href={stocksServicePage(url, item.symbol)}>
                <span className="stocks-widget-name" title={item.name || item.symbol}>{item.name || item.symbol}</span>
                <span className="stocks-widget-price">{item.price === null ? '—' : formatPrice(item.price, item.currency)}</span>
                <span className="stocks-widget-rate"><StockChange change={null} rate={item.changeRate} /></span>
                <span
                  className={`stocks-widget-grade stock-${toneOf(item.grade)}`}
                  title={item.grade === null ? '등급 없음' : `등급 ${gradeText(item.grade)} (−2…+2)`}
                >
                  {item.grade === null ? '—' : gradeText(item.grade)}
                </span>
              </a>
            </li>
          ))}
        </ul>
      )}
      {data !== null && (
        <p className="stocks-widget-source">
          출처 {new URL(url).host}{data.asOf !== null && ` · ${formatTime(Date.parse(data.asOf))} 기준`}
        </p>
      )}
      {data === null && summary.error !== null && (
        <a className="pill pill-quiet stocks-widget-service" href={home}>주식 서비스 열기</a>
      )}
    </div>
  );
}
