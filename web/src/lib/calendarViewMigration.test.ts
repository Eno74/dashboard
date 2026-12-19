import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { memoryStorage } from '../test/memoryStorage.ts';
import { adoptLegacyCalendarViews, DEFAULT_HACKATHON_FILTER, deviceLayoutStore, settings, updateSettings } from './cache.ts';
import type { DashboardLayout } from './model.ts';

const weatherLocation = { name: '서울', latitude: 37.57, longitude: 126.98 };
const hackathonFilter = DEFAULT_HACKATHON_FILTER;

beforeEach(() => {
  vi.stubGlobal('localStorage', memoryStorage());
  settings.set({ weatherLocation: null, hackathonFilter, statusBar: true, linksOnlyPages: [] });
});

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

function seed(widgets: DashboardLayout['widgets'], views: Record<string, unknown>) {
  deviceLayoutStore.set({ version: 1, widgets, layouts: {} });
  localStorage.setItem(settings.key, JSON.stringify({ weatherLocation, calendarViews: views }));
}

it('moves matching calendar preferences, preserves explicit config, and removes orphan ids', () => {
  seed([
    { id: 'old', type: 'calendar-month', config: { custom: true } },
    { id: 'new', type: 'calendar-month', config: { view: 'agenda' } },
    { id: 'memo', type: 'memo', config: {} },
  ], { old: 'month', new: 'month', deleted: 'month', memo: 'month' });
  adoptLegacyCalendarViews();
  expect(deviceLayoutStore.get()?.widgets.map(({ config }) => config)).toEqual([
    { custom: true, view: 'month' }, { view: 'agenda' }, {},
  ]);
  expect(JSON.parse(localStorage.getItem(settings.key) ?? '{}')).toEqual({ weatherLocation, hackathonFilter, statusBar: true, linksOnlyPages: [] });
  expect(settings.get().weatherLocation).toEqual(weatherLocation);
});

it('keeps the legacy map through repeated refused layout writes and later retries', () => {
  seed([{ id: 'old', type: 'calendar-month', config: {} }], { old: 'month' });
  const write = localStorage.setItem.bind(localStorage);
  const spy = vi.spyOn(localStorage, 'setItem').mockImplementation((key, value) => {
    if (key === deviceLayoutStore.key) throw new Error('quota');
    write(key, value);
  });
  adoptLegacyCalendarViews();
  adoptLegacyCalendarViews();
  expect(JSON.parse(localStorage.getItem(settings.key) ?? '{}').calendarViews).toEqual({ old: 'month' });
  expect(JSON.parse(localStorage.getItem(deviceLayoutStore.key) ?? '{}').widgets[0].config).toEqual({});
  spy.mockRestore();
  adoptLegacyCalendarViews();
  expect(JSON.parse(localStorage.getItem(deviceLayoutStore.key) ?? '{}').widgets[0].config.view).toBe('month');
  expect(JSON.parse(localStorage.getItem(settings.key) ?? '{}')).toEqual({ weatherLocation, hackathonFilter, statusBar: true, linksOnlyPages: [] });
});

it('does not overwrite a newer widget choice when legacy cleanup initially fails', () => {
  seed([{ id: 'old', type: 'calendar-month', config: {} }], { old: 'month' });
  const write = localStorage.setItem.bind(localStorage);
  const spy = vi.spyOn(localStorage, 'setItem').mockImplementation((key, value) => {
    if (key === settings.key) throw new Error('quota');
    write(key, value);
  });
  adoptLegacyCalendarViews();
  expect(JSON.parse(localStorage.getItem(settings.key) ?? '{}').calendarViews).toEqual({ old: 'month' });
  deviceLayoutStore.set({ version: 1, widgets: [{ id: 'old', type: 'calendar-month', config: { view: 'agenda' } }], layouts: {} });
  spy.mockRestore();
  adoptLegacyCalendarViews();
  expect(deviceLayoutStore.get()?.widgets[0]?.config.view).toBe('agenda');
  expect(JSON.parse(localStorage.getItem(settings.key) ?? '{}')).toEqual({ weatherLocation, hackathonFilter, statusBar: true, linksOnlyPages: [] });
});

it('preserves pending calendar migration data while the user changes weather settings', () => {
  seed([{ id: 'old', type: 'calendar-month', config: {} }], { old: 'month' });
  const write = localStorage.setItem.bind(localStorage);
  vi.spyOn(localStorage, 'setItem').mockImplementation((key, value) => {
    if (key === deviceLayoutStore.key) throw new Error('quota');
    write(key, value);
  });
  expect(updateSettings({ weatherLocation: null })).toBe(true);
  expect(JSON.parse(localStorage.getItem(settings.key) ?? '{}')).toEqual({ weatherLocation: null, hackathonFilter, statusBar: true, linksOnlyPages: [], calendarViews: { old: 'month' } });
});

it('can replace malformed settings without affecting the layout', () => {
  seed([{ id: 'calendar', type: 'calendar-month', config: { view: 'month' } }], {});
  localStorage.setItem(settings.key, '{broken');
  const before = deviceLayoutStore.get();
  expect(updateSettings({ weatherLocation })).toBe(true);
  expect(settings.get()).toEqual({ weatherLocation, hackathonFilter, statusBar: true, linksOnlyPages: [] });
  expect(deviceLayoutStore.get()).toEqual(before);
});
