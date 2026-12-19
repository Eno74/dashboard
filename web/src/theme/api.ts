// Requests for the account's colour theme (/api/theme).
import { BAD_SHAPE, JSON_BODY_HEADERS, JSON_HEADERS, readJson, request } from '../lib/api.ts';
import { isRecord } from '../lib/guards.ts';
import type { Theme } from './model.ts';

/** Also guards the cached copy. */
export function isTheme(v: unknown): v is Theme {
  return isRecord(v) && (v.mode === 'dark' || v.mode === 'light') &&
    Number.isInteger(v.hue) && (v.hue as number) >= 0 && (v.hue as number) < 360 &&
    typeof v.accent === 'string' && /^#[0-9a-f]{6}$/.test(v.accent) &&
    (v.background === 'sky' || v.background === 'plain') &&
    Number.isInteger(v.contrast) && (v.contrast as number) >= 0 && (v.contrast as number) <= 100;
}

/** The account's theme; null before it saved one. */
export async function getTheme(): Promise<Theme | null> {
  const body = await readJson(await request('/api/theme', { headers: JSON_HEADERS }));
  if (body !== null && !isTheme(body)) throw new Error(BAD_SHAPE);
  return body === null ? null : { mode: body.mode, hue: body.hue, accent: body.accent, background: body.background, contrast: body.contrast };
}

export async function putTheme(theme: Theme): Promise<void> {
  const response = await request('/api/theme', { method: 'PUT', headers: JSON_BODY_HEADERS, body: JSON.stringify(theme) });
  if (response.status !== 204) throw new Error(BAD_SHAPE);
}
