import { useEffect, useRef } from 'react';

/** Distance in pixels from the top or bottom of the viewport where the page starts to scroll. */
const EDGE = 72;
/** Pixels per frame at the very edge; the speed grows linearly from 0 at EDGE. */
const MAX_STEP = 20;

/**
 * While a grid item is dragged or resized, scrolls the page when the pointer nears the top or
 * bottom of the viewport, so an item can reach any row, not only the ones on screen.
 * react-grid-layout moves the item on mouse and touch moves only, so every scrolled frame replays
 * the last pointer position for it to follow the scroll. Call `start` when a drag or resize begins
 * and `stop` when it ends.
 */
export function useDragAutoScroll(): { start: () => void; stop: () => void } {
  const stopRef = useRef<(() => void) | null>(null);
  useEffect(() => () => stopRef.current?.(), []);

  function start() {
    stopRef.current?.();
    let x = 0;
    let y: number | null = null;
    let touch: Touch | null = null;
    const onMouse = (event: MouseEvent) => {
      if (!event.isTrusted) return;
      x = event.clientX;
      y = event.clientY;
      touch = null;
    };
    const onTouch = (event: TouchEvent) => {
      if (!event.isTrusted) return;
      const first = event.touches[0];
      if (first === undefined) return;
      x = first.clientX;
      y = first.clientY;
      touch = first;
    };
    const replay = () => {
      if (touch === null) {
        document.dispatchEvent(new MouseEvent('mousemove', { bubbles: true, clientX: x, clientY: y ?? 0, buttons: 1 }));
        return;
      }
      // Touch has no constructor in desktop Safari, which never sends touch events anyway.
      if (typeof Touch !== 'function') return;
      const moved = new Touch({ identifier: touch.identifier, target: touch.target, clientX: x, clientY: y ?? 0 });
      touch.target.dispatchEvent(
        new TouchEvent('touchmove', {
          bubbles: true,
          cancelable: true,
          touches: [moved],
          targetTouches: [moved],
          changedTouches: [moved],
        }),
      );
    };
    let frame = 0;
    const tick = () => {
      frame = requestAnimationFrame(tick);
      if (y === null) return;
      const bottom = window.innerHeight - EDGE;
      const ratio = y < EDGE ? -(EDGE - y) / EDGE : y > bottom ? (y - bottom) / EDGE : 0;
      if (ratio === 0) return;
      const before = window.scrollY;
      window.scrollBy(0, Math.round(Math.max(-1, Math.min(1, ratio)) * MAX_STEP));
      if (window.scrollY !== before) replay();
    };
    document.addEventListener('mousemove', onMouse, { capture: true, passive: true });
    document.addEventListener('touchmove', onTouch, { capture: true, passive: true });
    frame = requestAnimationFrame(tick);
    stopRef.current = () => {
      cancelAnimationFrame(frame);
      document.removeEventListener('mousemove', onMouse, { capture: true });
      document.removeEventListener('touchmove', onTouch, { capture: true });
      stopRef.current = null;
    };
  }

  return { start, stop: () => stopRef.current?.() };
}
