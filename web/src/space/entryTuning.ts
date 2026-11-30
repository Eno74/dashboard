/**
 * Intensity of the start ↔ dashboard camera move, in one place: change a value here to tune the entry. The
 * sky depths reach the CSS camera rules (styles/shared.css) through the custom properties `applyEntryTuning`
 * sets on the page root, so no value is repeated in CSS.
 */

/** Entry camera move. The cards land at LAND_AT × ENTRY_MS + WIDGET_SPREAD_MS + WIDGET_MS (≈ 1.25 s here). */
export const ENTRY_MS = 950;
/** Camera ease of the entry: accelerates, then brakes into the landing. */
export const ENTRY_EASE = 'cubic-bezier(.7, 0, .2, 1.08)';
/** Start screen's exit; the route changes after it, so the effects play over the dashboard. */
export const START_EXIT_MS = 320;
/** Share of ENTRY_MS at which the camera lands and the cards start to arrive. */
export const LAND_AT = 0.7;

/** Sky depth on the dashboard (the start screen sits at 1.04): how far the camera pushes in. */
export const DASHBOARD_DEPTH = 1.24;
/** The nebula's depth on the dashboard; below DASHBOARD_DEPTH, so it lags behind the stars (parallax). */
export const NEBULA_DASHBOARD_DEPTH = 1.1;

/** Bright stars (peak light at least this) that get a trail: higher means fewer trails. */
export const STREAK_MIN_LIGHT = 0.55;
/**
 * Each trail runs from where its star was this long ago to where it is now, so trails grow with the camera's
 * speed and fade out as it lands.
 */
export const STREAK_TRAIL_MS = 200;
/** Trail opacity at the head (it fades toward the tail). The dimming darkens trails with their stars. */
export const STREAK_OPACITY = 0.8;
/** Trail line width multiplier (1 = 1.6 / 2.4 CSS px by brightness). */
export const STREAK_WIDTH = 0.6;
/** How long the star dots dim, centred on the camera's fastest moment. */
export const DOTS_DIM_MS = 560;
/** How far the star dots fade while the trails show (1 = not at all). */
export const STAR_DOTS_DIM = 0.8;

/** Peak opacity of the galactic core's bloom at landing. */
export const BLOOM_OPACITY = 0.3;
/** Peak opacity of the exposure lift around the vanishing point at landing. */
export const FLARE_OPACITY = 0.08;
/** Bloom and lift fade-out. */
export const BLOOM_MS = 520;

/** Cards' start size, deep along the camera's axis (1 = no travel). */
export const WIDGET_START_SCALE = 0.8;
/** One card's flight, both directions. */
export const WIDGET_MS = 480;
/** Nearest card first, the farthest this much later (the return mirrors it). */
export const WIDGET_SPREAD_MS = 100;

/** Return: the cards recede, the search heads back, then the camera pulls back for RETURN_MS. */
export const RETURN_MS = 950;
/** Return camera ease: the pre-#68 camera curve. Its overshoot stays above scale 1. */
export const RETURN_EASE = 'cubic-bezier(.7, 0, .2, 1.08)';
/** The search's trip back to its start-screen place, once the cards have receded (pre-#68). */
export const SEARCH_RETURN_MS = 600;

/**
 * The search bar keeps its pre-#68 speed. On entry it dips in place for SEARCH_DIP_MS (the route changes at
 * START_EXIT_MS, and the dashboard's search carries the same dip on without a seam), then flies to the top in
 * SEARCH_ARRIVE_MS. On return the start search settles from where the dashboard's left it in SEARCH_SETTLE_MS.
 */
export const SEARCH_DIP_MS = 950;
export const SEARCH_ARRIVE_MS = 560;
export const SEARCH_SETTLE_MS = 950;
/** Share of SEARCH_ARRIVE_MS after which the cards start: the search is nearly in its final place by then. */
export const CARDS_AT_SEARCH_ARRIVAL = 0.85;
/** Opacity of the return's trails at the head. */
export const RETURN_STREAK_OPACITY = 0.5;

/** Hands the CSS its values; called once before the first render. */
export function applyEntryTuning(root: HTMLElement): void {
  root.style.setProperty('--dashboard-depth', String(DASHBOARD_DEPTH));
  root.style.setProperty('--nebula-dashboard-depth', String(NEBULA_DASHBOARD_DEPTH));
}
