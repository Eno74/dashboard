// Hand-off to the separate stocks service: where it lives and its summary, both through this page's
// own server (/api/stocks-link, /api/stocks-summary). The page never calls the service's API and never
// holds its token; the server passes the summary on. Errors carry only fixed text.
import { BAD_SHAPE, JSON_HEADERS, readJson, request, ServerError } from '../lib/api.ts';
import { isNumOrNull, isRecord } from '../lib/guards.ts';
import type { StocksLink, StocksSummary, StocksSummaryItem, SummaryWeather } from './model.ts';

export const SUMMARY_NOT_OWNER = '주식 요약은 주식 소유자 계정에만 보입니다.';
export const SUMMARY_NOT_CONFIGURED = '주식 요약을 가져오지 못했습니다. 대시보드 서버에 요약 토큰이 설정되지 않았습니다.';
export const SUMMARY_UNAVAILABLE = '주식 요약을 가져오지 못했습니다.';

/** An http(s) origin without path, query or fragment, as the server accepts it. */
const ORIGIN_RE = /^https?:\/\/[^/?#\s@]+$/;

export function isStocksLink(v: unknown): v is StocksLink {
  return isRecord(v) && (v.url === null || (typeof v.url === 'string' && ORIGIN_RE.test(v.url)));
}

function isWeather(v: unknown): v is SummaryWeather {
  return v === 'clear' || v === 'partly' || v === 'rain';
}

function isSummaryItem(v: unknown): v is StocksSummaryItem {
  return isRecord(v) && typeof v.symbol === 'string' && typeof v.name === 'string' &&
    (v.currency === 'KRW' || v.currency === 'USD') && isNumOrNull(v.price) && isNumOrNull(v.changeRate) &&
    (v.grade === null || (Number.isInteger(v.grade) && Math.abs(v.grade as number) <= 2));
}

export function isStocksSummary(v: unknown): v is StocksSummary {
  return isRecord(v) && (v.asOf === null || (typeof v.asOf === 'string' && !Number.isNaN(Date.parse(v.asOf)))) &&
    (v.weather === null || isWeather(v.weather)) && Array.isArray(v.items) && v.items.every(isSummaryItem);
}

export async function getStocksLink(): Promise<StocksLink> {
  const body = await readJson(await request('/api/stocks-link', { headers: JSON_HEADERS }));
  if (!isStocksLink(body)) throw new Error(BAD_SHAPE);
  return { url: body.url };
}

const SUMMARY_ERRORS: Readonly<Record<number, string>> = {
  403: SUMMARY_NOT_OWNER,
  502: SUMMARY_UNAVAILABLE,
  503: SUMMARY_NOT_CONFIGURED,
};

export async function getStocksSummary(): Promise<StocksSummary> {
  let response: Response;
  try {
    response = await request('/api/stocks-summary', { headers: JSON_HEADERS });
  } catch (error) {
    const message = error instanceof ServerError ? SUMMARY_ERRORS[error.status] : undefined;
    throw message === undefined ? error : new Error(message);
  }
  const body = await readJson(response);
  if (!isStocksSummary(body)) throw new Error(BAD_SHAPE);
  return {
    asOf: body.asOf,
    weather: body.weather,
    items: body.items.map(({ symbol, name, currency, price, changeRate, grade }) => ({ symbol, name, currency, price, changeRate, grade })),
  };
}
