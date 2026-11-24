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
const MIN_LIGHT = 0.4;
/** Streak length as a share of the star's distance from the vanishing point. */
const STRETCH = 0.28;
/** Streak segments from tail to head; each one is brighter and wider than the last. */
const TAPER = [0.1, 0.25, 0.55, 1];
/** Brightness levels a streak falls into (by the star's peak light): its opacity and width in CSS pixels. */
const LEVELS = [
  { below: 0.8, alpha: 0.45, width: 1.2 },
  { below: Number.POSITIVE_INFINITY, alpha: 0.85, width: 1.8 },
];
/** Lateral colour shift of the landing's fringe at the screen edge, as a share of the distance from the centre. */
const FRINGE = 0.0045;
/** The core's bloom: a disc this many pixels across, warm white fading out. */
const BLOOM_PIXELS = 256;
const BLOOM_GRADIENT = [
  [0, '#ffeedd'],
  [0.12, '#ffd6b0a8'],
  [0.32, '#f0b48a50'],
  [0.62, '#c8906a1a'],
  [1, '#c8906a00'],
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
  const { canvas, context } = layer(scene, 1);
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
        context.lineWidth = level.width * (0.55 + (0.45 * (i + 1)) / TAPER.length);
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
      const t = Math.min(1, Math.max(0, (Math.hypot(dx, dy) / reach - 0.3) / 0.7));
      const strength = Math.min(1, star.light) * t * t * (3 - 2 * t);
      const path = levels.find((level) => strength <= level.alpha)?.path;
      if (strength < 0.1 || !path) continue;
      const radius = Math.max(1.2, star.sigma * 2.2);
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

/** A soft disc of light the compositor stretches over the galactic core, along the band, on the nebula's layer. */
function bloom(scene: Scene): HTMLCanvasElement | null {
  const far = scene.sky.querySelector('.app-space-far');
  const canvas = document.createElement('canvas');
  const context = canvas.getContext('2d');
  if (!far || !context) return null;
  // Small: a canvas is shown as a texture, never rasterized again at its displayed size.
  canvas.width = BLOOM_PIXELS;
  canvas.height = BLOOM_PIXELS;
  const middle = BLOOM_PIXELS / 2;
  const gradient = context.createRadialGradient(middle, middle, 0, middle, middle, middle);
  for (const [stop, colour] of BLOOM_GRADIENT) gradient.addColorStop(stop, colour);
  context.fillStyle = gradient;
  context.fillRect(0, 0, BLOOM_PIXELS, BLOOM_PIXELS);
  const width = 0.65 * Math.max(scene.width, scene.height);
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

/**
 * Builds the effect layers once the frame that starts the camera move is out (drawing them in the same task
 * would hold that frame back), dates their animations back to now so they keep step with the camera, and
 * removes each layer when its animation ends. A detached canvas keeps its pixels until it is garbage-collected,
 * so each one is emptied first.
 */
function play(build: (scene: Scene) => [HTMLCanvasElement | null, Keyframe[], KeyframeAnimationOptions][]): void {
  if (!shownSky()) return;
  const start = document.timeline.currentTime;
  requestAnimationFrame(() =>
    setTimeout(() => {
      const at = scene();
      if (!at) return;
      for (const [canvas, keyframes, options] of build(at)) {
        if (!canvas) continue;
        const animation = canvas.animate(keyframes, options);
        animation.startTime = start;
        const discard = () => {
          canvas.width = 0;
          canvas.height = 0;
          canvas.remove();
        };
        void animation.finished.then(discard, discard);
      }
    }),
  );
}

/**
 * Entry, for a camera move of `ms` toward the vanishing point: the stars streak outward while the camera is
 * fastest, then, as it lands, the galactic core blooms once and a slight chromatic fringe at the edges settles.
 * Timings are shares of `ms`, following the camera's ease (`--sky-ease`): fastest at about 47%, landed by 75%.
 * Each layer is on screen only while it shows: every full-screen layer is a full-screen blend per frame.
 */
export function warpIn(ms: number): void {
  const land = 0.72 * ms;
  const turn = `rotate(${GALACTIC_CORE.angle}deg)`;
  play((at) => [
    [
      streaks(at, -STRETCH),
      [
        { opacity: 0, transform: 'scale(.94)' },
        { opacity: 0.35, transform: 'scale(.99)', offset: 0.25 },
        { opacity: 1, transform: 'scale(1.1)', offset: 0.46 },
        { opacity: 0.3, transform: 'scale(1.2)', offset: 0.72 },
        { opacity: 0, transform: 'scale(1.25)' },
      ],
      { duration: 0.56 * ms, delay: 0.22 * ms },
    ],
    [
      fringe(at),
      [
        { opacity: 0, transform: 'scale(1.004)' },
        { opacity: 0.6, transform: 'scale(1.003)', offset: 0.12 },
        { opacity: 0, transform: 'scale(1)' },
      ],
      { duration: 0.36 * ms, delay: 0.74 * ms, easing: 'cubic-bezier(.25, .7, .35, 1)' },
    ],
    [
      bloom(at),
      [
        { opacity: 0, transform: `${turn} scale(.6)`, easing: 'cubic-bezier(.3, 0, .4, 1)' },
        { opacity: 0.9, transform: `${turn} scale(.85)`, offset: 0.2, easing: 'cubic-bezier(.2, .6, .35, 1)' },
        { opacity: 0, transform: `${turn} scale(1.15)` },
      ],
      { duration: 0.5 * ms, delay: land },
    ],
  ]);
}

/** Return, for a camera move of `ms` back out: softer streaks trailing outward as the stars fall back in. */
export function warpOut(ms: number): void {
  play((at) => [
    [
      streaks(at, STRETCH),
      [
        { opacity: 0, transform: 'scale(1.1)' },
        { opacity: 0.45, transform: 'scale(1)', offset: 0.46 },
        { opacity: 0, transform: 'scale(.9)' },
      ],
      { duration: 0.56 * ms, delay: 0.22 * ms },
    ],
  ]);
}
