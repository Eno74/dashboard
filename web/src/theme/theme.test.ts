import { describe, expect, it } from 'vitest';
import { isTheme } from './api.ts';
import type { Theme } from './model.ts';
import { AA_TEXT, AAA_TEXT, contrastRatio, DEFAULT_THEME, parseHex, presetOf, readable, THEME_PRESETS, themeTokens } from './theme.ts';

const TEXT_TOKENS = ['--text', '--text-soft', '--text-muted', '--accent', '--ok', '--warn', '--danger'] as const;

/** The page background behind the cards: the dimmed sky base, or the plain background. */
function surfaces(theme: Theme): string[] {
  const vars = themeTokens(theme).vars;
  return theme.mode === 'dark' && theme.background === 'sky' ? ['#020308'] : [vars['--bg']];
}

describe('themeTokens', () => {
  it('keeps every preset readable at AA or better', () => {
    for (const preset of THEME_PRESETS) {
      const tokens = themeTokens(preset.theme);
      expect(tokens.mutedRatio, preset.id).toBeGreaterThanOrEqual(AA_TEXT);
      expect(tokens.accentRatio, preset.id).toBeGreaterThanOrEqual(AA_TEXT);
    }
  });

  it('moves an accent that would vanish into the background until it reaches the target', () => {
    for (const theme of [
      { ...DEFAULT_THEME, accent: '#000000' },
      { ...DEFAULT_THEME, accent: '#1a1a40', background: 'plain' as const },
      { ...DEFAULT_THEME, mode: 'light' as const, accent: '#ffffff' },
      { ...DEFAULT_THEME, mode: 'light' as const, accent: '#ffd27a', contrast: 100 },
    ]) {
      const tokens = themeTokens(theme);
      expect(tokens.accent).not.toBe(theme.accent);
      expect(tokens.accentRatio).toBeGreaterThanOrEqual(tokens.target);
      for (const bg of surfaces(theme)) expect(contrastRatio(parseHex(tokens.accent), parseHex(bg))).toBeGreaterThanOrEqual(tokens.target);
    }
  });

  it('keeps an accent that already reads well', () => {
    expect(themeTokens(DEFAULT_THEME).accent).toBe(DEFAULT_THEME.accent);
  });

  it('reaches AAA for every text colour at full contrast, in every hue and mode', () => {
    for (const mode of ['dark', 'light'] as const) {
      for (const background of ['sky', 'plain'] as const) {
        for (let hue = 0; hue < 360; hue += 15) {
          const theme: Theme = { mode, hue, accent: '#7f7f7f', background, contrast: 100 };
          const { vars, target } = themeTokens(theme);
          expect(target).toBe(AAA_TEXT);
          for (const name of TEXT_TOKENS) {
            for (const bg of surfaces(theme)) {
              expect(contrastRatio(parseHex(vars[name]), parseHex(bg)), `${mode} ${background} ${hue} ${name}`).toBeGreaterThanOrEqual(AAA_TEXT);
            }
          }
        }
      }
    }
  });

  it('shows the sky only for dark themes that ask for it', () => {
    expect(themeTokens(DEFAULT_THEME).sky).toBe(true);
    expect(themeTokens({ ...DEFAULT_THEME, background: 'plain' }).sky).toBe(false);
    expect(themeTokens({ ...DEFAULT_THEME, mode: 'light' }).sky).toBe(false);
    expect(themeTokens({ ...DEFAULT_THEME, mode: 'light' }).colorScheme).toBe('light');
  });
});

describe('readable', () => {
  it('gives up at white or black when no shade of the hue reaches the target', () => {
    expect(readable([128, 128, 128], [[250, 250, 250]], 21, 'light')).toEqual([0, 0, 0]);
  });
});

describe('presetOf', () => {
  it('names the preset a theme equals and nothing once edited', () => {
    expect(presetOf(DEFAULT_THEME)).toBe('night');
    expect(presetOf({ ...DEFAULT_THEME, hue: 223 })).toBeNull();
  });
});

describe('isTheme', () => {
  it('accepts only the stored shape', () => {
    expect(isTheme(DEFAULT_THEME)).toBe(true);
    expect(isTheme({ ...DEFAULT_THEME, hue: 360 })).toBe(false);
    expect(isTheme({ ...DEFAULT_THEME, hue: 1.5 })).toBe(false);
    expect(isTheme({ ...DEFAULT_THEME, accent: '#ABCDEF' })).toBe(false);
    expect(isTheme({ ...DEFAULT_THEME, background: 'stars' })).toBe(false);
    expect(isTheme({ ...DEFAULT_THEME, contrast: -1 })).toBe(false);
    expect(isTheme(null)).toBe(false);
  });
});
