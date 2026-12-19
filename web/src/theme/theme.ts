// Turns the account's theme (model.ts) into the colour tokens the stylesheets read (styles/layout.css
// ':root') and keeps them on the page. Every text colour is checked against the surfaces it sits on and
// moved lighter or darker until it meets the contrast target, so no theme can make text unreadable.
import { caches } from '../lib/cache.ts';
import type { Theme, ThemeMode } from './model.ts';

export type Rgb = readonly [number, number, number];

export type ThemePresetId = 'night' | 'dusk' | 'forest' | 'ink' | 'day' | 'paper';

export interface ThemePreset {
  id: ThemePresetId;
  name: string;
  theme: Theme;
}

/** The look the dashboard had before themes: the night sky with blue-grey text. */
export const DEFAULT_THEME: Theme = { mode: 'dark', hue: 222, accent: '#9fb4dc', background: 'sky', contrast: 0 };

export const THEME_PRESETS: readonly ThemePreset[] = [
  { id: 'night', name: '밤하늘', theme: DEFAULT_THEME },
  { id: 'dusk', name: '노을', theme: { mode: 'dark', hue: 18, accent: '#f2b37a', background: 'sky', contrast: 0 } },
  { id: 'forest', name: '숲', theme: { mode: 'dark', hue: 150, accent: '#8fe3b0', background: 'plain', contrast: 0 } },
  { id: 'ink', name: '먹 (고대비)', theme: { mode: 'dark', hue: 230, accent: '#ffd27a', background: 'plain', contrast: 100 } },
  { id: 'day', name: '낮', theme: { mode: 'light', hue: 215, accent: '#2160ce', background: 'plain', contrast: 0 } },
  { id: 'paper', name: '종이', theme: { mode: 'light', hue: 38, accent: '#944619', background: 'plain', contrast: 30 } },
];

export const ACCENT_SWATCHES: readonly string[] = [
  '#9fb4dc', '#7fa8ff', '#c3a6ff', '#ff9aa8', '#f2b37a', '#ffd27a', '#8fe3b0', '#7fd6d0', '#2160ce', '#944619',
];

/** WCAG 2 minimum for body text (AA); contrast 100 raises it to AAA. */
export const AA_TEXT = 4.5;
export const AAA_TEXT = 7;

// ---- colour math (sRGB, 0–255 channels) ----

const HEX = /^#[0-9a-f]{6}$/;

export function isHexColor(value: unknown): value is string {
  return typeof value === 'string' && HEX.test(value);
}

export function parseHex(hex: string): Rgb {
  return [Number.parseInt(hex.slice(1, 3), 16), Number.parseInt(hex.slice(3, 5), 16), Number.parseInt(hex.slice(5, 7), 16)];
}

export function toHex([r, g, b]: Rgb): string {
  return `#${[r, g, b].map((c) => Math.round(c).toString(16).padStart(2, '0')).join('')}`;
}

/** h in degrees, s and l in 0–1. */
export function hsl(h: number, s: number, l: number): Rgb {
  const a = s * Math.min(l, 1 - l);
  const f = (n: number) => {
    const k = (n + h / 30) % 12;
    return Math.round(255 * (l - a * Math.max(-1, Math.min(k - 3, 9 - k, 1))));
  };
  return [f(0), f(8), f(4)];
}

function toHsl([r, g, b]: Rgb): [number, number, number] {
  const [rn, gn, bn] = [r / 255, g / 255, b / 255];
  const max = Math.max(rn, gn, bn);
  const min = Math.min(rn, gn, bn);
  const l = (max + min) / 2;
  if (max === min) return [0, 0, l];
  const d = max - min;
  const s = d / (1 - Math.abs(2 * l - 1));
  const h = max === rn ? ((gn - bn) / d + 6) % 6 : max === gn ? (bn - rn) / d + 2 : (rn - gn) / d + 4;
  return [h * 60, s, l];
}

function luminance([r, g, b]: Rgb): number {
  const lin = (c: number) => {
    const v = c / 255;
    return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4;
  };
  return 0.2126 * lin(r) + 0.7152 * lin(g) + 0.0722 * lin(b);
}

export function contrastRatio(a: Rgb, b: Rgb): number {
  const [x, y] = [luminance(a), luminance(b)];
  return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05);
}

/** `top` at opacity `alpha` over the opaque `under`. */
function over(top: Rgb, alpha: number, under: Rgb): Rgb {
  const mix = (a: number, b: number) => a * alpha + b * (1 - alpha);
  return [mix(top[0], under[0]), mix(top[1], under[1]), mix(top[2], under[2])];
}

/**
 * The colour itself when it reaches `target` against every surface, else the nearest colour of the same
 * hue that does: lighter on dark themes, darker on light ones.
 */
export function readable(color: Rgb, surfaces: readonly Rgb[], target: number, mode: ThemeMode): Rgb {
  const passes = (c: Rgb) => surfaces.every((s) => contrastRatio(c, s) >= target);
  if (passes(color)) return color;
  const [h, s, l] = toHsl(color);
  const step = mode === 'dark' ? 0.01 : -0.01;
  for (let next = l + step; next >= 0 && next <= 1; next += step) {
    const candidate = hsl(h, s, next);
    if (passes(candidate)) return candidate;
  }
  return mode === 'dark' ? [255, 255, 255] : [0, 0, 0];
}

const channels = ([r, g, b]: Rgb) => `${Math.round(r)} ${Math.round(g)} ${Math.round(b)}`;
const alpha = (value: number) => Math.round(Math.min(1, value) * 1000) / 1000;

// ---- tokens ----

/** The colour tokens a theme sets; their defaults and uses are in styles/layout.css ':root'. */
export type ThemeVar =
  | '--bg' | '--ink' | '--shade' | '--panel'
  | '--text' | '--text-soft' | '--text-muted' | '--text-strong'
  | '--accent' | '--on-accent' | '--ok' | '--warn' | '--danger' | '--on-status'
  | '--field-bg' | '--field-border'
  | '--card-bg' | '--card-border' | '--card-border-hover' | '--card-title-color' | '--card-muted' | '--card-shadow';

export interface ThemeTokens {
  /** CSS custom properties for the document root. */
  vars: Readonly<Record<ThemeVar, string>>;
  colorScheme: ThemeMode;
  /** Whether the drawn sky shows; light themes always use the plain background. */
  sky: boolean;
  /** The accent as shown after the contrast check. */
  accent: string;
  /** Contrast of muted text and of the accent on the cards, for the editor's report. */
  mutedRatio: number;
  accentRatio: number;
  /** The text target the theme was checked against (4.5–7). */
  target: number;
}

/** The base colour of the sky (`.app-space`), dimmed as the dashboard shows it. */
const SKY_BASE: Rgb = [2, 3, 8];

export function themeTokens(theme: Theme): ThemeTokens {
  const h = theme.hue;
  const c = Math.max(0, Math.min(100, theme.contrast)) / 100;
  const dark = theme.mode === 'dark';
  const sky = dark && theme.background === 'sky';
  const target = AA_TEXT + (AAA_TEXT - AA_TEXT) * c;

  const bg = dark ? hsl(h, 0.35, 0.03) : hsl(h, 0.3, 0.955);
  const ink = dark ? hsl(h, 1, 0.93) : hsl(h, 0.45, 0.16);
  const shade: Rgb = dark ? [0, 0, 0] : [255, 255, 255];
  const panel = dark ? hsl(h, 0.5, 0.13) : hsl(h, 0.4, 0.99);
  // Cards: translucent black over the sky; a lifted tone on plain backgrounds; near-white in light mode.
  const cardAlpha = dark ? (sky ? 0.45 + 0.3 * c : 0.6 + 0.3 * c) : 0.86 + 0.14 * c;
  const cardTone: Rgb = dark ? (sky ? [0, 0, 0] : hsl(h, 0.3, 0.09)) : [255, 255, 255];
  const seen = sky ? SKY_BASE : bg;
  const card = over(cardTone, cardAlpha, seen);
  // Hover fills and chips are ink at up to ~11% over a card.
  const raised = over(ink, 0.11, card);
  const surfaces = [seen, card, raised];

  const text = readable(dark ? hsl(h, 0.41, 0.93 + 0.05 * c) : hsl(h, 0.35, 0.12 - 0.06 * c), surfaces, target, theme.mode);
  const soft = readable(dark ? hsl(h, 0.55, 0.86 + 0.08 * c) : hsl(h, 0.25, 0.26 - 0.1 * c), surfaces, target, theme.mode);
  const muted = readable(dark ? hsl(h, 0.25, 0.73 + 0.14 * c) : hsl(h, 0.15, 0.38 - 0.14 * c), surfaces, target, theme.mode);
  const strong: Rgb = dark ? [255, 255, 255] : hsl(h, 0.4, 0.06);
  const accent = readable(parseHex(theme.accent), surfaces, target, theme.mode);
  const onAccent: Rgb = contrastRatio(accent, [0, 0, 0]) >= contrastRatio(accent, [255, 255, 255]) ? [16, 19, 26] : [255, 255, 255];
  const status = (darkTone: string, lightTone: string) =>
    toHex(readable(parseHex(dark ? darkTone : lightTone), surfaces, target, theme.mode));

  const vars: Record<ThemeVar, string> = {
    '--bg': toHex(bg),
    '--ink': channels(ink),
    '--shade': channels(shade),
    '--panel': channels(panel),
    '--text': toHex(text),
    '--text-soft': toHex(soft),
    '--text-muted': toHex(muted),
    '--text-strong': toHex(strong),
    '--accent': toHex(accent),
    '--on-accent': toHex(onAccent),
    '--ok': status('#8fe3b0', '#1d7a46'),
    '--warn': status('#f6c177', '#8a5a00'),
    '--danger': status('#ff7b7b', '#c0322f'),
    '--on-status': dark ? '#10131a' : '#ffffff',
    '--field-bg': toHex(dark ? hsl(h, 0.22, 0.1) : [255, 255, 255]),
    '--field-border': toHex(dark ? hsl(h, 0.17, 0.27 + 0.15 * c) : hsl(h, 0.15, 0.72 - 0.2 * c)),
    '--card-bg': `rgb(${channels(cardTone)} / ${alpha(cardAlpha)})`,
    '--card-border': `rgb(${channels(ink)} / ${alpha(dark ? 0.145 + 0.2 * c : 0.14 + 0.2 * c)})`,
    '--card-border-hover': `rgb(${channels(ink)} / ${alpha(dark ? 0.27 + 0.2 * c : 0.28 + 0.2 * c)})`,
    '--card-title-color': `rgb(${channels(soft)} / ${alpha(0.6 + 0.4 * c)})`,
    '--card-muted': toHex(muted),
    '--card-shadow': dark ? '0 8px 30px #00000012' : '0 6px 24px #0000001a',
  };
  return {
    vars,
    colorScheme: theme.mode,
    sky,
    accent: toHex(accent),
    mutedRatio: Math.min(...surfaces.map((s) => contrastRatio(muted, s))),
    accentRatio: Math.min(...surfaces.map((s) => contrastRatio(accent, s))),
    target,
  };
}

/** The preset a theme equals, if any. */
export function presetOf(theme: Theme): ThemePresetId | null {
  return THEME_PRESETS.find((p) => sameTheme(p.theme, theme))?.id ?? null;
}

export function sameTheme(a: Theme, b: Theme): boolean {
  return a.mode === b.mode && a.hue === b.hue && a.accent === b.accent && a.background === b.background &&
    a.contrast === b.contrast;
}

// ---- applying ----

function applyTokens(root: HTMLElement, theme: Theme): void {
  const tokens = themeTokens(theme);
  for (const [name, value] of Object.entries(tokens.vars)) root.style.setProperty(name, value);
  root.style.colorScheme = tokens.colorScheme;
  root.dataset.theme = tokens.colorScheme;
  if (tokens.sky) delete root.dataset.sky;
  else root.dataset.sky = 'off';
  document.querySelector('meta[name="color-scheme"]')?.setAttribute('content', tokens.colorScheme);
}

/** The theme being edited, shown in place of the saved one until the editor saves or leaves. */
let preview: Theme | null = null;

/** The theme on screen: the editor's preview, else the account's saved theme, else the default. */
export function shownTheme(): Theme {
  return preview ?? caches.theme.get().data ?? DEFAULT_THEME;
}

function apply(): void {
  applyTokens(document.documentElement, shownTheme());
}

/** Shows `theme` without saving it; null returns to the saved theme. */
export function previewTheme(theme: Theme | null): void {
  preview = theme;
  apply();
}

/** Applies the saved theme now (from this browser's copy, before the first paint) and on every change. */
export function startTheme(): () => void {
  apply();
  return caches.theme.subscribe(apply);
}
