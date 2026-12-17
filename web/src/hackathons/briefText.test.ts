import { describe, expect, it } from 'vitest';
import { webUrl } from './briefText.ts';

describe('webUrl', () => {
  it('keeps only absolute http(s) URLs', () => {
    expect(webUrl('https://example.com/a?b=1')).toBe('https://example.com/a?b=1');
    expect(webUrl('HTTP://Example.com')).toBe('http://example.com/');
    for (const bad of ['javascript:alert(1)', ' javascript:alert(1)', 'JaVaScRiPt:alert(1)', 'data:text/html,<script>alert(1)</script>',
      '//evil.example', '/relative', 'https://', 'vbscript:x', 'java\tscript:alert(1)']) {
      expect(webUrl(bad)).toBeNull();
    }
  });
});
