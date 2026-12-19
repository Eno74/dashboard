// The account's colour theme (GET/PUT /api/theme). Spec: docs/data-model.md '테마'.

export type ThemeMode = 'dark' | 'light';

/** 'sky': the drawn night sky behind the pages (dark mode only). 'plain': a flat background in the theme's hue. */
export type ThemeBackground = 'sky' | 'plain';

export interface Theme {
  mode: ThemeMode;
  /** Hue of the background, surfaces and text tint, in degrees 0–359. */
  hue: number;
  /** Accent colour as '#rrggbb'; shown lighter or darker where it would miss the contrast target. */
  accent: string;
  background: ThemeBackground;
  /** 0–100: 0 keeps WCAG AA (4.5:1 for text), 100 aims for AAA (7:1) with stronger borders and surfaces. */
  contrast: number;
}
