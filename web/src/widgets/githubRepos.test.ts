import { describe, expect, it } from 'vitest';
import { formatAgo, githubReposOf, parseGithubRepos } from './githubRepos.ts';

describe('parseGithubRepos', () => {
  it('reads names and github.com addresses, dropping repeats', () => {
    expect(parseGithubRepos('octo/demo, https://github.com/Acme/tool.git\nOCTO/demo github.com/a/b/pulls?q=1')).toEqual({
      repos: ['octo/demo', 'Acme/tool', 'a/b'],
    });
  });

  it('allows an empty list and rejects malformed or too many entries', () => {
    expect(parseGithubRepos('  ')).toEqual({ repos: [] });
    expect(parseGithubRepos('octo')).toHaveProperty('error');
    expect(parseGithubRepos('octo/..')).toHaveProperty('error');
    expect(parseGithubRepos('https://gitlab.com/a/b')).toHaveProperty('error');
    expect(parseGithubRepos(Array.from({ length: 11 }, (_, i) => `o/r${i}`).join(','))).toHaveProperty('error');
  });
});

describe('githubReposOf', () => {
  it('keeps a valid list and treats anything else as empty', () => {
    expect(githubReposOf({ repos: ['a/b'] })).toEqual(['a/b']);
    expect(githubReposOf({})).toEqual([]);
    expect(githubReposOf({ repos: ['a/b', 'bad'] })).toEqual([]);
  });
});

describe('formatAgo', () => {
  const now = Date.parse('2026-12-20T12:00:00Z');
  it('counts minutes, hours and days, then shows the date', () => {
    expect(formatAgo('2026-12-20T11:59:30Z', now)).toBe('방금');
    expect(formatAgo('2026-12-20T11:55:00Z', now)).toBe('5분 전');
    expect(formatAgo('2026-12-20T09:00:00Z', now)).toBe('3시간 전');
    expect(formatAgo('2026-12-18T12:00:00Z', now)).toBe('2일 전');
    expect(formatAgo('2026-10-01T00:00:00Z', now)).not.toContain('전');
    expect(formatAgo('nope', now)).toBe('');
  });
});
