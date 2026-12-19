// Config of the group widget: other widgets kept as tabs in one grid cell.
// Each tab is a whole WidgetInstance, so a widget keeps its own config inside the group.
import { isWidgetInstance } from '../lib/layout.ts';
import type { WidgetInstance } from '../lib/model.ts';

/** Registry key of the group widget; a group never holds another group. */
export const GROUP_TYPE = 'group';

export interface GroupConfig {
  tabs: WidgetInstance[];
  /** Id of the tab shown, remembered on this device; null only when there are no tabs. */
  active: string | null;
}

/**
 * Reads a group's config. Malformed tabs, nested groups, retired kinds and repeated ids are
 * dropped; an unknown or missing `active` falls back to the first tab.
 */
export function groupConfigOf(config: Record<string, unknown>, retired: Readonly<Record<string, true>>): GroupConfig {
  const seen = new Set<string>();
  const tabs = (Array.isArray(config.tabs) ? config.tabs : []).filter((tab): tab is WidgetInstance => {
    if (!isWidgetInstance(tab) || tab.type === GROUP_TYPE || Object.hasOwn(retired, tab.type) || seen.has(tab.id)) {
      return false;
    }
    seen.add(tab.id);
    return true;
  });
  const active = tabs.find((tab) => tab.id === config.active)?.id ?? tabs[0]?.id ?? null;
  return { tabs, active };
}

/** Appends a tab and shows it. */
export function addTab(group: GroupConfig, tab: WidgetInstance): GroupConfig {
  return { tabs: [...group.tabs, tab], active: tab.id };
}

/** Removes a tab; when it was shown, its right neighbour (or the new last tab) is shown instead. */
export function removeTab(group: GroupConfig, id: string): GroupConfig {
  const index = group.tabs.findIndex((tab) => tab.id === id);
  if (index < 0) return group;
  const tabs = group.tabs.filter((tab) => tab.id !== id);
  const active = group.active === id ? (tabs[Math.min(index, tabs.length - 1)]?.id ?? null) : group.active;
  return { tabs, active };
}

/** Moves a tab `delta` places along the tab row, stopping at either end. */
export function moveTab(group: GroupConfig, id: string, delta: number): GroupConfig {
  const from = group.tabs.findIndex((tab) => tab.id === id);
  if (from < 0) return group;
  const to = Math.max(0, Math.min(group.tabs.length - 1, from + delta));
  if (to === from) return group;
  const tabs = [...group.tabs];
  const [moved] = tabs.splice(from, 1);
  if (moved !== undefined) tabs.splice(to, 0, moved);
  return { ...group, tabs };
}

export function selectTab(group: GroupConfig, id: string): GroupConfig {
  return group.tabs.some((tab) => tab.id === id) ? { ...group, active: id } : group;
}

/** Replaces one tab's own widget config. */
export function setTabConfig(group: GroupConfig, id: string, config: Record<string, unknown>): GroupConfig {
  return { ...group, tabs: group.tabs.map((tab) => (tab.id === id ? { ...tab, config } : tab)) };
}
