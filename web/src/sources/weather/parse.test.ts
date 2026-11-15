import { describe, expect, it } from 'vitest';
import { parseForecast, WeatherParseError } from './parse.ts';

function sample() {
  return {
    utc_offset_seconds: 32400,
    current: { time: '2026-11-15T12:00', interval: 900, temperature_2m: 7.4, weather_code: 3, wind_speed_10m: 11.2 },
    daily: {
      time: ['2026-11-15', '2026-11-16'],
      weather_code: [3, 61],
      temperature_2m_max: [9.1, 8],
      temperature_2m_min: [2.3, 3],
      precipitation_probability_max: [10, 70],
    },
  };
}

describe('parseForecast', () => {
  it('maps a response to Weather with an RFC 3339 time', () => {
    expect(parseForecast(sample(), '서울')).toEqual({
      location: '서울',
      current: { time: '2026-11-15T12:00:00+09:00', temperature: 7.4, weatherCode: 3, windSpeed: 11.2 },
      daily: [
        { date: '2026-11-15', weatherCode: 3, min: 2.3, max: 9.1, precipitationProbability: 10 },
        { date: '2026-11-16', weatherCode: 61, min: 3, max: 8, precipitationProbability: 70 },
      ],
    });
  });

  it('formats negative offsets', () => {
    const raw = { ...sample(), utc_offset_seconds: -12600 };
    expect(parseForecast(raw, 'x').current.time).toBe('2026-11-15T12:00:00-03:30');
  });

  it('rejects responses with missing or malformed fields', () => {
    const missingCurrent: Record<string, unknown> = sample();
    delete missingCurrent.current;
    const nullProbability = sample();
    nullProbability.daily.precipitation_probability_max = [10, null as unknown as number];
    const shortColumn = sample();
    shortColumn.daily.weather_code = [3];
    const badDate = sample();
    badDate.daily.time = ['2026-11-15', 'tomorrow'];
    const errorBody = { error: true, reason: 'Latitude must be in range of -90 to 90°.' };

    for (const raw of [null, 'html', [], missingCurrent, nullProbability, shortColumn, badDate, errorBody]) {
      expect(() => parseForecast(raw, 'x')).toThrow(WeatherParseError);
    }
  });
});
