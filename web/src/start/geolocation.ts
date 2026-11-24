// "Use my current location" for the weather panel: asks the browser for the
// position once and turns the answer into a GeoLocation for settings.
//
// Only the weather needs the position, so it is rounded to 2 decimals
// (about 1 km) before it leaves this module. Nothing is logged and no raw
// coordinates or browser error text reach the caller; failures become fixed,
// user-readable messages.
import type { GeoLocation } from '../lib/model.ts';

export const CURRENT_LOCATION_NAME = '현재 위치';

/** Message for a browser without the Geolocation API. */
export const UNSUPPORTED_MESSAGE = '이 브라우저는 현재 위치 확인을 지원하지 않습니다. 좌표를 직접 입력하세요.';

const REQUEST_TIMEOUT_MS = 15_000;

// GeolocationPositionError codes (the constants are not available outside a browser).
const PERMISSION_DENIED = 1;
const POSITION_UNAVAILABLE = 2;
const TIMEOUT = 3;

export type CurrentLocationResult = { location: GeoLocation } | { error: string };

/** The subset of Geolocation this module calls, so tests can supply a fake. */
export interface GeolocationLike {
  getCurrentPosition(
    success: (position: { coords: { latitude: number; longitude: number } }) => void,
    error: (failure: { code: number }) => void,
    options?: { enableHighAccuracy?: boolean; timeout?: number; maximumAge?: number },
  ): void;
}

/** Rounds to 2 decimals; the result is never negative zero. */
export function roundCoordinate(value: number): number {
  const rounded = Math.round(value * 100) / 100;
  return rounded === 0 ? 0 : rounded;
}

/** The message shown for a failed position request, by GeolocationPositionError code. */
export function geolocationErrorMessage(code: number): string {
  switch (code) {
    case PERMISSION_DENIED:
      return '위치 권한이 거부되었습니다. 브라우저의 위치 권한을 허용하거나 좌표를 직접 입력하세요.';
    case POSITION_UNAVAILABLE:
      return '현재 위치를 확인할 수 없습니다. 좌표를 직접 입력하세요.';
    case TIMEOUT:
      return '현재 위치 확인 시간이 초과되었습니다. 다시 시도하거나 좌표를 직접 입력하세요.';
    default:
      return '현재 위치를 확인하지 못했습니다. 좌표를 직접 입력하세요.';
  }
}

/** The location to store for a browser position, or an error when the coordinates are unusable. */
export function locationFromCoordinates(latitude: number, longitude: number): CurrentLocationResult {
  if (!Number.isFinite(latitude) || !Number.isFinite(longitude) || Math.abs(latitude) > 90 || Math.abs(longitude) > 180) {
    return { error: geolocationErrorMessage(POSITION_UNAVAILABLE) };
  }
  return {
    location: { name: CURRENT_LOCATION_NAME, latitude: roundCoordinate(latitude), longitude: roundCoordinate(longitude) },
  };
}

/**
 * Asks for the current position and calls done exactly once with a rounded
 * location or a fixed error message. The returned function cancels the
 * request: after it is called done never runs, so a late answer cannot be
 * saved by a component that has gone away.
 */
export function requestCurrentLocation(
  geolocation: GeolocationLike | null | undefined,
  done: (result: CurrentLocationResult) => void,
): () => void {
  if (geolocation === null || geolocation === undefined || typeof geolocation.getCurrentPosition !== 'function') {
    done({ error: UNSUPPORTED_MESSAGE });
    return () => {};
  }

  let active = true;
  const finish = (result: CurrentLocationResult) => {
    if (!active) return;
    active = false;
    done(result);
  };

  try {
    geolocation.getCurrentPosition(
      (position) => finish(locationFromCoordinates(position.coords.latitude, position.coords.longitude)),
      (failure) => finish({ error: geolocationErrorMessage(failure.code) }),
      { enableHighAccuracy: false, timeout: REQUEST_TIMEOUT_MS, maximumAge: 10 * 60_000 },
    );
  } catch {
    finish({ error: geolocationErrorMessage(0) });
  }
  return () => {
    active = false;
  };
}
