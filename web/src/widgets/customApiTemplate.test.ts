import { describe, expect, it } from 'vitest';
import { formatFieldLines, linkOf, parseFieldLines, parsePath, pick, renderTemplate } from './customApiTemplate.ts';

const answer = {
  data: { items: [{ name: 'a', price: 1234.5, url: 'https://a.example/x' }, { name: 'b', price: null }] },
  ok: true,
};

describe('parsePath', () => {
  it('reads dots and indexes', () => {
    expect(parsePath('')).toEqual([]);
    expect(parsePath('data.items[0].name')).toEqual(['data', 'items', 0, 'name']);
    expect(parsePath('[1]')).toEqual([1]);
    expect(parsePath('items[-1]')).toEqual(['items', -1]);
  });

  it('rejects malformed paths', () => {
    for (const path of ['.a', 'a.', 'a..b', 'a[x]', 'a[0]b', 'a]']) expect(parsePath(path)).toBeNull();
  });
});

describe('pick', () => {
  it('walks objects and arrays, from the end with negative indexes', () => {
    expect(pick(answer, 'data.items.0.name')).toBe('a');
    expect(pick(answer, 'data.items[-1].name')).toBe('b');
    expect(pick(answer, '')).toBe(answer);
  });

  it('is undefined for missing keys and never reaches the prototype', () => {
    expect(pick(answer, 'data.items[5]')).toBeUndefined();
    expect(pick(answer, 'data.nope')).toBeUndefined();
    expect(pick({}, 'constructor')).toBeUndefined();
    expect(pick({}, '__proto__')).toBeUndefined();
    expect(pick(answer, 'ok.length')).toBeUndefined();
  });
});

describe('linkOf', () => {
  it('links http(s) only', () => {
    expect(linkOf('https://a.example/x')).toBe('https://a.example/x');
    expect(linkOf('javascript:alert(1)')).toBeNull();
    expect(linkOf('data:text/html,x')).toBeNull();
    expect(linkOf(42)).toBeNull();
  });
});

describe('renderTemplate', () => {
  it('lists the items at the list path up to the limit', () => {
    const rendered = renderTemplate(
      { list: 'data.items', fields: [{ label: '', path: 'name' }, { label: '가격', path: 'price' }, { label: '', path: 'url' }], limit: 1 },
      answer,
    );
    expect(rendered).toEqual({
      kind: 'list',
      total: 2,
      rows: [[
        { label: '', text: 'a', href: null },
        { label: '가격', text: '1,234.5', href: null },
        { label: '', text: 'https://a.example/x', href: 'https://a.example/x' },
      ]],
    });
  });

  it('shows fields of the answer itself, missing ones as a dash', () => {
    expect(renderTemplate({ list: '', fields: [{ label: '상태', path: 'ok' }, { label: '없음', path: 'x.y' }], limit: 10 }, answer))
      .toEqual({ kind: 'fields', cells: [{ label: '상태', text: 'true', href: null }, { label: '없음', text: '—', href: null }] });
  });

  it('names a list path that is not an array', () => {
    expect(renderTemplate({ list: 'data', fields: [], limit: 10 }, answer).kind).toBe('error');
  });

  it('shows the JSON when nothing is picked, to find paths', () => {
    expect(renderTemplate({ list: '', fields: [], limit: 10 }, { a: 1 })).toEqual({ kind: 'raw', text: '{\n  "a": 1\n}' });
  });
});

describe('field lines', () => {
  it('round-trips labels and paths', () => {
    const fields = [{ label: '이름', path: 'name' }, { label: '', path: 'price' }];
    expect(parseFieldLines(formatFieldLines(fields))).toEqual(fields);
    expect(parseFieldLines('  이름 = a.b \n\n c[0] ')).toEqual([{ label: '이름', path: 'a.b' }, { label: '', path: 'c[0]' }]);
  });

  it('reports a malformed path', () => {
    expect(parseFieldLines('x = a..b')).toEqual({ error: "경로 'a..b'의 형식이 올바르지 않습니다." });
  });
});
