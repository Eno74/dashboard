import { expect, it } from 'vitest';
import { needsRedraw, SKY_DEPTH, skySize } from './spaceSky.ts';

it('draws one backing pixel per device pixel at the deepest zoom', () => {
  const size = skySize(1920, 1080, 1, 16384);
  expect(size.scale).toBe(SKY_DEPTH);
  expect(size).toMatchObject({ width: 2855, height: 1606 });
});

it('keeps a 4K or HiDPI sky inside the pixel budget and the GPU limit', () => {
  for (const [width, height, dpr] of [
    [3840, 2160, 1],
    [2560, 1440, 2],
    [1920, 1080, 3],
  ] as const) {
    const size = skySize(width, height, dpr, 16384);
    expect(size.width * size.height).toBeLessThanOrEqual(4096 * 4096);
    expect(size.scale).toBeLessThan(dpr * SKY_DEPTH);
    expect(size.width / size.height).toBeCloseTo(width / height, 2);
  }
  const small = skySize(3840, 2160, 1, 4096);
  expect(Math.max(small.width, small.height)).toBeLessThanOrEqual(4096);
});

it('keeps the bitmap through small resizes and redraws when it would blur or waste memory', () => {
  const drawn = skySize(390, 760, 3, 16384);
  // A mobile toolbar collapsing: 6% taller.
  expect(needsRedraw(drawn, skySize(390, 806, 3, 16384), 390, 806)).toBe(false);
  // Window maximised from half width.
  expect(needsRedraw(drawn, skySize(780, 760, 3, 16384), 780, 760)).toBe(true);
  // Moved to a 1x screen: three times the pixels it needs.
  expect(needsRedraw(drawn, skySize(390, 760, 1, 16384), 390, 760)).toBe(true);
});
