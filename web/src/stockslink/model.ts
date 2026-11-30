// The separate stocks service the dashboard hands the stocks feature to (internal/stockslink).

/** GET /api/stocks-link. `url` is the service's origin; null keeps this dashboard's own stocks pages. */
export interface StocksLink {
  url: string | null;
}

/** Market weather of the summary; null when the service has none. */
export type SummaryWeather = 'clear' | 'partly' | 'rain';

/** One watchlist symbol of the summary. `changeRate` is in percent (1.71 = +1.71%); unknown values are null, never 0. */
export interface StocksSummaryItem {
  symbol: string;
  /** May equal the symbol while the service has no quote source. */
  name: string;
  currency: 'KRW' | 'USD';
  price: number | null;
  changeRate: number | null;
  /** Five-step grade −2…2; null before the first grade. */
  grade: number | null;
}

/**
 * GET /api/stocks-summary (stocks owner only): the service's summary, the owner's first 20 watchlist
 * symbols in order. `asOf` is the service's ISO 8601 time of the newest figure; null without one.
 */
export interface StocksSummary {
  asOf: string | null;
  weather: SummaryWeather | null;
  items: StocksSummaryItem[];
}
