import { expect, it } from 'vitest';
import { live, pace } from './pace.ts';

const start = 1_800_000_000_000;
const half = start + 150 * 60_000;
const row = { observedAt: half, resetsAt: start + 300 * 60_000, windowMinutes: 300, usedPercent: 32.5 };

it('keeps the measured window-average projection fixed between observations while the time marker moves', () => {
  expect(pace(row, half)).toMatchObject({ elapsed: 50, projected: 65, level: 'ok', eta: null });
  expect(pace(row, half + 180_000)).toMatchObject({ elapsed: 51, projected: 65 });
  expect(pace({ ...row, usedPercent: 75 }, half)).toMatchObject({ projected: 100, eta: 50 * 60_000, level: 'danger' });
  expect(pace({ ...row, observedAt: half + 30 * 60_000 }, half + 30 * 60_000).behind).toBe(true);
});

it('does not extrapolate an unmeasured start, zero consumption or a depleted window', () => {
  for (const usedPercent of [0, 100]) expect(pace({ ...row, usedPercent }, half).projected).toBeNull();
  expect(pace({ ...row, observedAt: start + 60_000 }, start + 60_000).projected).toBeNull();
});

it('expires offline at reset or ten minutes, not at the next successful poll', () => {
  expect(live(row, half + 599_999)).toBe(true);
  expect(live(row, half + 600_000)).toBe(false);
  expect(live({ ...row, resetsAt: half + 10 }, half + 10)).toBe(false);
  expect(live(row, half - 1)).toBe(false);
  expect(live({ observedAt: half }, half)).toBe(false);
  expect(live(undefined, half)).toBe(false);
});
