import type { Observation, Reading } from './model.ts';

export function live(row: Observation | undefined, now: number): row is Reading {
  return row !== undefined && 'resetsAt' in row && row.observedAt <= now && now < row.resetsAt && now - row.observedAt < 600_000;
}

/** The line follows the clock. The forecast uses only time covered by the observation,
 * not the time since the last poll: an unchanged reading must not imply a slowdown. */
export function pace(row: Reading, now: number) {
  const { usedPercent: used, windowMinutes, resetsAt, observedAt } = row;
  const duration = windowMinutes * 60_000;
  const start = resetsAt - duration;
  const elapsed = (now - start) / duration * 100;
  const measured = (observedAt - start) / duration * 100;
  const level = used === 100 || used - elapsed > 15 ? 'danger' : used - elapsed >= -8 ? 'warn' : 'ok';
  // This is a whole-window average, not an instantaneous rate. Avoid extrapolating
  // a just-opened window or drawing a forecast with no measured consumption.
  const forecast = measured >= 3 && used > 0 && used < 100 ? used * 100 / measured : null;
  const projected = forecast === null ? null : Math.min(100, forecast);
  const fullAt = forecast === null ? 0 : observedAt + (100 - used) * (observedAt - start) / used;
  const eta = forecast !== null && used >= 5 && fullAt > now && fullAt - now < (resetsAt - now) * 0.95 ? fullAt - now : null;
  const behind = projected !== null && measured >= 60 && used < 92 && Math.round(projected) < 85;
  return { elapsed, level, projected, eta, behind };
}

export function percent(value: number): string {
  return `${Math.round(value * 10) / 10}%`;
}

export function duration(ms: number): string {
  const minutes = Math.ceil(ms / 60_000);
  if (minutes < 60) return `${minutes}분`;
  if (minutes < 1440) return `${Math.floor(minutes / 60)}시간 ${minutes % 60}분`;
  return `${Math.floor(minutes / 1440)}일 ${Math.floor(minutes % 1440 / 60)}시간`;
}
