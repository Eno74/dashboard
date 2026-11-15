import { afterEach, expect, it, vi } from 'vitest';

vi.mock('react', () => ({ useLayoutEffect: (effect: () => unknown) => effect() }));

afterEach(() => {
  vi.unstubAllGlobals();
  vi.resetModules();
});

function rect(left: number, top: number, width: number, height: number): DOMRect {
  return { left, top, width, height, right: left + width, bottom: top + height, x: left, y: top, toJSON() {} } as DOMRect;
}

async function handoff(origin?: DOMRect) {
  const startRect = rect(300, 345, 400, 50);
  const startFrames: Keyframe[][] = [];
  const animation = () => ({ finished: Promise.resolve(), cancel: vi.fn() });
  const start = {
    getBoundingClientRect: () => startRect,
    animate: (frames: Keyframe[]) => { startFrames.push(frames); return animation(); },
  };
  vi.stubGlobal('window', { matchMedia: () => ({ matches: false }) });
  vi.stubGlobal('innerWidth', 1000);
  vi.stubGlobal('innerHeight', 800);
  vi.stubGlobal('location', { hash: '#/dashboard' });
  vi.stubGlobal('document', {
    querySelector: (selector: string) => selector === '.start .search' ? start : null,
    querySelectorAll: () => [],
  });
  const dashboard = {
    getBoundingClientRect: () => rect(200, 100, 300, 40),
    closest: () => ({ querySelectorAll: () => [], classList: { add() {}, remove() {} } }),
    animate: animation,
  } as unknown as HTMLFormElement;
  // Fresh module loading models a full dashboard reload, which clears the in-memory entry origin.
  const { preparePortal, returnThroughSearch, useStartReturn } = await import('./portalTransition.ts');
  if (origin) preparePortal(origin);
  await returnThroughSearch(dashboard, new AbortController().signal);
  // biome-ignore lint/correctness/useHookAtTopLevel: layout effects are mocked to exercise the route-remount handoff without a DOM renderer
  useStartReturn();
  const transform = String(startFrames[0]?.[0]?.transform);
  const translation = /translate\(([-\d.]+)px, ([-\d.]+)px\)/.exec(transform);
  const scale = /scale\(([-\d.]+), ([-\d.]+)\)/.exec(transform);
  return {
    centerX: startRect.left + startRect.width / 2 + Number(translation?.[1] ?? 0),
    centerY: startRect.top + startRect.height / 2 + Number(translation?.[2] ?? 0),
    width: startRect.width * Number(scale?.[1] ?? 1),
    height: startRect.height * Number(scale?.[2] ?? 1),
    restingTransform: startFrames[0]?.[1]?.transform,
  };
}

it('hands off at the flight endpoint after a dashboard reload without an entry origin', async () => {
  const bounds = await handoff();
  expect(bounds.centerX).toBeCloseTo(500);
  expect(bounds.centerY).toBeCloseTo(400);
  expect(bounds.width).toBeCloseTo(354);
  expect(bounds.height).toBeCloseTo(47.2);
  expect(bounds.restingTransform).toBe('translate(0, 0) scale(1)');
});

it('preserves the endpoint when the start screen layout changed since dashboard entry', async () => {
  const bounds = await handoff(rect(250, 310, 420, 44));
  expect(bounds.centerX).toBeCloseTo(460);
  expect(bounds.centerY).toBeCloseTo(332);
  expect(bounds.width).toBeCloseTo(495.6);
  expect(bounds.height).toBeCloseTo(51.92);
});
