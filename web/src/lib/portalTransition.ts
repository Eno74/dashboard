import { useLayoutEffect, type RefObject } from 'react';
import { START_HASH } from './route.ts';

interface SearchBounds {
  x: number;
  y: number;
  width: number;
  height: number;
}

let portal: (SearchBounds & { at: number }) | null = null;
let returning: SearchBounds | null = null;
/** How much larger than its resting size the search is while the camera pulls back. */
const SEARCH_ENLARGE = 1.18;
/** One widget's flight between its place and the search box, both directions (1.3x the original 780ms / 90ms). */
const WIDGET_MS = 600;
const WIDGET_STAGGER_MS = 70;
/** The dashboard search flying in from the start screen; widgets leave it afterwards. */
const SEARCH_ARRIVE_MS = 560;
/**
 * Ease-out only, both ways (easeOutCubic). A sharper curve (.16, 1, .3, 1) covered
 * about a third of the way in the first frames, so on entry the widget seemed to
 * start halfway instead of at the search box.
 */
const WIDGET_EASING = 'cubic-bezier(.33, 1, .68, 1)';
/** Size at the search box; big enough to read as a small card rather than a speck. */
const WIDGET_START_SCALE = .15;

/** Retains only the search origin for the immediately following dashboard mount. */
export function preparePortal(rect: DOMRect): void {
  const x = rect.left + rect.width / 2;
  const y = rect.top + rect.height / 2;
  portal = { x, y, width: rect.width, height: rect.height, at: performance.now() };
  // The sky zooms toward the search box; the return zooms back out from the same point.
  const sky = document.querySelector<HTMLElement>('.app-space');
  sky?.style.setProperty('--portal-x', `${x}px`);
  sky?.style.setProperty('--portal-y', `${y}px`);
  // Project stationary world objects through one moving camera/vanishing point.
  // The more distant sky has less parallax than the foreground UI.
  for (const element of document.querySelectorAll<HTMLElement>('.start .clock, .start .start-greeting, .start .links, .start .start-weather')) {
    const bounds = element.getBoundingClientRect();
    const sky = element.classList.contains('space-sky');
    const scale = sky ? 2.2 : 5;
    const dx = (bounds.left + bounds.width / 2 - x) * (scale - 1);
    const dy = (bounds.top + bounds.height / 2 - y) * (scale - 1);
    element.animate([
      { transform: 'translate(0, 0) scale(1)', opacity: 1 },
      { opacity: 1, offset: .45 },
      { transform: `translate(${dx}px, ${dy}px) scale(${scale})`, opacity: 0 },
    ], { duration: 950, easing: 'cubic-bezier(.55, 0, .25, 1)', fill: 'forwards' });
  }
}

/** Animates inner frames, never the transforms owned by react-grid-layout. */
export function useWidgetEntrance(container: RefObject<HTMLDivElement | null>, mounted: boolean): void {
  useLayoutEffect(() => {
    if (!mounted || portal === null || performance.now() - portal.at > 2500) return;
    if (window.matchMedia('(prefers-reduced-motion: reduce)').matches) return;
    const origin = portal;
    const animations: Animation[] = [];
    const root = container.current;
    root?.classList.add('portal-widgets');
    const frames = container.current?.querySelectorAll<HTMLElement>('.widget-frame');
    if (!frames) return;
    const search = root?.closest('.dashboard')?.querySelector<HTMLElement>('.search');
    const destination = search?.getBoundingClientRect();
    if (search && destination) {
      animations.push(search.animate([
        { transform: `translate(${origin.x - destination.left - destination.width / 2}px, ${origin.y - destination.top - destination.height / 2}px) scale(${origin.width / destination.width}, ${origin.height / destination.height})` },
        { transform: 'translate(0, 0) scale(1)' },
      ], { duration: SEARCH_ARRIVE_MS, easing: 'cubic-bezier(.22, 1, .36, 1)' }));
    }
    const launchX = destination ? destination.left + destination.width / 2 : origin.x;
    const launchY = destination ? destination.top + destination.height / 2 : origin.y;
    for (const [index, frame] of Array.from(frames).entries()) {
      const rect = frame.getBoundingClientRect();
      const dx = launchX - (rect.left + rect.width / 2);
      const dy = launchY - (rect.top + rect.height / 2);
      // Leaves only once the search has reached its full size. Opacity shares the
      // motion's easing, so the widget is invisible on the search box and fades in
      // with its distance from it (the exit plays the same thing backwards).
      animations.push(frame.animate([
        { transform: `translate(${dx}px, ${dy}px) scale(${WIDGET_START_SCALE})`, opacity: 0 },
        { transform: 'translate(0, 0) scale(1)', opacity: 1 },
      ], { duration: WIDGET_MS, delay: SEARCH_ARRIVE_MS + Math.min(index, 8) * WIDGET_STAGGER_MS, easing: WIDGET_EASING, fill: 'backwards' }));
    }
    // A cleaned-up run (StrictMode re-runs this effect) must not remove the class the
    // next run added: its cancelled animations settle at once, and the widgets were
    // then clipped by their grid items for the rest of the entrance.
    let active = true;
    void Promise.all(animations.map((animation) => animation.finished.catch(() => {})))
      .then(() => { if (active) root?.classList.remove('portal-widgets'); });
    return () => {
      active = false;
      for (const animation of animations) animation.cancel();
      root?.classList.remove('portal-widgets');
    };
  }, [container, mounted]);
}

/** Collapses the widgets into the search, then follows it back to the start plane. */
export async function returnThroughSearch(search: HTMLFormElement, signal: AbortSignal): Promise<void> {
  if (window.matchMedia('(prefers-reduced-motion: reduce)').matches) {
    location.hash = START_HASH;
    return;
  }
  const rect = search.getBoundingClientRect();
  const x = rect.left + rect.width / 2;
  const y = rect.top + rect.height / 2;
  const destination = portal ?? { x: innerWidth / 2, y: innerHeight / 2, width: rect.width, height: rect.height };
  const root = search.closest('.dashboard');
  const frames = Array.from(root?.querySelectorAll<HTMLElement>('.widget-frame') ?? []);
  const animations: Animation[] = [];
  root?.classList.add('portal-returning');
  const cancel = () => { for (const animation of animations) animation.cancel(); };
  signal.addEventListener('abort', cancel, { once: true });
  try {
    // Mirror of the entrance: same duration, stagger and ease-out, and the last
    // widget out is the first one back in.
    const last = Math.min(frames.length - 1, 8);
    for (const [index, frame] of frames.entries()) {
      const bounds = frame.getBoundingClientRect();
      const dx = x - (bounds.left + bounds.width / 2);
      const dy = y - (bounds.top + bounds.height / 2);
      // Opacity shares the motion's easing, so the widget fades in step with how
      // close it is to the search box and vanishes as it arrives.
      animations.push(frame.animate([
        { transform: 'translate(0, 0) scale(1)', opacity: 1 },
        { transform: `translate(${dx}px, ${dy}px) scale(${WIDGET_START_SCALE})`, opacity: 0 },
      ], { duration: WIDGET_MS, delay: (last - Math.min(index, 8)) * WIDGET_STAGGER_MS, easing: WIDGET_EASING, fill: 'forwards' }));
    }
    // Enlarge while the widgets recede, travel to the start position, then
    // hand over (still enlarged) to the start screen, which shrinks it.
    const receded = WIDGET_MS + Math.max(last, 0) * WIDGET_STAGGER_MS;
    const move = `translate(${destination.x - x}px, ${destination.y - y}px)`;
    const fit = `scale(${(destination.width / rect.width) * SEARCH_ENLARGE}, ${(destination.height / rect.height) * SEARCH_ENLARGE})`;
    animations.push(search.animate([
      { transform: 'translate(0, 0) scale(1)', offset: 0, easing: 'cubic-bezier(.55, 0, .25, 1)' },
      { transform: `translate(0, 0) scale(${SEARCH_ENLARGE})`, offset: receded / (receded + 600), easing: 'cubic-bezier(.22, 1, .36, 1)' },
      { transform: `${move} ${fit}`, offset: 1 },
    ], { duration: receded + 600, fill: 'forwards' }));
    await Promise.all(animations.map((animation) => animation.finished));
    if (!signal.aborted) {
      returning = destination;
      location.hash = START_HASH;
    }
  } catch {
    // Navigation cancels the transition, never redirects back after unmount.
  } finally {
    signal.removeEventListener('abort', cancel);
    root?.classList.remove('portal-returning');
  }
}

/** Reverses the shared-camera projection when the start screen remounts. */
export function useStartReturn(): void {
  useLayoutEffect(() => {
    if (!returning || window.matchMedia('(prefers-reduced-motion: reduce)').matches) return;
    const search = document.querySelector<HTMLElement>('.start .search');
    if (!search) return;
    const rect = search.getBoundingClientRect();
    const x = rect.left + rect.width / 2;
    const y = rect.top + rect.height / 2;
    const animations: Animation[] = [];
    for (const element of document.querySelectorAll<HTMLElement>('.start .clock, .start .start-greeting, .start .links, .start .start-weather')) {
      const bounds = element.getBoundingClientRect();
      const sky = element.classList.contains('space-sky');
      const links = element.classList.contains('links');
      const weather = element.classList.contains('start-weather');
      const scale = sky ? 2.2 : 5;
      const delay = links ? 160 : weather ? 100 : sky ? 0 : 40;
      animations.push(element.animate([
        {
          transform: `translate(${(bounds.left + bounds.width / 2 - x) * (scale - 1)}px, ${(bounds.top + bounds.height / 2 - y) * (scale - 1)}px) scale(${scale})`,
          opacity: 0,
          filter: sky ? 'blur(0px)' : 'blur(5px)',
        },
        { transform: 'translate(0, 0) scale(1)', opacity: 1, filter: 'blur(0px)' },
      ], {
        duration: 950,
        delay,
        fill: 'backwards',
        easing: 'cubic-bezier(.55, 0, .25, 1)',
      }));
    }
    // Continue from the dashboard flight's actual endpoint. After a reload or
    // resize it need not equal the newly laid-out start search's resting bounds.
    const from = returning;
    animations.push(search.animate([
      {
        transform: `translate(${from.x - x}px, ${from.y - y}px) scale(${from.width / rect.width * SEARCH_ENLARGE}, ${from.height / rect.height * SEARCH_ENLARGE})`,
      },
      { transform: 'translate(0, 0) scale(1)' },
    ], { duration: 950, easing: 'cubic-bezier(.55, 0, .25, 1)' }));
    void Promise.all(animations.map((animation) => animation.finished)).then(() => { returning = null; }, () => {});
    return () => { for (const animation of animations) animation.cancel(); };
  }, []);
}
