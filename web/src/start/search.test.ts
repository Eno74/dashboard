import { describe, expect, it } from 'vitest';
import { searchUrl } from './search.ts';

describe('searchUrl', () => {
  it('encodes queries without allowing them to replace the Google origin', () => {
    expect(searchUrl('a b&c')).toBe('https://www.google.com/search?q=a+b%26c');
    expect(new URL(searchUrl('https://example.com/?q=x')).origin).toBe('https://www.google.com');
    expect(new URL(searchUrl('날씨')).searchParams.get('q')).toBe('날씨');
  });
});
