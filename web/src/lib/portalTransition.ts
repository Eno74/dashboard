import { useLayoutEffect, type RefObject } from 'react';
import { DASHBOARD_HASH, START_HASH } from './route.ts';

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
/** Dashboard half of the page dive transition; with LAND_MS the whole trip takes 0.8 s (1 s at 1.25x speed). */
const DIVE_MS = 400;
const DIVE_SCALE = 1.8;
/**
 * The whole dive trip (dive then landing, either way) follows one logarithmic
 * curve, ln(1 + kx') / ln(1 + k): fastest at the click and slowing the whole way, so
 * the camera never pauses or speeds up again at the hand-over. A plain log still
 * moves at its last frame and stops with a jolt; x' = 1 - (1 - x)^1.5 brings the
 * speed to zero at the end. Each half plays its own part of that curve, rescaled
 * to 0..1.
 */
const LOG_K = 9;
const LOG_SETTLE = 1.5;
function logCurve(x: number): number {
  return Math.log1p(LOG_K * (1 - (1 - x) ** LOG_SETTLE)) / Math.log1p(LOG_K);
}
function logPart(from: number, to: number, steps = 24): string {
  const f = logCurve;
  const points = Array.from({ length: steps + 1 }, (_, i) => {
    const y = (f(from + (to - from) * (i / steps)) - f(from)) / (f(to) - f(from));
    return y.toFixed(4);
  });
  return `linear(${points.join(', ')})`;
}
/** First half of the trip: the screen being left. */
const LOG_FIRST = logPart(0, .5);
/** Second half: the screen arriving, and the sky moving with it. */
const LOG_SECOND = logPart(.5, 1);
/** The whole trip, either way: the dived widget's copy and the sky play it as one animation each. */
const LOG_FULL = logPart(0, 1);
/**
 * The page opened by a dive grows into view: its panels, already laid out, start
 * shrunk toward the dive point and invisible, and grow into place while the sky
 * behind them zooms further in and darkens (`.app-space-dive`). Leaving plays it
 * backwards, shrinking the page away. No blur: a filter is repainted every frame
 * for each panel and made the transition stutter.
 */
/** Second half of the trip. */
const LAND_MS = 400;
const LAND_SCALE = .75;
/** The whole dive trip, played by the dived widget's copy and the sky as one animation each. */
const TRIP_MS = DIVE_MS + LAND_MS;
/** Eased progress of the trip at the route change (DIVE_MS in), where the dashboard half ends. */
const TRIP_SPLIT = logCurve(DIVE_MS / TRIP_MS);

/** Transform of an element blown up `scale` times around the vanishing point. */
function inFront(element: Element, point: { x: number; y: number }, scale: number): string {
  const c = centerOf(element);
  return `translate(${(c.x - point.x) * (scale - 1)}px, ${(c.y - point.y) * (scale - 1)}px) scale(${scale})`;
}
/**
 * Widget centre the camera dived into (viewport coordinates at dashboard scroll `scrollY`), for the page
 * entrance and its exit. `ghost` is a detached copy of the dived widget that carries the hand-off.
 */
let dive: { hash: string; x: number; y: number; scrollY: number; at: number; ghost: HTMLElement } | null = null;

function currentDive() {
  return dive?.hash === location.hash ? dive : null;
}

function viewportCenter() {
  return { x: innerWidth / 2, y: innerHeight / 2, scrollY: 0 };
}
/** Vanishing point the page collapsed into and the dashboard scroll to restore, for the dashboard's re-entry. */
let surfacing: { x: number; y: number; scrollY: number; at: number; ghost: HTMLElement | null } | null = null;

/**
 * The dived widget stays opaque to the end of the dive; a static copy of it then keeps flying toward the
 * camera while fading, over the arriving page, so the page seems to come out of the widget. Leaving plays
 * it backwards: the copy flies back in over the shrinking page and the remounted widget takes its place.
 */
const GHOST_SCALE = DIVE_SCALE / LAND_SCALE;

function makeGhost(frame: HTMLElement, bounds: DOMRect): HTMLElement {
  const ghost = frame.cloneNode(true) as HTMLElement;
  for (const node of [ghost, ...ghost.querySelectorAll('[id]')]) node.removeAttribute('id');
  ghost.setAttribute('aria-hidden', 'true');
  ghost.inert = true;
  Object.assign(ghost.style, {
    position: 'fixed',
    left: `${bounds.left}px`,
    top: `${bounds.top}px`,
    width: `${bounds.width}px`,
    height: `${bounds.height}px`,
    margin: '0',
    zIndex: '50',
    pointerEvents: 'none',
  });
  return ghost;
}
const BUSY = '.portal-widgets, .portal-returning, .portal-diving, .portal-surfacing';

function reducedMotion(): boolean {
  return window.matchMedia('(prefers-reduced-motion: reduce)').matches;
}

function centerOf(element: Element): { x: number; y: number } {
  const rect = element.getBoundingClientRect();
  return { x: rect.left + rect.width / 2, y: rect.top + rect.height / 2 };
}

function diveTargets(root: Element): HTMLElement[] {
  return [
    ...root.querySelectorAll<HTMLElement>('.widget-frame'),
    ...root.querySelectorAll<HTMLElement>('.dashboard-search .search'),
    ...root.querySelectorAll<HTMLElement>('.dashboard-bar'),
  ];
}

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

/** Pushes the camera into a widget, the dashboard flying outward, then opens `hash`. */
export async function diveIntoWidget(frame: HTMLElement, hash: string, signal: AbortSignal): Promise<void> {
  if (reducedMotion()) {
    location.hash = hash;
    return;
  }
  const root = frame.closest<HTMLElement>('.dashboard');
  if (!root || root.matches(BUSY) || root.querySelector(BUSY)) return;
  window.getSelection()?.removeAllRanges();
  if (document.activeElement instanceof HTMLElement) document.activeElement.blur();
  const { x, y } = centerOf(frame);
  const bounds = frame.getBoundingClientRect();
  // Coming back must not replay the start-screen entrance; the origin stays for the start return.
  if (portal) portal.at = Number.NEGATIVE_INFINITY;
  const item = frame.closest('.widget');
  root.classList.add('portal-diving');
  item?.classList.add('portal-dive-target');
  const animations: Animation[] = [];
  // The dived widget is replaced by its copy from the first frame. The copy flies the whole trip in one
  // compositor animation, so the route change and the page's first render cannot pause it halfway.
  const ghost = makeGhost(frame, bounds);
  document.body.append(ghost);
  const handoff = ghost.animate([
    { transform: 'scale(1)', opacity: 1 },
    { transform: `scale(${DIVE_SCALE})`, opacity: 1, offset: TRIP_SPLIT },
    { transform: `scale(${GHOST_SCALE})`, opacity: 0 },
  ], { duration: TRIP_MS, easing: LOG_FULL, fill: 'forwards' });
  // Leaving before the hand-off ends reuses the copy for the way back; keep it then.
  void handoff.finished.catch(() => {}).then(() => {
    handoff.cancel();
    if (ghost.getAnimations().length === 0) ghost.remove();
  });
  const cancel = () => {
    for (const animation of animations) animation.cancel();
    handoff.cancel();
  };
  signal.addEventListener('abort', cancel, { once: true });
  let navigating = false;
  try {
    paceSky(TRIP_MS, LOG_FULL);
    for (const element of diveTargets(root)) {
      const c = centerOf(element);
      const dx = (c.x - x) * (DIVE_SCALE - 1);
      const dy = (c.y - y) * (DIVE_SCALE - 1);
      animations.push(element.animate(element === frame ? [
        { opacity: 0 },
        { opacity: 0 },
      ] : [
        { transform: 'translate(0, 0) scale(1)', opacity: 1 },
        { opacity: 1, offset: .45 },
        { transform: `translate(${dx}px, ${dy}px) scale(${DIVE_SCALE})`, opacity: 0 },
      ], { duration: DIVE_MS, easing: LOG_FIRST, fill: 'forwards' }));
    }
    await Promise.all(animations.map((animation) => animation.finished));
    if (!signal.aborted) {
      const origin = { hash, x, y, scrollY: window.scrollY, at: performance.now(), ghost };
      dive = origin;
      const clearOnDeparture = (event: HashChangeEvent) => {
        if (new URL(event.oldURL).hash !== hash) return;
        if (dive === origin) dive = null;
        window.removeEventListener('hashchange', clearOnDeparture);
      };
      window.addEventListener('hashchange', clearOnDeparture);
      navigating = true;
      location.hash = hash;
    }
  } catch {
    // Navigation cancels the transition, never redirects after unmount.
  } finally {
    signal.removeEventListener('abort', cancel);
    // Keep the sky at the deeper scale until the page route takes over.
    if (!navigating) {
      root.classList.remove('portal-diving');
      handoff.cancel();
      ghost.remove();
    }
    item?.classList.remove('portal-dive-target');
  }
}

/**
 * Use the dive transition's timing for the sky, then restore the start-screen defaults.
 */
function paceSky(ms: number, easing: string): void {
  const sky = document.querySelector<HTMLElement>('.app-space');
  if (!sky) return;
  sky.style.setProperty('--sky-ms', `${ms}ms`);
  sky.style.setProperty('--sky-ease', easing);
  setTimeout(() => {
    sky.style.removeProperty('--sky-ms');
    sky.style.removeProperty('--sky-ease');
  }, ms + 100);
}

/**
 * The page opened by a dive comes in from in front of the camera and settles into place.
 * `panels` selects the page's top-level blocks that fly in, e.g. '.stocks-panel'.
 */
export function useDiveArrival(root: RefObject<HTMLElement | null>, panels: string): void {
  useLayoutEffect(() => {
    const origin = currentDive();
    const page = root.current;
    // No dive into this page (reload, direct link, another page's dive): it just appears.
    if (!page || origin === null || reducedMotion()) return;
    // The first render may take a while; join the trip where the widget's copy and the sky already are.
    const elapsed = performance.now() - origin.at;
    if (elapsed >= LAND_MS) return;
    page.classList.add('portal-arriving');
    const animations: Animation[] = [];
    for (const panel of page.querySelectorAll<HTMLElement>(panels)) {
      const animation = panel.animate([
        { transform: inFront(panel, origin, LAND_SCALE), opacity: 0 },
        { transform: 'translate(0, 0) scale(1)', opacity: 1 },
      ], { duration: LAND_MS, easing: LOG_SECOND, fill: 'backwards' });
      animation.currentTime = elapsed;
      animations.push(animation);
    }
    let active = true;
    void Promise.all(animations.map((animation) => animation.finished.catch(() => {})))
      .then(() => { if (active) page.classList.remove('portal-arriving'); });
    return () => {
      active = false;
      for (const animation of animations) animation.cancel();
      page.classList.remove('portal-arriving');
    };
  }, [root, panels]);
}

/** Sends the page's `panels` back out past the camera, then returns to the dashboard. */
export async function surfaceToDashboard(root: HTMLElement, panels: string, signal: AbortSignal): Promise<void> {
  if (reducedMotion()) {
    location.hash = DASHBOARD_HASH;
    return;
  }
  const hash = location.hash;
  const origin = currentDive();
  const vp = origin ?? viewportCenter();
  const ghost = origin?.ghost ?? null;
  const blocks = Array.from(root.querySelectorAll<HTMLElement>(panels));
  const animations: Animation[] = [];
  // The dive backwards, as one trip: the sky and the widget's copy each run the whole way from here,
  // so the route change and the dashboard's first render cannot pause them halfway.
  root.classList.add('portal-leaving');
  paceSky(TRIP_MS, LOG_FULL);
  let handback: Animation | null = null;
  if (ghost) {
    document.body.append(ghost);
    const back = ghost.animate([
      { transform: `scale(${GHOST_SCALE})`, opacity: 0 },
      { transform: `scale(${DIVE_SCALE})`, opacity: 1, offset: TRIP_SPLIT },
      { transform: 'scale(1)', opacity: 1 },
    ], { duration: TRIP_MS, easing: LOG_FULL, fill: 'forwards' });
    handback = back;
    // The remounted widget shows itself exactly when the copy lands on it.
    void back.finished.catch(() => {}).then(() => { back.cancel(); ghost.remove(); });
  }
  const cancel = () => {
    for (const animation of animations) animation.cancel();
    handback?.cancel();
  };
  signal.addEventListener('abort', cancel, { once: true });
  let navigating = false;
  try {
    for (const panel of blocks) {
      animations.push(panel.animate([
        { transform: 'translate(0, 0) scale(1)', opacity: 1 },
        { transform: inFront(panel, vp, LAND_SCALE), opacity: 0 },
      ], { duration: LAND_MS, easing: LOG_FIRST, fill: 'forwards' }));
    }
    await Promise.all(animations.map((animation) => animation.finished));
    if (!signal.aborted && location.hash === hash) {
      surfacing = { x: vp.x, y: vp.y, scrollY: vp.scrollY, at: performance.now(), ghost };
      dive = null;
      navigating = true;
      location.hash = DASHBOARD_HASH;
    }
  } catch {
    // Navigation cancels the transition, never redirects after unmount.
  } finally {
    signal.removeEventListener('abort', cancel);
    // While navigating, keep the sky heading for the dashboard until the route takes over.
    if (!navigating) {
      handback?.cancel();
      ghost?.remove();
      root.classList.remove('portal-leaving');
    }
  }
}

/** Plays the dive backwards when the dashboard remounts after surfacing. */
export function useDashboardSurface(container: RefObject<HTMLDivElement | null>, mounted: boolean): void {
  useLayoutEffect(() => {
    const point = surfacing;
    if (!mounted || point === null || reducedMotion()) return;
    const root = container.current?.closest<HTMLElement>('.dashboard');
    if (!root) return;
    // The remounted dashboard starts at the top; put the dived widget back under the vanishing point.
    window.scrollTo(0, point.scrollY);
    // The first render may take a while; join the trip where the copy and the sky already are.
    const elapsed = performance.now() - point.at;
    if (elapsed >= DIVE_MS) {
      surfacing = null;
      return;
    }
    const frames = Array.from(root.querySelectorAll<HTMLElement>('.widget-frame'));
    let target: HTMLElement | null = null;
    let best = Number.POSITIVE_INFINITY;
    for (const frame of frames) {
      const c = centerOf(frame);
      const distance = Math.hypot(c.x - point.x, c.y - point.y);
      if (distance < best) { best = distance; target = frame; }
    }
    const { x, y } = target ? centerOf(target) : point;
    const item = target?.closest('.widget');
    item?.classList.add('portal-dive-target');
    root.classList.add('portal-surfacing');
    const animations: Animation[] = [];
    for (const element of diveTargets(root)) {
      const c = centerOf(element);
      const dx = (c.x - x) * (DIVE_SCALE - 1);
      const dy = (c.y - y) * (DIVE_SCALE - 1);
      // With the copy flying in, the widget stays hidden until the copy lands on it.
      const handsOver = element === target && point.ghost !== null;
      const animation = element.animate(handsOver ? [
        { opacity: 0 },
        { opacity: 0 },
      ] : [
        { transform: `translate(${dx}px, ${dy}px) scale(${DIVE_SCALE})`, opacity: 0 },
        { opacity: 1, offset: element === target ? .3 : .55 },
        { transform: 'translate(0, 0) scale(1)', opacity: 1 },
      ], { duration: DIVE_MS, easing: LOG_SECOND, fill: 'backwards' });
      animation.currentTime = elapsed;
      animations.push(animation);
    }
    let active = true;
    const clear = () => {
      root.classList.remove('portal-surfacing');
      item?.classList.remove('portal-dive-target');
    };
    void Promise.all(animations.map((animation) => animation.finished.catch(() => {})))
      .then(() => { if (active) { surfacing = null; clear(); } });
    return () => {
      active = false;
      for (const animation of animations) animation.cancel();
      clear();
    };
  }, [container, mounted]);
}
