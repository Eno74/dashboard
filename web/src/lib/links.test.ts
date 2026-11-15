import { describe, expect, it } from 'vitest';
import { isWebUrl, validateLinks } from './links.ts';

describe('isWebUrl', () => {
  it('accepts only absolute http(s) URLs', () => {
    expect(isWebUrl('https://eclass.seoultech.ac.kr/')).toBe(true);
    expect(isWebUrl('http://localhost:8080')).toBe(true);
    expect(isWebUrl('javascript:alert(1)')).toBe(false);
    expect(isWebUrl('/relative')).toBe(false);
    expect(isWebUrl('')).toBe(false);
  });
});

describe('validateLinks', () => {
  it('trims titles and URLs and keeps the order', () => {
    expect(
      validateLinks([
        { title: ' a ', url: ' https://a.example/ ' },
        { title: 'b', url: 'https://b.example/' },
      ]),
    ).toEqual({
      links: [
        { title: 'a', url: 'https://a.example/' },
        { title: 'b', url: 'https://b.example/' },
      ],
    });
  });

  it('reports the first invalid entry', () => {
    expect(validateLinks([{ title: ' ', url: 'https://a.example/' }])).toHaveProperty('error');
    expect(validateLinks([{ title: 'a', url: 'ftp://a.example/' }])).toHaveProperty('error');
  });
});
