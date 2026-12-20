// WMO weather interpretation codes as returned by Open-Meteo.
interface WeatherKind {
  label: string;
  icon: string;
}

const KINDS: Record<number, WeatherKind> = {
  0: { label: '맑음', icon: '☀️' },
  1: { label: '대체로 맑음', icon: '🌤️' },
  2: { label: '구름 조금', icon: '⛅' },
  3: { label: '흐림', icon: '☁️' },
  45: { label: '안개', icon: '🌫️' },
  48: { label: '서리 안개', icon: '🌫️' },
  51: { label: '약한 이슬비', icon: '🌦️' },
  53: { label: '이슬비', icon: '🌦️' },
  55: { label: '강한 이슬비', icon: '🌦️' },
  56: { label: '약한 어는 이슬비', icon: '🌧️' },
  57: { label: '강한 어는 이슬비', icon: '🌧️' },
  61: { label: '약한 비', icon: '🌧️' },
  63: { label: '비', icon: '🌧️' },
  65: { label: '강한 비', icon: '🌧️' },
  66: { label: '약한 어는 비', icon: '🌧️' },
  67: { label: '강한 어는 비', icon: '🌧️' },
  71: { label: '약한 눈', icon: '🌨️' },
  73: { label: '눈', icon: '🌨️' },
  75: { label: '강한 눈', icon: '❄️' },
  77: { label: '싸락눈', icon: '🌨️' },
  80: { label: '약한 소나기', icon: '🌦️' },
  81: { label: '소나기', icon: '🌧️' },
  82: { label: '강한 소나기', icon: '🌧️' },
  85: { label: '약한 눈보라', icon: '🌨️' },
  86: { label: '강한 눈보라', icon: '❄️' },
  95: { label: '뇌우', icon: '⛈️' },
  96: { label: '우박을 동반한 뇌우', icon: '⛈️' },
  99: { label: '강한 우박을 동반한 뇌우', icon: '⛈️' },
};

const UNKNOWN: WeatherKind = { label: '알 수 없음', icon: '❔' };

export function weatherKind(code: number): WeatherKind {
  return KINDS[code] ?? UNKNOWN;
}

/** Line-icon family for a code, for places that draw an icon instead of the emoji. */
export type WeatherGlyph = 'clear' | 'partly' | 'cloud' | 'fog' | 'rain' | 'snow' | 'storm';

export function weatherGlyph(code: number): WeatherGlyph {
  if (code === 0) return 'clear';
  if (code === 1 || code === 2) return 'partly';
  if (code === 45 || code === 48) return 'fog';
  if ((code >= 51 && code <= 67) || (code >= 80 && code <= 82)) return 'rain';
  if ((code >= 71 && code <= 77) || code === 85 || code === 86) return 'snow';
  if (code >= 95 && code <= 99) return 'storm';
  return 'cloud';
}
