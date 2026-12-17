import { useLayoutEffect, type RefObject } from 'react';
import { pageHash, START_HASH } from '../lib/route.ts';
import {
  CARDS_AT_SEARCH_ARRIVAL,
  ENTRY_EASE,
  ENTRY_MS,
  LAND_AT,
  RETURN_EASE,
  RETURN_MS,
  SEARCH_ARRIVE_MS,
  SEARCH_DIP_MS,
  SEARCH_RETURN_MS,
  SEARCH_SETTLE_MS,
  START_EXIT_MS,
  WIDGET_MS,
  WIDGET_SPREAD_MS,
  WIDGET_START_SCALE,
} from './entryTuning.ts';
import { warpIn, warpOut } from './skyWarp.ts';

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
/** Ease-out only, both ways (easeOutCubic): a sharper curve seemed to start halfway. */
const WIDGET_EASING = 'cubic-bezier(.33, 1, .68, 1)';
/** The search's in-place dip as the camera passes it (pre-#68), as scale keyframes over SEARCH_DIP_MS. */
const SEARCH_DIP = [
  { scale: 1, offset: 0 },
  { scale: 0.68, offset: 0.28 },
  { scale: 1, offset: 1 },
];
const SEARCH_DIP_EASE = 'cubic-bezier(.55, 0, .25, 1)';
/** The dashboard search's flight to the top, and the return search's trip back (pre-#68). */
const SEARCH_FLIGHT_EASE = 'cubic-bezier(.22, 1, .36, 1)';
/** The start search's dip, which the dashboard's search continues after the route change. */
let dip: Animation | null = null;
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
function logPart(from: number, to: number, steps = 24): string {
  const f = (x: number) => Math.log1p(LOG_K * (1 - (1 - x) ** LOG_SETTLE)) / Math.log1p(LOG_K);
  const points = Array.from({ length: steps + 1 }, (_, i) => {
    const y = (f(from + (to - from) * (i / steps)) - f(from)) / (f(to) - f(from));
    return y.toFixed(4);
  });
  return `linear(${points.join(', ')})`;
}
/** First half of the trip, either way: the screen being left, and the sky moving with it. */
const LOG_FIRST = logPart(0, .5);
/** Second half: the screen arriving. */
const LOG_SECOND = logPart(.5, 1);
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

/** Transform of an element blown up `scale` times around the vanishing point. */
function inFront(element: Element, point: { x: number; y: number }, scale: number): string {
  const c = centerOf(element);
  return `translate(${(c.x - point.x) * (scale - 1)}px, ${(c.y - point.y) * (scale - 1)}px) scale(${scale})`;
}
/** Widget centre the camera dived into (viewport coordinates at dashboard scroll `scrollY`), for the page entrance and its exit. */
let dive: { hash: string; x: number; y: number; scrollY: number; at: number } | null = null;

/** The dive origin, only while on the page it dived into (any of its sub-pages). */
function currentDive() {
  return dive?.hash === pageHash(location.hash) ? dive : null;
}
/** Vanishing point the page collapsed into and the dashboard scroll to restore, for the dashboard's re-entry. */
let surfacing: { x: number; y: number; scrollY: number; at: number } | null = null;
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

/**
 * Starts the entry: keeps the search origin for the dashboard mount, sends the start screen past the camera,
 * and paces the sky's push and its warp (the route changes after START_EXIT_MS).
 */
export function preparePortal(rect: DOMRect): void {
  const x = rect.left + rect.width / 2;
  const y = rect.top + rect.height / 2;
  portal = { x, y, width: rect.width, height: rect.height, at: performance.now() };
  // The sky zooms toward the search box; the return zooms back out from the same point.
  const sky = document.querySelector<HTMLElement>('.app-space');
  sky?.style.setProperty('--portal-x', `${x}px`);
  sky?.style.setProperty('--portal-y', `${y}px`);
  paceSky(ENTRY_MS, ENTRY_EASE);
  warpIn(ENTRY_MS);
  // Project stationary world objects through one moving camera/vanishing point: the start screen rushes
  // past it, quickly, so the warp has the screen to itself.
  for (const element of document.querySelectorAll<HTMLElement>('.start .clock, .start .start-greeting, .start .links, .start .start-weather')) {
    element.animate([
      { transform: 'translate(0, 0) scale(1)', opacity: 1 },
      { transform: inFront(element, { x, y }, 3), opacity: 0 },
    ], { duration: START_EXIT_MS, easing: 'cubic-bezier(.35, 0, .85, .45)', fill: 'forwards' });
  }
}

/**
 * Dips the start search in place for SEARCH_DIP_MS. The route changes earlier (START_EXIT_MS); the dashboard's
 * search then plays the rest of the same dip on the same clock, so the two read as one continuous move.
 */
export function dipSearch(search: HTMLElement): void {
  dip = search.animate(
    SEARCH_DIP.map(({ scale, offset }) => ({ transform: `scale(${scale})`, offset, easing: SEARCH_DIP_EASE })),
    { duration: SEARCH_DIP_MS, fill: 'forwards' },
  );
}

/**
 * Brings the dashboard in: the search flies from its start-screen place to the top, and once it has nearly
 * arrived (CARDS_AT_SEARCH_ARRIVAL) the widgets come out of the depth along the camera's axis, nearest the
 * vanishing point first. Animates inner frames, never the transforms owned by react-grid-layout.
 */
export function useWidgetEntrance(container: RefObject<HTMLDivElement | null>, mounted: boolean): void {
  useLayoutEffect(() => {
    if (!mounted || portal === null || performance.now() - portal.at > 2500) return;
    if (window.matchMedia('(prefers-reduced-motion: reduce)').matches) return;
    const origin = portal;
    const land = Math.max(0, origin.at + LAND_AT * ENTRY_MS - performance.now());
    const animations: Animation[] = [];
    const root = container.current;
    root?.classList.add('portal-widgets');
    const frames = Array.from(container.current?.querySelectorAll<HTMLElement>('.widget-frame') ?? []);
    const search = root?.closest('.dashboard')?.querySelector<HTMLElement>('.search');
    // Cards start once the search has nearly reached its place: on the search's own clock when it flies.
    let cardsDelay = land;
    let cardsStart: CSSNumberish | null = null;
    const destination = search?.getBoundingClientRect();
    if (search && destination) {
      // The rest of the start search's dip at its place on the start screen, then the flight to the top; dated
      // to the dip's start, so the frames either side of the route change match.
      const at = `translate(${origin.x - destination.left - destination.width / 2}px, ${origin.y - destination.top - destination.height / 2}px)`;
      const sx = origin.width / destination.width;
      const sy = origin.height / destination.height;
      const total = SEARCH_DIP_MS + SEARCH_ARRIVE_MS;
      const flight = search.animate([
        ...SEARCH_DIP.map(({ scale, offset }, i) => ({
          transform: `${at} scale(${sx * scale}, ${sy * scale})`,
          offset: (offset * SEARCH_DIP_MS) / total,
          easing: i === SEARCH_DIP.length - 1 ? SEARCH_FLIGHT_EASE : SEARCH_DIP_EASE,
        })),
        { transform: 'translate(0, 0) scale(1)', offset: 1 },
      ], { duration: total });
      if (dip?.startTime != null) flight.startTime = dip.startTime;
      animations.push(flight);
      cardsDelay = SEARCH_DIP_MS + CARDS_AT_SEARCH_ARRIVAL * SEARCH_ARRIVE_MS;
      cardsStart = flight.startTime;
    }
    const distance = (frame: HTMLElement) => { const c = centerOf(frame); return Math.hypot(c.x - origin.x, c.y - origin.y); };
    const farthest = Math.max(1, ...frames.map(distance));
    for (const frame of frames) {
      // Opacity shares the motion's easing, so a card fades in with its approach (the exit plays it backwards).
      const card = frame.animate([
        { transform: inFront(frame, origin, WIDGET_START_SCALE), opacity: 0 },
        { transform: 'translate(0, 0) scale(1)', opacity: 1 },
      ], { duration: WIDGET_MS, delay: cardsDelay + (distance(frame) / farthest) * WIDGET_SPREAD_MS, easing: WIDGET_EASING, fill: 'backwards' });
      if (cardsStart !== null) card.startTime = cardsStart;
      animations.push(card);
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

/** Sends the widgets back into the depth, then follows the search back to the start plane. */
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
  let navigating = false;
  try {
    // Mirror of the entrance: the same projection, duration and ease-out, farthest card first.
    const distance = (frame: HTMLElement) => { const c = centerOf(frame); return Math.hypot(c.x - destination.x, c.y - destination.y); };
    const farthest = Math.max(1, ...frames.map(distance));
    for (const frame of frames) {
      animations.push(frame.animate([
        { transform: 'translate(0, 0) scale(1)', opacity: 1 },
        { transform: inFront(frame, destination, WIDGET_START_SCALE), opacity: 0 },
      ], { duration: WIDGET_MS, delay: (1 - distance(frame) / farthest) * WIDGET_SPREAD_MS, easing: WIDGET_EASING, fill: 'forwards' }));
    }
    // Enlarge while the widgets recede, then travel to the start position, then hand over (still enlarged) to
    // the start screen, which shrinks it.
    const receded = WIDGET_MS + WIDGET_SPREAD_MS;
    const move = `translate(${destination.x - x}px, ${destination.y - y}px)`;
    const fit = `scale(${(destination.width / rect.width) * SEARCH_ENLARGE}, ${(destination.height / rect.height) * SEARCH_ENLARGE})`;
    animations.push(search.animate([
      { transform: 'translate(0, 0) scale(1)', offset: 0, easing: 'cubic-bezier(.55, 0, .25, 1)' },
      { transform: `translate(0, 0) scale(${SEARCH_ENLARGE})`, offset: receded / (receded + SEARCH_RETURN_MS), easing: SEARCH_FLIGHT_EASE },
      { transform: `${move} ${fit}`, offset: 1 },
    ], { duration: receded + SEARCH_RETURN_MS, fill: 'forwards' }));
    await Promise.all(animations.map((animation) => animation.finished));
    if (!signal.aborted) {
      returning = destination;
      navigating = true;
      location.hash = START_HASH;
    }
  } catch {
    // Navigation cancels the transition, never redirects back after unmount.
  } finally {
    signal.removeEventListener('abort', cancel);
    // Keep the widgets and the bar hidden until the start route takes over (hashchange is asynchronous).
    if (!navigating) root?.classList.remove('portal-returning');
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
    paceSky(RETURN_MS, RETURN_EASE);
    warpOut(RETURN_MS);
    for (const element of document.querySelectorAll<HTMLElement>('.start .clock, .start .start-greeting, .start .links, .start .start-weather')) {
      const bounds = element.getBoundingClientRect();
      const sky = element.classList.contains('space-sky');
      const links = element.classList.contains('links');
      const weather = element.classList.contains('start-weather');
      const scale = sky ? 2.2 : 3;
      const delay = links ? 100 : weather ? 60 : sky ? 0 : 25;
      animations.push(element.animate([
        {
          transform: `translate(${(bounds.left + bounds.width / 2 - x) * (scale - 1)}px, ${(bounds.top + bounds.height / 2 - y) * (scale - 1)}px) scale(${scale})`,
          opacity: 0,
          filter: sky ? 'blur(0px)' : 'blur(5px)',
        },
        { transform: 'translate(0, 0) scale(1)', opacity: 1, filter: 'blur(0px)' },
      ], {
        duration: RETURN_MS,
        delay,
        fill: 'backwards',
        easing: 'cubic-bezier(.25, .6, .3, 1)',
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
    ], { duration: SEARCH_SETTLE_MS, easing: 'cubic-bezier(.55, 0, .25, 1)' }));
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
  // Coming back must not replay the start-screen entrance; the origin stays for the start return.
  if (portal) portal.at = Number.NEGATIVE_INFINITY;
  const item = frame.closest('.widget');
  root.classList.add('portal-diving');
  item?.classList.add('portal-dive-target');
  const animations: Animation[] = [];
  const cancel = () => { for (const animation of animations) animation.cancel(); };
  signal.addEventListener('abort', cancel, { once: true });
  let navigating = false;
  try {
    paceSky(DIVE_MS, LOG_FIRST);
    for (const element of diveTargets(root)) {
      const c = centerOf(element);
      const dx = (c.x - x) * (DIVE_SCALE - 1);
      const dy = (c.y - y) * (DIVE_SCALE - 1);
      animations.push(element.animate([
        { transform: 'translate(0, 0) scale(1)', opacity: 1 },
        { opacity: 1, offset: element === frame ? .7 : .45 },
        { transform: `translate(${dx}px, ${dy}px) scale(${DIVE_SCALE})`, opacity: 0 },
      ], { duration: DIVE_MS, easing: LOG_FIRST, fill: 'forwards' }));
    }
    await Promise.all(animations.map((animation) => animation.finished));
    if (!signal.aborted) {
      // A sub-page hash ('#/hackathons/attention') dives into its page; the origin belongs to the page.
      const origin = { hash: pageHash(hash), x, y, scrollY: window.scrollY, at: performance.now() };
      dive = origin;
      // Leaving that page drops the origin. route.ts listens to hashchange from app start, before
      // this listener, so the way back to the dashboard (DivePage) still reads it first.
      const clearOnDeparture = (event: HashChangeEvent) => {
        // Moving between the page's own sub-pages stays on the page.
        if (pageHash(new URL(event.oldURL).hash) !== origin.hash || pageHash(location.hash) === origin.hash) return;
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
    if (!navigating) root.classList.remove('portal-diving');
    item?.classList.remove('portal-dive-target');
  }
}

/**
 * Times the sky's next camera move (entry, return, dive), then restores the CSS defaults. Both sky layers and
 * the dimming read `--sky-ms`/`--sky-ease`.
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
 * `panels` selects the page's top-level blocks that fly in: '.card' (DivePage).
 */
export function useDiveArrival(root: RefObject<HTMLElement | null>, panels: string): void {
  useLayoutEffect(() => {
    const origin = currentDive();
    const page = root.current;
    if (!page || origin === null || performance.now() - origin.at > 2500 || reducedMotion()) return;
    page.classList.add('portal-arriving');
    const animations: Animation[] = [];
    for (const panel of page.querySelectorAll<HTMLElement>(panels)) {
      animations.push(panel.animate([
        { transform: inFront(panel, origin, LAND_SCALE), opacity: 0 },
        { transform: 'translate(0, 0) scale(1)', opacity: 1 },
      ], { duration: LAND_MS, easing: LOG_SECOND, fill: 'backwards' }));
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

/**
 * Sends the page's `panels` back out past the camera while the sky pulls back with them
 * (`.portal-leaving` in shared.css), the first half of the trip. DivePage keeps the page
 * on screen until this settles; location.hash has already moved to the dashboard, so
 * `page` names the hash being left.
 */
export async function surfaceToDashboard(root: HTMLElement, panels: string, signal: AbortSignal, page: string): Promise<void> {
  // After a reload or a direct link there is no dive; spread out from the viewport centre.
  const vp = (dive?.hash === pageHash(page) ? dive : null) ?? { x: innerWidth / 2, y: innerHeight / 2, scrollY: 0 };
  if (reducedMotion()) {
    dive = null;
    return;
  }
  const blocks = Array.from(root.querySelectorAll<HTMLElement>(panels));
  const animations: Animation[] = [];
  const cancel = () => { for (const animation of animations) animation.cancel(); };
  signal.addEventListener('abort', cancel, { once: true });
  let left = false;
  try {
    paceSky(LAND_MS, LOG_FIRST);
    root.classList.add('portal-leaving');
    for (const panel of blocks) {
      animations.push(panel.animate([
        { transform: 'translate(0, 0) scale(1)', opacity: 1 },
        { opacity: 1, offset: .45 },
        { transform: inFront(panel, vp, LAND_SCALE), opacity: 0 },
      ], { duration: LAND_MS, easing: LOG_FIRST, fill: 'forwards' }));
    }
    await Promise.all(animations.map((animation) => animation.finished));
    if (!signal.aborted) {
      surfacing = { x: vp.x, y: vp.y, scrollY: vp.scrollY, at: performance.now() };
      dive = null;
      left = true;
    }
  } catch {
    // Returning to the page (browser forward) cancels the exit; the page stays.
  } finally {
    signal.removeEventListener('abort', cancel);
    // Keep the sky at the dashboard depth until the dashboard route takes over.
    if (!left) root.classList.remove('portal-leaving');
  }
}

/** Second half of the way back: the dashboard flies in from in front of the camera when it remounts after surfacing. */
export function useDashboardSurface(container: RefObject<HTMLDivElement | null>, mounted: boolean): void {
  useLayoutEffect(() => {
    const point = surfacing;
    if (!mounted || point === null || performance.now() - point.at > 2500 || reducedMotion()) return;
    const root = container.current?.closest<HTMLElement>('.dashboard');
    if (!root) return;
    // The remounted dashboard starts at the top; put the dived widget back under the vanishing point.
    window.scrollTo(0, point.scrollY);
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
      // The dived widget fades in with the rest: opaque early, it popped up at 1.6x the size it lands at.
      animations.push(element.animate([
        { transform: `translate(${dx}px, ${dy}px) scale(${DIVE_SCALE})`, opacity: 0 },
        { opacity: 1, offset: .55 },
        { transform: 'translate(0, 0) scale(1)', opacity: 1 },
      ], { duration: DIVE_MS, easing: LOG_SECOND, fill: 'backwards' }));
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
