import { useLayoutEffect, type RefObject } from 'react';
import { START_HASH } from './route.ts';

let portal: { x: number; y: number; width: number; height: number; at: number } | null = null;
let returning = false;
/** How much larger than its resting size the search is while the camera pulls back. */
const SEARCH_ENLARGE = 1.18;

/** Retains only the search origin for the immediately following dashboard mount. */
export function preparePortal(rect: DOMRect): void {
  const x = rect.left + rect.width / 2;
  const y = rect.top + rect.height / 2;
  portal = { x, y, width: rect.width, height: rect.height, at: performance.now() };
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
      ], { duration: 560, easing: 'cubic-bezier(.22, 1, .36, 1)' }));
    }
    const launchX = destination ? destination.left + destination.width / 2 : origin.x;
    const launchY = destination ? destination.top + destination.height / 2 : origin.y;
    for (const [index, frame] of Array.from(frames).entries()) {
      const rect = frame.getBoundingClientRect();
      const dx = launchX - (rect.left + rect.width / 2);
      const dy = launchY - (rect.top + rect.height / 2);
      animations.push(frame.animate([
        { transform: `translate(${dx}px, ${dy}px) scale(.06)`, opacity: 0, filter: 'blur(8px)' },
        { opacity: 1, filter: 'blur(0px)', offset: .65 },
        { transform: 'translate(0, 0) scale(1)', opacity: 1, filter: 'blur(0px)' },
      ], { duration: 780, delay: 500 + Math.min(index, 8) * 90, easing: 'cubic-bezier(.16, 1, .3, 1)', fill: 'backwards' }));
    }
    void Promise.all(animations.map((animation) => animation.finished.catch(() => {})))
      .then(() => root?.classList.remove('portal-widgets'));
    return () => {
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
    for (const [index, frame] of frames.entries()) {
      const bounds = frame.getBoundingClientRect();
      animations.push(frame.animate([
        { transform: 'translate(0, 0) scale(1)', opacity: 1 },
        { transform: `translate(${x - bounds.left - bounds.width / 2}px, ${y - bounds.top - bounds.height / 2}px) scale(.04)`, opacity: 0 },
      ], { duration: 450, delay: Math.min(index, 8) * 45, fill: 'forwards', easing: 'cubic-bezier(.6, 0, .8, .4)' }));
    }
    // Enlarge while the widgets recede, travel to the start position, then
    // hand over (still enlarged) to the start screen, which shrinks it.
    const receded = 450 + Math.min(frames.length, 8) * 45;
    const move = `translate(${destination.x - x}px, ${destination.y - y}px)`;
    const fit = `scale(${(destination.width / rect.width) * SEARCH_ENLARGE}, ${(destination.height / rect.height) * SEARCH_ENLARGE})`;
    animations.push(search.animate([
      { transform: 'translate(0, 0) scale(1)', offset: 0, easing: 'cubic-bezier(.55, 0, .25, 1)' },
      { transform: `translate(0, 0) scale(${SEARCH_ENLARGE})`, offset: receded / (receded + 600), easing: 'cubic-bezier(.22, 1, .36, 1)' },
      { transform: `${move} ${fit}`, offset: 1 },
    ], { duration: receded + 600, fill: 'forwards' }));
    await Promise.all(animations.map((animation) => animation.finished));
    if (!signal.aborted) {
      returning = true;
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
    // The search arrives enlarged and shrinks while the start elements fly in.
    animations.push(search.animate([
      { transform: `scale(${SEARCH_ENLARGE})` },
      { transform: 'scale(1)' },
    ], { duration: 950, easing: 'cubic-bezier(.55, 0, .25, 1)' }));
    void Promise.all(animations.map((animation) => animation.finished)).then(() => { returning = false; }, () => {});
    return () => { for (const animation of animations) animation.cancel(); };
  }, []);
}
