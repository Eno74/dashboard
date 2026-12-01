import { formatRate, toneOf } from '../lib/markets.ts';

/** Rate of change colored by Korean convention (up red, down blue); the tone falls back to `change` without a rate. */
export function StockChange({ change, rate }: { change: number | null; rate: number | null }) {
  return <span className={`stock-${toneOf(rate ?? change)}`}>{formatRate(rate)}</span>;
}
