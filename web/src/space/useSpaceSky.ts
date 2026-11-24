import { type RefObject, useEffect } from 'react';
import { needsRedraw, type SkyDrawn, type SkySize, skySize } from './spaceSky.ts';

const RESIZE_DEBOUNCE_MS = 250;

/** Star layer on screen, or null until the sky is drawn (and for good where it cannot be). */
let shown: SkySize | null = null;

/** Size of the star layer on screen; null while the page shows only the base colour. */
export function shownSky(): SkySize | null {
  return shown;
}

/**
 * Paints the shared space background once, sized so the deepest camera zoom stays sharp: the nebula into
 * `nebula` and the stars into `stars`, so the camera can move them at different depths. The camera only
 * transforms the finished bitmaps; they are drawn again only when the viewport or the device pixel ratio
 * changes enough to need it. Without workers, OffscreenCanvas or WebGL the canvases stay empty over the
 * `.app-space` base colour.
 */
export function useSpaceSky(
  nebula: RefObject<HTMLCanvasElement | null>,
  stars: RefObject<HTMLCanvasElement | null>,
): void {
  useEffect(() => {
    const element = stars.current;
    const far = nebula.current;
    const farRenderer = far?.getContext('bitmaprenderer');
    const renderer = element?.getContext('bitmaprenderer');
    if (!element || !far || !farRenderer || !renderer || typeof Worker === 'undefined') return;
    let worker: Worker | null = null;
    let drawn: SkySize | null = null;
    let limit = Number.POSITIVE_INFINITY;
    let unavailable = false;
    let drawing = false;
    let again = false;
    let start = 0;

    const draw = () => {
      if (drawing) {
        again = true;
        return;
      }
      const width = element.clientWidth;
      const height = element.clientHeight;
      if (unavailable || width === 0 || height === 0) return;
      const dpr = window.devicePixelRatio || 1;
      if (drawn && !needsRedraw(drawn, skySize(width, height, dpr, limit), width, height)) return;
      if (!worker) {
        worker = new Worker(new URL('./spaceSky.worker.ts', import.meta.url), { type: 'module' });
        worker.onmessage = (event: MessageEvent<SkyDrawn | null>) => finish(event.data);
        worker.onerror = () => finish(null);
      }
      drawing = true;
      start = performance.now();
      worker.postMessage({ width, height, dpr });
    };

    const finish = (result: SkyDrawn | null) => {
      drawing = false;
      if (!result) {
        unavailable = true;
        worker?.terminate();
        return;
      }
      // A bitmaprenderer canvas keeps its width and height attributes (300×150 by default) as its intrinsic
      // size, and `object-fit: cover` works from that: without these the sky was stretched to 2:1.
      for (const [canvas, context, bitmap] of [
        [far, farRenderer, result.nebula],
        [element, renderer, result.stars],
      ] as const) {
        canvas.width = bitmap.width;
        canvas.height = bitmap.height;
        context.transferFromImageBitmap(bitmap);
      }
      drawn = result.size;
      shown = drawn;
      limit = result.limit;
      performance.measure('space-sky', { start, detail: { width: drawn.width, height: drawn.height } });
      if (again) {
        again = false;
        draw();
      }
    };

    let frame = requestAnimationFrame(draw);
    let timer: number | undefined;
    const onResize = () => {
      clearTimeout(timer);
      timer = window.setTimeout(() => {
        cancelAnimationFrame(frame);
        frame = requestAnimationFrame(draw);
      }, RESIZE_DEBOUNCE_MS);
    };
    // Moving the window to another screen changes the pixel ratio without always resizing it.
    let ratio: MediaQueryList | null = null;
    const watchRatio = () => {
      ratio?.removeEventListener('change', onRatio);
      ratio = window.matchMedia(`(resolution: ${window.devicePixelRatio}dppx)`);
      ratio.addEventListener('change', onRatio);
    };
    const onRatio = () => {
      watchRatio();
      onResize();
    };
    watchRatio();
    window.addEventListener('resize', onResize);
    return () => {
      cancelAnimationFrame(frame);
      clearTimeout(timer);
      window.removeEventListener('resize', onResize);
      ratio?.removeEventListener('change', onRatio);
      worker?.terminate();
      shown = null;
    };
  }, [nebula, stars]);
}
