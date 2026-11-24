// Turns rounded coordinates into a Korean place name ('서울특별시 동선동') with
// BigDataCloud's client-side reverse geocoding (no key). Only the coordinates
// already rounded for the weather are sent; nothing is logged. Any failure
// returns null so the caller keeps its fallback name.
const ENDPOINT = 'https://api.bigdatacloud.net/data/reverse-geocode-client';
const MAX_LENGTH = 60;

interface ReverseGeocode {
  city?: unknown;
  locality?: unknown;
  principalSubdivision?: unknown;
}

function text(value: unknown): string {
  return typeof value === 'string' ? value.trim() : '';
}

/** 'city locality', dropping empty or repeated parts. Null when nothing usable came back. */
export function placeNameFrom(body: ReverseGeocode): string | null {
  const parts: string[] = [];
  for (const part of [text(body.city) || text(body.principalSubdivision), text(body.locality)]) {
    if (part !== '' && !parts.includes(part)) parts.push(part);
  }
  const name = parts.join(' ').slice(0, MAX_LENGTH);
  return name === '' ? null : name;
}

export async function fetchPlaceName(
  latitude: number,
  longitude: number,
  signal?: AbortSignal,
): Promise<string | null> {
  const url = new URL(ENDPOINT);
  url.searchParams.set('latitude', String(latitude));
  url.searchParams.set('longitude', String(longitude));
  url.searchParams.set('localityLanguage', 'ko');
  try {
    const response = await fetch(url, { signal, referrerPolicy: 'no-referrer' });
    if (!response.ok) return null;
    return placeNameFrom((await response.json()) as ReverseGeocode);
  } catch {
    return null;
  }
}
