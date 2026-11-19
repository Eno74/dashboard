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

function classes() {
  return { add() {}, remove() {} };
}

function diveStage() {
  const keyframes = new Map<string, Keyframe[][]>();
  const element = (name: string, bounds: DOMRect, extra: object = {}) => ({
    getBoundingClientRect: () => bounds,
    animate: (frames: Keyframe[]) => {
      keyframes.set(name, [...(keyframes.get(name) ?? []), frames]);
      return { finished: Promise.resolve(), cancel: vi.fn() };
    },
    classList: classes(),
    ...extra,
  });
  const widget = { classList: classes() };
  const frames: unknown[] = [];
  const dashboard = {
    classList: classes(),
    matches: () => false,
    querySelector: () => null,
    querySelectorAll: (selector: string) => selector === '.widget-frame' ? frames : [],
  };
  const closest = (selector: string) => selector === '.dashboard' ? dashboard : selector === '.widget' ? widget : null;
  const ghost = {
    ...element('ghost', rect(200, 100, 200, 200)),
    style: {},
    querySelectorAll: () => [],
    removeAttribute: vi.fn(),
    setAttribute: vi.fn(),
    getAnimations: () => [],
    remove: vi.fn(),
  };
  const a = element('a', rect(200, 100, 200, 200), { closest, cloneNode: () => ghost });
  const b = element('b', rect(600, 100, 200, 200), { closest });
  frames.push(a, b);
  const page = element('page', rect(0, 0, 1000, 800), { querySelectorAll: () => [] });
  const container = { current: { closest } };
  const navigation = new EventTarget();
  const scrollTo = vi.fn();
  vi.stubGlobal('window', {
    matchMedia: () => ({ matches: false }),
    getSelection: () => null,
    scrollY: 120,
    scrollTo,
    addEventListener: navigation.addEventListener.bind(navigation),
    removeEventListener: navigation.removeEventListener.bind(navigation),
  });
  vi.stubGlobal('innerWidth', 1000);
  vi.stubGlobal('innerHeight', 800);
  vi.stubGlobal('location', { hash: '#/dashboard' });
  vi.stubGlobal('document', { activeElement: null, querySelector: () => null, body: { append: vi.fn() } });
  vi.stubGlobal('HTMLElement', class {});
  return { keyframes, ghost, a: a as unknown as HTMLElement, page: page as unknown as HTMLElement, container, navigation, scrollTo };
}

it('hands the dived widget over to the page and back through a copy', async () => {
  const stage = diveStage();
  const { diveIntoWidget, surfaceToDashboard, useDashboardSurface } = await import('./portalTransition.ts');
  await diveIntoWidget(stage.a, '#/stocks', new AbortController().signal);
  expect(location.hash).toBe('#/stocks');
  // The dived widget is hidden from the start; its copy flies the whole trip in one animation and fades over the page.
  expect(stage.keyframes.get('a')?.[0]).toEqual([{ opacity: 0 }, { opacity: 0 }]);
  const trip = stage.keyframes.get('ghost')?.[0];
  expect(trip?.map(({ transform, opacity }) => [transform, opacity])).toEqual([
    ['scale(1)', 1],
    ['scale(1.8)', 1],
    ['scale(2.4)', 0],
  ]);
  // The route changes halfway through the trip's time, where its eased progress is well past half.
  expect(Number(trip?.[1]?.offset)).toBeGreaterThan(.5);
  await surfaceToDashboard(stage.page, '.stocks-panel', new AbortController().signal);
  expect(location.hash).toBe('#/dashboard');
  // The copy flies back the whole trip in one animation, landing on the widget at its resting size.
  expect(stage.keyframes.get('ghost')?.[1]?.map(({ transform, opacity }) => [transform, opacity])).toEqual([
    ['scale(2.4)', 0],
    ['scale(1.8)', 1],
    ['scale(1)', 1],
  ]);
  stage.keyframes.clear();
  useDashboardSurface(stage.container as never, true);
  expect(stage.scrollTo).toHaveBeenCalledWith(0, 120);
  // The remounted widget stays hidden under the copy until it lands; the others fly back in.
  expect(stage.keyframes.get('a')?.[0]).toEqual([{ opacity: 0 }, { opacity: 0 }]);
  expect(stage.keyframes.get('b')?.[0]?.[0]?.transform).toBe('translate(320px, 0px) scale(1.8)');
});

it.each([
  ['a different destination', '#/stocks'],
  ['the same destination reopened after leaving', '#/hackathons'],
])('ignores a dive origin kept for another visit: %s', async (_, hash) => {
  const stage = diveStage();
  const frames: Keyframe[][] = [];
  const panel = {
    getBoundingClientRect: () => rect(100, 100, 200, 100),
    animate: (keyframes: Keyframe[]) => {
      frames.push(keyframes);
      return { finished: Promise.resolve(), cancel: vi.fn() };
    },
  };
  const page = { classList: classes(), querySelectorAll: () => [panel] } as unknown as HTMLElement;
  const { diveIntoWidget, surfaceToDashboard, useDashboardSurface, useDiveArrival } = await import('./portalTransition.ts');
  const { signal } = new AbortController();
  await diveIntoWidget(stage.a, '#/hackathons', signal);
  if (hash === '#/hackathons') {
    location.hash = '#/dashboard';
    stage.navigation.dispatchEvent(Object.assign(new Event('hashchange'), { oldURL: 'https://example.test/#/hackathons' }));
  }
  location.hash = hash;
  // biome-ignore lint/correctness/useHookAtTopLevel: layout effects are mocked to exercise navigation without a DOM renderer
  useDiveArrival({ current: page }, '.panel');
  await surfaceToDashboard(page, '.panel', signal);
  useDashboardSurface(stage.container as never, true);
  // No arrival animation; the exit shrinks toward the viewport centre (500, 400).
  expect(frames).toHaveLength(1);
  expect(frames[0]?.[1]?.transform).toBe('translate(75px, 62.5px) scale(0.75)');
  expect(stage.scrollTo).toHaveBeenCalledWith(0, 0);
});

it('surfaces into the viewport centre without a dive after a reload', async () => {
  const stage = diveStage();
  const panel = {
    getBoundingClientRect: () => rect(100, 100, 200, 100),
    animate: (frames: Keyframe[]) => { stage.keyframes.set('panel', [frames]); return { finished: Promise.resolve(), cancel: vi.fn() }; },
  };
  const querySelectorAll = vi.fn(() => [panel]);
  const page = { classList: classes(), querySelectorAll } as unknown as HTMLElement;
  const { surfaceToDashboard } = await import('./portalTransition.ts');
  await surfaceToDashboard(page, '.hackathons-panel', new AbortController().signal);
  expect(querySelectorAll).toHaveBeenCalledWith('.hackathons-panel');
  // Panel centre (200, 150) shrinks to 0.75 toward (500, 400) as the page leaves.
  expect(stage.keyframes.get('panel')?.[0]?.[1]?.transform).toBe('translate(75px, 62.5px) scale(0.75)');
});
