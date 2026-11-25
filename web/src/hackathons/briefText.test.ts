import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { BriefText } from './BriefText.tsx';
import { parseBrief, parseInline, webUrl } from './briefText.ts';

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

describe('parseInline', () => {
  it('links only http(s) targets and keeps the rest as text', () => {
    expect(parseInline('see [rules](https://e.com/r) and [x](javascript:alert(1))')).toEqual([
      { kind: 'text', text: 'see ' },
      { kind: 'link', text: 'rules', href: 'https://e.com/r' },
      { kind: 'text', text: ' and [x](javascript:alert(1))' },
    ]);
  });

  it('reads bold, code and bare URLs without trailing punctuation', () => {
    expect(parseInline('**마감** `11/30`, https://e.com/a.')).toEqual([
      { kind: 'strong', text: '마감' },
      { kind: 'text', text: ' ' },
      { kind: 'code', text: '11/30' },
      { kind: 'text', text: ', ' },
      { kind: 'link', text: 'https://e.com/a', href: 'https://e.com/a' },
      { kind: 'text', text: '.' },
    ]);
  });
});

describe('parseBrief', () => {
  it('reads headings, lists, paragraphs and fenced code', () => {
    expect(parseBrief('# 개요\n첫 줄\n둘째 줄\n\n- 하나\n  이어짐\n- 둘\n1. 첫째\n```\n<b>code</b>\n```')).toEqual([
      { kind: 'heading', level: 1, inline: [{ kind: 'text', text: '개요' }] },
      { kind: 'paragraph', lines: [[{ kind: 'text', text: '첫 줄' }], [{ kind: 'text', text: '둘째 줄' }]] },
      { kind: 'list', ordered: false, items: [[{ kind: 'text', text: '하나' }, { kind: 'text', text: ' ' }, { kind: 'text', text: '이어짐' }], [{ kind: 'text', text: '둘' }]] },
      { kind: 'list', ordered: true, items: [[{ kind: 'text', text: '첫째' }]] },
      { kind: 'code', text: '<b>code</b>' },
    ]);
  });
});

describe('BriefText', () => {
  it('renders scripts, HTML and javascript: links inert', () => {
    const html = renderToStaticMarkup(createElement(BriefText, {
      text: '## 요약 <img src=x onerror=alert(1)>\n<script>alert(1)</script>\n- [click](javascript:alert(1))\n- [ok](https://e.com/)\n'
        + '[data](data:text/html,<script>alert(2)</script>)\n<a href="javascript:alert(3)">raw</a>',
    }));
    // No element or attribute came from the text; the payloads are escaped text.
    expect(html).not.toMatch(/<script|<img|<[^>]*\son\w+=|<a href="(?!https:\/\/e\.com\/")/i);
    expect(html).toContain('&lt;script&gt;alert(1)&lt;/script&gt;');
    expect(html).toContain('[click](javascript:alert(1))');
    expect(html).toContain('<a href="https://e.com/" target="_blank" rel="noopener noreferrer nofollow">ok</a>');
    // Every anchor the renderer made points at http(s).
    for (const [, href] of html.matchAll(/<a href="([^"]*)"/g)) expect(href).toMatch(/^https?:\/\//);
  });
});
