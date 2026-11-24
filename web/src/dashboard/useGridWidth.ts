import { useLayoutEffect, useRef, useState } from 'react';

function contentWidth(node: HTMLElement): number {
  const style = getComputedStyle(node);
  const px = (value: string) => Number.parseFloat(value) || 0;
  const edges = px(style.paddingLeft) + px(style.paddingRight) + px(style.borderLeftWidth) + px(style.borderRightWidth);
  return Math.round(Math.max(0, node.getBoundingClientRect().width - edges));
}

/**
 * Width of the grid container, measured before the first paint. react-grid-layout's
 * useContainerWidth draws at 1280px until a passive effect measures, so every widget
 * then slid (its transform transition) to the real width under the entrance animations.
 * `mounted` turns true in the same pre-paint pass; render the grid only then.
 */
export function useGridWidth() {
  const containerRef = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState<number | null>(null);

  useLayoutEffect(() => {
    const node = containerRef.current;
    if (!node) return;
    setWidth(contentWidth(node));
    const observer = new ResizeObserver(() => setWidth(contentWidth(node)));
    observer.observe(node);
    return () => observer.disconnect();
  }, []);

  return { width: width ?? 0, containerRef, mounted: width !== null };
}
