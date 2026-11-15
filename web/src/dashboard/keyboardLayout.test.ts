import { describe, expect, it } from 'vitest';
import { stepItem } from './keyboardLayout.ts';

const pos = (items: { i: string; x: number; y: number; w: number; h: number }[], id: string) => {
  const item = items.find((candidate) => candidate.i === id);
  return item && { x: item.x, y: item.y, w: item.w, h: item.h };
};

describe('stepItem', () => {
  const stacked = [
    { i: 'a', x: 0, y: 0, w: 4, h: 2 },
    { i: 'b', x: 0, y: 2, w: 4, h: 2 },
  ];

  it('moves right and stops at the last column', () => {
    expect(pos(stepItem(stacked, 'a', 'right', 12), 'a')).toEqual({ x: 1, y: 0, w: 4, h: 2 });
    const atEdge = [{ i: 'a', x: 8, y: 0, w: 4, h: 2 }];
    expect(pos(stepItem(atEdge, 'a', 'right', 12), 'a')).toEqual({ x: 8, y: 0, w: 4, h: 2 });
  });

  it('one step down passes the neighbour below', () => {
    const items = stepItem(stacked, 'a', 'down', 12);
    expect(pos(items, 'b')?.y).toBe(0);
    expect(pos(items, 'a')?.y).toBe(2);
  });

  it('one step up passes the neighbour above', () => {
    const items = stepItem(stacked, 'b', 'up', 12);
    expect(pos(items, 'b')?.y).toBe(0);
    expect(pos(items, 'a')?.y).toBe(2);
  });

  it('growing pushes the widget below down', () => {
    const items = stepItem(stacked, 'a', 'taller', 12);
    expect(pos(items, 'a')).toEqual({ x: 0, y: 0, w: 4, h: 3 });
    expect(pos(items, 'b')?.y).toBe(3);
  });

  it('respects minimum size and column count', () => {
    const min = [{ i: 'a', x: 0, y: 0, w: 2, h: 2, minW: 2, minH: 2 }];
    expect(pos(stepItem(min, 'a', 'narrower', 12), 'a')).toEqual({ x: 0, y: 0, w: 2, h: 2 });
    expect(pos(stepItem(min, 'a', 'shorter', 12), 'a')).toEqual({ x: 0, y: 0, w: 2, h: 2 });
    const full = [{ i: 'a', x: 0, y: 0, w: 4, h: 2 }];
    expect(pos(stepItem(full, 'a', 'wider', 4), 'a')).toEqual({ x: 0, y: 0, w: 4, h: 2 });
  });
});
