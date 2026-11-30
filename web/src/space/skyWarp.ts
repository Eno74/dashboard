import {
  BLOOM_MS,
  BLOOM_OPACITY,
  DOTS_DIM_MS,
  FLARE_OPACITY,
  LAND_AT,
  RETURN_STREAK_OPACITY,
  STAR_DOTS_DIM,
  START_EXIT_MS,
  STREAK_MIN_LIGHT,
  STREAK_OPACITY,
  STREAK_TRAIL_MS,
  STREAK_WIDTH,
} from './entryTuning.ts';
import { brightStars, GALACTIC_CORE, STAR_HUES, type SkyStar, skyUnit } from './spaceSky.ts';
import { shownSky } from './useSpaceSky.ts';

/**
 * Light-speed effects on the shared sky for the start ↔ dashboard camera move. The glows (bloom, flare) are
 * layers drawn once, right after the move's first frame, and played by compositor animations (transform and
 * opacity) dated back to the move's start. The star trails are redrawn every frame on their own canvas inside
 * the camera. Each layer is removed when it ends; the sky bitmaps are neither redrawn nor touched.
 * Callers skip it for `prefers-reduced-motion`, and without a drawn sky (no WebGL) nothing plays.
 */

/** Overlay canvases hold at most about this many pixels: they show blurred, moving light, never detail. */
const OVERLAY_PIXELS = 1920 * 1080;
/** Trail segments from tail to head; each one is brighter and wider than the last. */
const TAPER = [0.06, 0.2, 0.5, 1];
/** Brightness levels a trail falls into (by the star's peak light): its opacity and width in CSS pixels. */
const LEVELS = [
  { below: 0.9, alpha: 0.7, width: 1.6 * STREAK_WIDTH },
  { below: Number.POSITIVE_INFINITY, alpha: 1, width: 2.4 * STREAK_WIDTH },
];
/** Trails shorter than this (CSS pixels of the sky's box) are not drawn: the dot alone shows there. */
const MIN_TRAIL_PX = 0.5;
/** The dots start to dim this long before the route changes, as the trails grow over the opening dashboard. */
const DIM_LEAD_MS = 60;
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

/** Bright stars of one colour and brightness level, stroked together. */
interface TrailGroup {
  colour: Rgb;
  level: (typeof LEVELS)[number];
  stars: SkyStar[];
}

interface Scene {
  sky: HTMLElement;
  groups: TrailGroup[];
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

/** The trails' stars for one sky box, kept until the box or the sky changes. */
let cached: { key: string; groups: TrailGroup[] } | null = null;

function trailGroups(stars: SkyStar[]): TrailGroup[] {
  const groups: TrailGroup[] = [];
  for (const [hue, [, r, g, b]] of STAR_HUES.entries()) {
    for (const level of LEVELS) {
      const members = stars.filter((star) => star.hue === hue && LEVELS.find((l) => star.light < l.below) === level);
      if (members.length > 0) groups.push({ colour: [r, g, b], level, stars: members });
    }
  }
  return groups;
}

function scene(): Scene | null {
  const sky = document.querySelector<HTMLElement>('.app-space');
  const drawn = shownSky();
  if (!sky || !drawn) return null;
  for (const old of sky.querySelectorAll('.app-space-warp, .app-space-trail, .app-space-bloom')) old.remove();
  const width = sky.clientWidth;
  const height = sky.clientHeight;
  const key = `${width}×${height} ${drawn.width}×${drawn.height}`;
  if (cached?.key !== key) {
    cached = { key, groups: trailGroups(brightStars(width, height, drawn).filter((star) => star.light >= STREAK_MIN_LIGHT)) };
  }
  // The camera's vanishing point (`--portal-x/y`, the centre when unset), in the sky's own pixels.
  const [x = width / 2, y = height / 2] = getComputedStyle(sky).transformOrigin.split(' ').map(Number.parseFloat);
  return { sky, groups: cached.groups, origin: { x, y }, width, height, unit: skyUnit(width, height, drawn) };
}

/** Empties and removes an effect layer: a detached canvas keeps its pixels until it is garbage-collected. */
function discard(canvas: HTMLCanvasElement): void {
  canvas.width = 0;
  canvas.height = 0;
  canvas.remove();
}

/**
 * The trail canvas: inside the camera right above the star layer and below the dimming, so it shares the
 * stars' zoom, vanishing point, timing and dimming. At most OVERLAY_PIXELS × `resolution`, drawn in CSS pixels.
 */
function trailLayer({ sky, width, height }: Scene, resolution: number) {
  const canvas = document.createElement('canvas');
  canvas.className = 'app-space-trail';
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
 * One frame of trails: from each bright star (the head) back along its ray from the vanishing point by
 * `stretch` of its distance (negative: toward the point, for a camera pushing in). Stars are batched by
 * colour, brightness and segment, so a frame takes a few dozen strokes.
 */
function drawTrails(context: CanvasRenderingContext2D, { groups, origin }: Scene, stretch: number, opacity: number) {
  for (const { colour, level, stars } of groups) {
    const segments = TAPER.map((alpha) => ({ alpha, path: new Path2D() }));
    for (const star of stars) {
      const dx = (star.x - origin.x) * stretch;
      const dy = (star.y - origin.y) * stretch;
      if (Math.abs(dx) + Math.abs(dy) < MIN_TRAIL_PX) continue;
      for (const [i, { path }] of segments.entries()) {
        path.moveTo(star.x + dx * (1 - i / TAPER.length), star.y + dy * (1 - i / TAPER.length));
        path.lineTo(star.x + dx * (1 - (i + 1) / TAPER.length), star.y + dy * (1 - (i + 1) / TAPER.length));
      }
    }
    for (const [i, { alpha, path }] of segments.entries()) {
      context.strokeStyle = rgba(colour, opacity * level.alpha * alpha);
      context.lineWidth = level.width * (0.5 + (0.5 * (i + 1)) / TAPER.length);
      context.stroke(path);
    }
  }
}

/**
 * Motion trails on the bright stars for a camera move of `ms`: every frame each star gets a line fading from
 * where it was STREAK_TRAIL_MS ago to where it is now, read from the camera's current scale. A trail grows
 * with the camera's speed and is gone once it lands. The canvas is cleared every frame and holds nothing but
 * the trails, so the sky behind them stays as drawn.
 */
function trails(scene: Scene, opacity: number, ms: number): void {
  const { canvas, context } = trailLayer(scene, 0.6);
  if (!context) return;
  context.globalCompositeOperation = 'lighter';
  const end = performance.now() + ms + STREAK_TRAIL_MS;
  const samples: { time: number; scale: number }[] = [];
  const frame = (time: number) => {
    // A newer move removed the layer, or this one has landed.
    if (!canvas.isConnected || time > end) {
      discard(canvas);
      return;
    }
    const now = { time, scale: new DOMMatrixReadOnly(getComputedStyle(scene.sky).transform).a };
    samples.push(now);
    const then = time - STREAK_TRAIL_MS;
    while ((samples[1]?.time ?? Number.POSITIVE_INFINITY) <= then) samples.shift();
    // `a` is the last frame at or before `then` (or the first one while the move is younger).
    const [a = now, b] = samples;
    const before = b && then > a.time ? a.scale + ((b.scale - a.scale) * (then - a.time)) / (b.time - a.time) : a.scale;
    context.clearRect(0, 0, scene.width, scene.height);
    drawTrails(context, scene, before / now.scale - 1, opacity);
    requestAnimationFrame(frame);
  };
  requestAnimationFrame(frame);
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
 * Builds the effects once the frame that starts the camera move is out (drawing them in the same task would
 * hold that frame back), dates the glows' animations back to now so they keep step with the camera, and
 * removes each drawn layer when its animation ends.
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
        const done = () => discard(layer);
        void animation.finished.then(done, done);
      }
    }),
  );
}

/**
 * Entry, for a straight camera push of `ms` toward the vanishing point. The bright stars trail inward as they
 * race outward, longest at the camera's fastest moment, while the star dots dim a little; as the camera lands,
 * a faint warm lift and the galactic core's bloom pass. Intensities and durations: entryTuning.ts.
 */
export function warpIn(ms: number): void {
  const land = LAND_AT * ms;
  const turn = `rotate(${GALACTIC_CORE.angle}deg)`;
  play((at) => {
    trails(at, STREAK_OPACITY, ms);
    return [
      {
        // The dots give way a little to their trails.
        layer: at.sky.querySelector<HTMLCanvasElement>('.app-space-stars'),
        keyframes: [{ opacity: 1 }, { opacity: STAR_DOTS_DIM, offset: 0.45 }, { opacity: 1 }],
        options: { duration: DOTS_DIM_MS, delay: Math.max(0, START_EXIT_MS - DIM_LEAD_MS) },
        keep: true,
      },
      {
        layer: flare(at),
        keyframes: [
          { opacity: 0, easing: 'cubic-bezier(.3, 0, .6, 1)' },
          { opacity: FLARE_OPACITY, offset: 0.25, easing: 'cubic-bezier(.2, .7, .3, 1)' },
          { opacity: 0 },
        ],
        options: { duration: BLOOM_MS, delay: land },
      },
      {
        layer: bloom(at),
        keyframes: [
          { opacity: 0, transform: `${turn} scale(.7)`, easing: 'cubic-bezier(.3, 0, .4, 1)' },
          { opacity: BLOOM_OPACITY, transform: `${turn} scale(.9)`, offset: 0.3, easing: 'cubic-bezier(.2, .6, .35, 1)' },
          { opacity: 0, transform: `${turn} scale(1.1)` },
        ],
        options: { duration: BLOOM_MS, delay: land },
      },
    ];
  });
}

/** Return, for a camera move of `ms` back out: softer trails, outward, as the stars fall back in. */
export function warpOut(ms: number): void {
  play((at) => {
    trails(at, RETURN_STREAK_OPACITY, ms);
    return [];
  });
}
