import { BAD_SHAPE, readJson, request } from '../lib/api.ts';
import { isNum, isRecord } from '../lib/guards.ts';
import { type Snapshot, type WindowKey, windows } from './model.ts';

export async function getQuota(signal: AbortSignal): Promise<Snapshot> {
  const data = await readJson(await request('/api/quota', {
    cache: 'no-store', mode: 'same-origin', redirect: 'error', signal,
  }));
  if (!isRecord(data)) throw new Error(BAD_SHAPE);
  const result: Snapshot = {};
  for (const key of Object.keys(windows) as WindowKey[]) {
    const row = data[key];
    if (!isRecord(row)) continue;
    const { observedAt, resetsAt, windowMinutes, usedPercent } = row;
    if (!isNum(observedAt) || !Number.isSafeInteger(observedAt) || observedAt <= 0 || observedAt > Date.now()) continue;
    if (Object.keys(row).length === 1) result[key] = { observedAt };
    else if (isNum(windowMinutes) && windowMinutes === windows[key] && isNum(resetsAt) && Number.isSafeInteger(resetsAt) &&
      resetsAt > observedAt && resetsAt - observedAt <= windowMinutes * 60_000 && isNum(usedPercent) && usedPercent >= 0 && usedPercent <= 100) {
      result[key] = { observedAt, resetsAt, windowMinutes, usedPercent };
    }
  }
  return result;
}
