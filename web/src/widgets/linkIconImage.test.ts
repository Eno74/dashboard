import { describe, expect, it } from 'vitest';
import { firstImage, fitIcon, iconFileProblem, LINK_ICON_SIZE } from './linkIconImage.ts';

describe('fitIcon', () => {
  it('scales a large image down into a centered square', () => {
    expect(fitIcon(400, 200, LINK_ICON_SIZE)).toEqual({ size: 96, x: 0, y: 24, w: 96, h: 48 });
    expect(fitIcon(100, 300, LINK_ICON_SIZE)).toEqual({ size: 96, x: 32, y: 0, w: 32, h: 96 });
  });

  it('never scales a small icon up', () => {
    expect(fitIcon(16, 16, LINK_ICON_SIZE)).toEqual({ size: 16, x: 0, y: 0, w: 16, h: 16 });
    expect(fitIcon(32, 20, LINK_ICON_SIZE)).toEqual({ size: 32, x: 0, y: 6, w: 32, h: 20 });
  });
});

describe('iconFileProblem', () => {
  it('accepts raster images and refuses SVG and huge files', () => {
    expect(iconFileProblem({ type: 'image/png', size: 1000 })).toBeNull();
    expect(iconFileProblem({ type: 'image/x-icon', size: 1000 })).toBeNull();
    expect(iconFileProblem({ type: 'image/svg+xml', size: 1000 })).not.toBeNull();
    expect(iconFileProblem({ type: 'constructor', size: 1000 })).not.toBeNull();
    expect(iconFileProblem({ type: 'image/png', size: 11 << 20 })).not.toBeNull();
  });
});

describe('firstImage', () => {
  it('picks the first image among other files', () => {
    const text = new File(['x'], 'a.txt', { type: 'text/plain' });
    const image = new File(['x'], 'a.png', { type: 'image/png' });
    expect(firstImage([text, image])).toBe(image);
    expect(firstImage([text])).toBeUndefined();
    expect(firstImage(null)).toBeUndefined();
  });
});
