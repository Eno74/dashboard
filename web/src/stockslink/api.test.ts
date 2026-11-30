import { afterEach, describe, expect, it, vi } from 'vitest';
import { getStocksLink, getStocksSummary, SUMMARY_NOT_CONFIGURED, SUMMARY_NOT_OWNER, SUMMARY_UNAVAILABLE } from './api.ts';

afterEach(() => {
  vi.unstubAllGlobals();
});

const item = { symbol: '000001', name: '예시전자', currency: 'KRW', price: 71200, changeRate: 1.71, grade: 2 } as const;
const summary = { asOf: '2026-11-27T06:30:00Z', weather: 'partly', items: [item] } as const;

describe('stocks hand-off API', () => {
  it('reads the service origin, or null for the dashboard\'s own stocks', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => Response.json({ url: 'https://stocks.example.com' })));
    expect(await getStocksLink()).toEqual({ url: 'https://stocks.example.com' });
    vi.stubGlobal('fetch', vi.fn(async () => Response.json({ url: null })));
    expect(await getStocksLink()).toEqual({ url: null });
  });

  it.each(['javascript:alert(1)', 'https://stocks.example.com/path', '//stocks.example.com'])('refuses %s as the origin', async (url) => {
    vi.stubGlobal('fetch', vi.fn(async () => Response.json({ url })));
    await expect(getStocksLink()).rejects.toThrow('서버 응답의 형식이 올바르지 않습니다.');
  });

  it('asks this page\'s own server, without a token of its own, and keeps the known fields', async () => {
    const fetchMock = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) =>
      Response.json({ ...summary, extra: 1, items: [{ ...item, extra: 2 }] }));
    vi.stubGlobal('fetch', fetchMock);
    expect(await getStocksSummary()).toEqual(summary);
    const [input, init] = fetchMock.mock.calls[0] ?? [];
    expect(input).toBe('/api/stocks-summary');
    expect(init?.credentials).toBe('same-origin');
    expect(new Headers(init?.headers).has('Authorization')).toBe(false);
  });

  it('keeps unknown values null', async () => {
    const unknown = { asOf: null, weather: null, items: [{ ...item, name: '000001', price: null, changeRate: null, grade: null }] };
    vi.stubGlobal('fetch', vi.fn(async () => Response.json(unknown)));
    expect(await getStocksSummary()).toEqual(unknown);
  });

  it.each([
    ['weather outside the contract', { ...summary, weather: 'partly-cloudy' }],
    ['grade outside −2…2', { ...summary, items: [{ ...item, grade: 3 }] }],
    ['price as text', { ...summary, items: [{ ...item, price: '71200' }] }],
    ['asOf that is no time', { ...summary, asOf: 'yesterday' }],
  ])('rejects a %s', async (_name, body) => {
    vi.stubGlobal('fetch', vi.fn(async () => Response.json(body)));
    await expect(getStocksSummary()).rejects.toThrow('서버 응답의 형식이 올바르지 않습니다.');
  });

  it.each([[403, SUMMARY_NOT_OWNER], [502, SUMMARY_UNAVAILABLE], [503, SUMMARY_NOT_CONFIGURED]])('maps %i to a fixed message', async (status, message) => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response('private', { status })));
    await expect(getStocksSummary()).rejects.toThrow(message);
  });
});
