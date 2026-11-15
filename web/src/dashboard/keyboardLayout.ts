import { type LayoutItem, moveElement, verticalCompactor } from 'react-grid-layout';

export type GridStep = 'left' | 'right' | 'up' | 'down' | 'wider' | 'narrower' | 'taller' | 'shorter';

/**
 * Applies one keyboard step to widget `id`, the same way a drag or resize by
 * one grid cell would: other widgets are pushed aside and the grid is
 * compacted upward. Sizes stay within the item's minimum and the column count.
 * Returns the input unchanged when the step is impossible.
 */
export function stepItem(items: readonly LayoutItem[], id: string, step: GridStep, cols: number): LayoutItem[] {
  const compacted = verticalCompactor.compact(items, cols).map((item) => ({ ...item }));
  const item = compacted.find((candidate) => candidate.i === id);
  if (item === undefined) return [...items];

  switch (step) {
    case 'left':
    case 'right': {
      const x = Math.min(Math.max(item.x + (step === 'left' ? -1 : 1), 0), cols - item.w);
      if (x === item.x) return [...items];
      return place(compacted, item, x, item.y, cols);
    }
    case 'up': {
      // The grid is compacted upward, so one row up means passing the neighbour above.
      const above = neighbour(compacted, item, 'up');
      return above === undefined ? [...items] : place(compacted, item, item.x, above.y, cols);
    }
    case 'down': {
      // Passing the neighbour below is that neighbour passing this item upward.
      const below = neighbour(compacted, item, 'down');
      return below === undefined ? [...items] : place(compacted, below, below.x, item.y, cols);
    }
    default: {
      const w = item.w + (step === 'wider' ? 1 : step === 'narrower' ? -1 : 0);
      const h = item.h + (step === 'taller' ? 1 : step === 'shorter' ? -1 : 0);
      if (w < (item.minW ?? 1) || h < (item.minH ?? 1) || item.x + w > cols) return [...items];
      item.w = w;
      item.h = h;
      return [...verticalCompactor.compact(compacted, cols)];
    }
  }
}

function place(layout: LayoutItem[], item: LayoutItem, x: number, y: number, cols: number): LayoutItem[] {
  const moved = moveElement(layout, item, x, y, true, false, 'vertical', cols);
  return [...verticalCompactor.compact(moved, cols)];
}

/** The closest widget directly above or below `item` that shares a column with it. */
function neighbour(layout: LayoutItem[], item: LayoutItem, side: 'up' | 'down'): LayoutItem | undefined {
  let best: LayoutItem | undefined;
  for (const other of layout) {
    if (other === item || other.x >= item.x + item.w || item.x >= other.x + other.w) continue;
    if (side === 'up' ? other.y + other.h > item.y : other.y < item.y + item.h) continue;
    if (best === undefined || (side === 'up' ? other.y > best.y : other.y < best.y)) best = other;
  }
  return best;
}
