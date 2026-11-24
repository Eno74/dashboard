import { brightStars, GALACTIC_CORE, STAR_HUES, type SkyStar, skyUnit } from './spaceSky.ts';
import { shownSky } from './useSpaceSky.ts';

/**
 * Light-speed effects on the shared sky for the start ↔ dashboard camera move. Each effect is a layer drawn
 * once, right after the move's first frame, and played by compositor animations (transform and opacity) dated
 * back to the move's start; it is removed when they end. The sky bitmaps are neither redrawn nor touched.
 * Callers skip it for `prefers-reduced-motion`, and without a drawn sky (no WebGL) nothing plays.
 */

/** Overlay canvases hold at most about this many pixels: they show blurred, moving light, never detail. */
const OVERLAY_PIXELS = 1920 * 1080;
/** Stars dimmer than this are left out of the effects: they cost most of the drawing and add little. */
const MIN_LIGHT = 0.25;
/** Streak length as a share of the star's distance from the vanishing point. */
const STRETCH = 0.5;
/** Streak segments from tail to head; each one is brighter and wider than the last. */
const TAPER = [0.06, 0.2, 0.5, 1];
/** Brightness levels a streak falls into (by the star's peak light): its opacity and width in CSS pixels. */
const LEVELS = [
  { below: 0.5, alpha: 0.35, width: 1.1 },
  { below: 0.9, alpha: 0.7, width: 1.6 },
  { below: Number.POSITIVE_INFINITY, alpha: 1, width: 2.4 },
];
/** Lateral colour shift of the landing's fringe at the screen edge, as a share of the distance from the centre. */
const FRINGE = 0.009;
/** Soft discs (bloom, flare) are drawn this many pixels across and stretched by the compositor. */
const GLOW_PIXELS = 256;
/** The galactic core's bloom: warm white fading out. */
const BLOOM_GRADIENT = [
  [0, '#fff6ea'],
  [0.1, '#ffe2c0e0'],
  [0.3, '#f6bc8c78'],
  [0.6, '#d0946c24'],
  [1, '#c8906a00'],
] as const;
/** The landing's exposure: a warm lift around the vanishing point, fading toward the edges. */
const FLARE_GRADIENT = [
  [0, '#fff3e4'],
  [0.25, '#ffd9b880'],
  [0.6, '#b08cff1c'],
  [1, '#8070ff00'],
] as const;

type Point = { x: number; y: number };
type Rgb = readonly [r: number, g: number, b: number];

interface Scene {
  sky: HTMLElement;
  stars: SkyStar[];
  origin: Point;
  width: number;
  height: number;
  /** CSS pixels per sky unit (skyUnit). */
  unit: number;
}

/** One animation of `play`: a layer it drew (removed afterwards) or a sky layer it only animates (`keep`). */
interface Shot {
  layer: HTMLCanvasElement | null;
  keyframes: Keyframe[];
  options: KeyframeAnimationOptions;
  keep?: boolean;
}

/** The effects' stars for one sky box, kept until the box or the sky changes. */
let cached: { key: string; stars: SkyStar[] } | null = null;

function scene(): Scene | null {
  const sky = document.querySelector<HTMLElement>('.app-space');
  const drawn = shownSky();
  if (!sky || !drawn) return null;
  for (const old of sky.querySelectorAll('.app-space-warp, .app-space-bloom')) old.remove();
  const width = sky.clientWidth;
  const height = sky.clientHeight;
  const key = `${width}×${height} ${drawn.width}×${drawn.height}`;
  if (cached?.key !== key) {
    cached = { key, stars: brightStars(width, height, drawn).filter((star) => star.light >= MIN_LIGHT) };
  }
  // The camera's vanishing point (`--portal-x/y`, the centre when unset), in the sky's own pixels.
  const [x = width / 2, y = height / 2] = getComputedStyle(sky).transformOrigin.split(' ').map(Number.parseFloat);
  return { sky, stars: cached.stars, origin: { x, y }, width, height, unit: skyUnit(width, height, drawn) };
}

/** A canvas covering the sky at up to OVERLAY_PIXELS × `resolution`, drawn in CSS pixels. */
function layer({ sky, width, height }: Scene, resolution: number) {
  const canvas = document.createElement('canvas');
  canvas.className = 'app-space-warp';
  const scale = Math.min(window.devicePixelRatio || 1, Math.sqrt(OVERLAY_PIXELS / (width * height))) * resolution;
  canvas.width = Math.round(width * scale);
  canvas.height = Math.round(height * scale);
  const context = canvas.getContext('2d');
  if (context) {
    context.scale(scale, scale);
    sky.append(canvas);
  }
  return { canvas, context };
}

const rgba = ([r, g, b]: Rgb, alpha: number) =>
  `rgb(${Math.round(r * 255)} ${Math.round(g * 255)} ${Math.round(b * 255)} / ${alpha})`;

/**
 * Radial streaks through the bright stars, fading from the star toward a tail `stretch` of its distance from
 * the vanishing point: negative trails inward (moving out), positive outward (moving in). Stars are batched by
 * colour, brightness and segment, so the whole layer takes a few dozen strokes.
 */
function streaks(scene: Scene, stretch: number): HTMLCanvasElement | null {
  // Motion-blurred light: a lower resolution keeps the one-off raster cheap on a slow GPU.
  const { canvas, context } = layer(scene, 0.6);
  if (!context) return null;
  context.globalCompositeOperation = 'lighter';
  const { origin } = scene;
  for (const [hue, [, r, g, b]] of STAR_HUES.entries()) {
    for (const level of LEVELS) {
      const segments = TAPER.map((alpha) => ({ alpha, path: new Path2D() }));
      for (const star of scene.stars) {
        if (star.hue !== hue || LEVELS.find((l) => star.light < l.below) !== level) continue;
        const dx = (star.x - origin.x) * stretch;
        const dy = (star.y - origin.y) * stretch;
        for (const [i, { path }] of segments.entries()) {
          path.moveTo(star.x + dx * (1 - i / TAPER.length), star.y + dy * (1 - i / TAPER.length));
          path.lineTo(star.x + dx * (1 - (i + 1) / TAPER.length), star.y + dy * (1 - (i + 1) / TAPER.length));
        }
      }
      for (const [i, { alpha, path }] of segments.entries()) {
        context.strokeStyle = rgba([r, g, b], level.alpha * alpha);
        context.lineWidth = level.width * (0.5 + (0.5 * (i + 1)) / TAPER.length);
        context.stroke(path);
      }
    }
  }
  return canvas;
}

/**
 * The landing's chromatic fringe: a red copy of the bright stars shifted outward and a blue one inward, by
 * FRINGE of their distance from the vanishing point, stronger toward the screen edge.
 */
function fringe(scene: Scene): HTMLCanvasElement | null {
  const { canvas, context } = layer(scene, 0.5);
  if (!context) return null;
  context.globalCompositeOperation = 'lighter';
  const { origin } = scene;
  const reach = Math.hypot(scene.width, scene.height) / 2;
  for (const [rgb, shift] of [
    [[1, 0.3, 0.25], 1 + FRINGE],
    [[0.3, 0.6, 1], 1 - FRINGE],
  ] as const) {
    const levels = [0.25, 0.5, 0.75, 1].map((alpha) => ({ alpha, path: new Path2D() }));
    for (const star of scene.stars) {
      const dx = star.x - origin.x;
      const dy = star.y - origin.y;
      const t = Math.min(1, Math.max(0, (Math.hypot(dx, dy) / reach - 0.25) / 0.6));
      const strength = Math.min(1, star.light * 1.5) * t * t * (3 - 2 * t);
      const path = levels.find((level) => strength <= level.alpha)?.path;
      if (strength < 0.1 || !path) continue;
      const radius = Math.max(1.4, star.sigma * 2.6);
      const x = origin.x + dx * shift;
      const y = origin.y + dy * shift;
      path.moveTo(x + radius, y);
      path.arc(x, y, radius, 0, 2 * Math.PI);
    }
    for (const { alpha, path } of levels) {
      context.fillStyle = rgba(rgb, alpha);
      context.fill(path);
    }
  }
  return canvas;
}

/**
 * A small canvas holding one soft disc (a radial gradient centred at `cx`,`cy` of `width`×`height` pixels), for
 * the compositor to stretch: a canvas is shown as a texture, never rasterized again at its displayed size.
 */
function glow(width: number, height: number, cx: number, cy: number, radius: number, stops: readonly (readonly [number, string])[]) {
  const canvas = document.createElement('canvas');
  const context = canvas.getContext('2d');
  if (!context) return null;
  canvas.width = width;
  canvas.height = height;
  const gradient = context.createRadialGradient(cx, cy, 0, cx, cy, radius);
  for (const [stop, colour] of stops) gradient.addColorStop(stop, colour);
  context.fillStyle = gradient;
  context.fillRect(0, 0, width, height);
  return canvas;
}

/** Light over the galactic core, stretched along the band, on the nebula's layer so it stays on the core. */
function bloom(scene: Scene): HTMLCanvasElement | null {
  const far = scene.sky.querySelector('.app-space-far');
  const middle = GLOW_PIXELS / 2;
  const canvas = far && glow(GLOW_PIXELS, GLOW_PIXELS, middle, middle, middle, BLOOM_GRADIENT);
  if (!far || !canvas) return null;
  const width = 0.9 * Math.max(scene.width, scene.height);
  const height = 0.5 * width;
  canvas.className = 'app-space-bloom';
  Object.assign(canvas.style, {
    width: `${width}px`,
    height: `${height}px`,
    left: `${scene.width / 2 + GALACTIC_CORE.x * scene.unit - width / 2}px`,
    top: `${scene.height / 2 + GALACTIC_CORE.y * scene.unit - height / 2}px`,
  });
  far.append(canvas);
  return canvas;
}

/** The landing's exposure lift around the vanishing point, over the whole sky. */
function flare({ sky, width, height, origin }: Scene): HTMLCanvasElement | null {
  const across = GLOW_PIXELS / width;
  const canvas = glow(GLOW_PIXELS, Math.round(height * across), origin.x * across, origin.y * across, 0.6 * Math.hypot(width, height) * across, FLARE_GRADIENT);
  if (!canvas) return null;
  canvas.className = 'app-space-warp';
  sky.append(canvas);
  return canvas;
}

/**
 * Builds the effect layers once the frame that starts the camera move is out (drawing them in the same task
 * would hold that frame back), dates their animations back to now so they keep step with the camera, and
 * removes each drawn layer when its animation ends. A detached canvas keeps its pixels until it is
 * garbage-collected, so each one is emptied first.
 */
function play(build: (scene: Scene) => Shot[]): void {
  if (!shownSky()) return;
  const start = document.timeline.currentTime;
  requestAnimationFrame(() =>
    setTimeout(() => {
      const at = scene();
      if (!at) return;
      for (const { layer, keyframes, options, keep } of build(at)) {
        if (!layer) continue;
        const animation = layer.animate(keyframes, options);
        animation.startTime = start;
        if (keep) continue;
        const discard = () => {
          layer.width = 0;
          layer.height = 0;
          layer.remove();
        };
        void animation.finished.then(discard, discard);
      }
    }),
  );
}

/**
 * Entry, for a straight camera push of `ms` toward the vanishing point (ENTRY_EASE in portalTransition.ts:
 * 10% at 29%, fastest at 44%, 95% at 72%). The stars stretch into long streaks that race outward faster and
 * faster while the dots themselves dim, then, as the camera lands, the stars snap back with a warm exposure
 * lift, a bloom from the galactic core and a chromatic fringe at the edges that settles.
 */
export function warpIn(ms: number): void {
  const land = 0.72 * ms;
  const turn = `rotate(${GALACTIC_CORE.angle}deg)`;
  play((at) => [
    {
      layer: streaks(at, -STRETCH),
      keyframes: [
        { opacity: 0, transform: 'scale(.8)' },
        { opacity: 0.6, transform: 'scale(.88)', offset: 0.22 },
        { opacity: 1, transform: 'scale(1.1)', offset: 0.46 },
        { opacity: 0.85, transform: 'scale(1.45)', offset: 0.72 },
        { opacity: 0.3, transform: 'scale(1.65)', offset: 0.89 },
        { opacity: 0, transform: 'scale(1.75)' },
      ],
      options: { duration: 0.8 * ms, delay: 0.06 * ms },
    },
    {
      // The dots give way to their streaks and are back for the landing.
      layer: at.sky.querySelector<HTMLCanvasElement>('.app-space-stars'),
      keyframes: [
        { opacity: 1 },
        { opacity: 1, offset: 0.18 },
        { opacity: 0.3, offset: 0.42 },
        { opacity: 0.3, offset: 0.66 },
        { opacity: 1, offset: 0.76 },
        { opacity: 1 },
      ],
      options: { duration: ms },
      keep: true,
    },
    {
      layer: flare(at),
      keyframes: [
        { opacity: 0, easing: 'cubic-bezier(.3, 0, .6, 1)' },
        { opacity: 0.26, offset: 0.14, easing: 'cubic-bezier(.2, .7, .3, 1)' },
        { opacity: 0 },
      ],
      options: { duration: 0.45 * ms, delay: land },
    },
    {
      layer: fringe(at),
      keyframes: [
        { opacity: 0, transform: 'scale(1.006)' },
        { opacity: 0.9, transform: 'scale(1.004)', offset: 0.12 },
        { opacity: 0, transform: 'scale(1)' },
      ],
      options: { duration: 0.4 * ms, delay: land, easing: 'cubic-bezier(.25, .7, .35, 1)' },
    },
    {
      layer: bloom(at),
      keyframes: [
        { opacity: 0, transform: `${turn} scale(.55)`, easing: 'cubic-bezier(.3, 0, .4, 1)' },
        { opacity: 1, transform: `${turn} scale(.85)`, offset: 0.2, easing: 'cubic-bezier(.2, .6, .35, 1)' },
        { opacity: 0, transform: `${turn} scale(1.2)` },
      ],
      options: { duration: 0.6 * ms, delay: land },
    },
  ]);
}

/** Return, for a camera move of `ms` back out: softer streaks trailing outward as the stars fall back in. */
export function warpOut(ms: number): void {
  play((at) => [
    {
      layer: streaks(at, STRETCH),
      keyframes: [
        { opacity: 0, transform: 'scale(1.2)' },
        { opacity: 0.55, transform: 'scale(1)', offset: 0.4 },
        { opacity: 0, transform: 'scale(.85)' },
      ],
      options: { duration: 0.8 * ms, delay: 0.05 * ms },
    },
  ]);
}
