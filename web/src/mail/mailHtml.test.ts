import { describe, expect, it } from 'vitest';
import { readableOnDark } from './mailHtml.ts';

describe('readableOnDark', () => {
  it('turns dark gray text near-white and keeps alpha', () => {
    expect(readableOnDark('rgb(0, 0, 0)')).toBe('rgb(230 230 230)');
    expect(readableOnDark('rgba(34, 34, 34, 0.5)')).toBe('rgb(230 230 230 / 0.5)');
  });

  it('lightens dark colored text but keeps its hue', () => {
    const lighter = readableOnDark('rgb(0, 0, 139)');
    expect(lighter).not.toBeNull();
    const [r, g, b] = (lighter ?? '').match(/\d+/g)?.map(Number) ?? [];
    expect(b).toBeGreaterThan(200);
    expect(b).toBeGreaterThan(r ?? 255);
    expect(b).toBeGreaterThan(g ?? 255);
  });

  it('leaves readable, transparent and unparsable colors alone', () => {
    expect(readableOnDark('rgb(255, 255, 255)')).toBeNull();
    expect(readableOnDark('rgb(230, 236, 245)')).toBeNull();
    expect(readableOnDark('rgba(0, 0, 0, 0)')).toBeNull();
    expect(readableOnDark('color(display-p3 0 0 0)')).toBeNull();
  });
});
