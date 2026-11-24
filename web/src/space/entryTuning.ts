/**
 * The dashboard cards' entrance and exit around the start ↔ dashboard camera move (portalTransition.ts): change
 * a value here to tune it. The cards start when the dashboard appears, which is when the camera has landed.
 */

/** Cards' start size, deep along the camera's axis (1 = no travel). */
export const WIDGET_START_SCALE = 0.8;
/** One card's flight, both directions. */
export const WIDGET_MS = 480;
/** Nearest card first, the farthest this much later (the return mirrors it). */
export const WIDGET_SPREAD_MS = 100;
