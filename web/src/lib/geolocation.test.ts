import { describe, expect, it, vi } from 'vitest';
import {
  CURRENT_LOCATION_NAME,
  type CurrentLocationResult,
  type GeolocationLike,
  geolocationErrorMessage,
  locationFromCoordinates,
  requestCurrentLocation,
  roundCoordinate,
  UNSUPPORTED_MESSAGE,
} from './geolocation.ts';

function fake(): {
  geo: GeolocationLike;
  succeed: (latitude: number, longitude: number) => void;
  fail: (code: number) => void;
} {
  let onSuccess: Parameters<GeolocationLike['getCurrentPosition']>[0] = () => {};
  let onError: Parameters<GeolocationLike['getCurrentPosition']>[1] = () => {};
  return {
    geo: {
      getCurrentPosition(success, error) {
        onSuccess = success;
        onError = error;
      },
    },
    succeed: (latitude, longitude) => onSuccess({ coords: { latitude, longitude } }),
    fail: (code) => onError({ code }),
  };
}

describe('roundCoordinate', () => {
  it('keeps two decimals and never returns negative zero', () => {
    expect(roundCoordinate(37.566535)).toBe(37.57);
    expect(roundCoordinate(-0.001)).toBe(0);
    expect(Object.is(roundCoordinate(-0.001), 0)).toBe(true);
  });
});

describe('locationFromCoordinates', () => {
  it('names the location and reduces the accuracy', () => {
    expect(locationFromCoordinates(37.566535, 126.977969)).toEqual({
      location: { name: CURRENT_LOCATION_NAME, latitude: 37.57, longitude: 126.98 },
    });
  });

  it('rejects coordinates that are not usable', () => {
    for (const [lat, lon] of [
      [Number.NaN, 1],
      [1, Number.POSITIVE_INFINITY],
      [91, 0],
      [0, -181],
    ] as const) {
      expect(locationFromCoordinates(lat, lon)).toEqual({ error: geolocationErrorMessage(2) });
    }
  });
});

describe('geolocationErrorMessage', () => {
  it('tells denied, unavailable, timed-out and unknown failures apart', () => {
    const messages = [1, 2, 3, 0].map(geolocationErrorMessage);
    expect(new Set(messages).size).toBe(4);
    expect(messages[0]).toContain('거부');
    expect(messages[2]).toContain('초과');
  });
});

describe('requestCurrentLocation', () => {
  it('reports an unsupported browser', () => {
    const done = vi.fn();
    requestCurrentLocation(undefined, done);
    expect(done).toHaveBeenCalledWith({ error: UNSUPPORTED_MESSAGE });
  });

  it('delivers the rounded location once', () => {
    const { geo, succeed } = fake();
    const results: CurrentLocationResult[] = [];
    requestCurrentLocation(geo, (result) => results.push(result));

    succeed(35.1796, 129.0756);
    succeed(1, 1);

    expect(results).toEqual([{ location: { name: CURRENT_LOCATION_NAME, latitude: 35.18, longitude: 129.08 } }]);
  });

  it('delivers a fixed message when permission is denied', () => {
    const { geo, fail } = fake();
    const done = vi.fn();
    requestCurrentLocation(geo, done);

    fail(1);

    expect(done).toHaveBeenCalledWith({ error: geolocationErrorMessage(1) });
  });

  it('treats a throwing API as a failed request', () => {
    const done = vi.fn();
    requestCurrentLocation(
      {
        getCurrentPosition() {
          throw new Error('SecurityError at 37.1,127.1');
        },
      },
      done,
    );
    expect(done).toHaveBeenCalledWith({ error: geolocationErrorMessage(0) });
  });

  it('ignores an answer that arrives after cancel', () => {
    const { geo, succeed, fail } = fake();
    const done = vi.fn();
    const cancel = requestCurrentLocation(geo, done);

    cancel();
    succeed(37.5, 127);
    fail(3);

    expect(done).not.toHaveBeenCalled();
  });
});
