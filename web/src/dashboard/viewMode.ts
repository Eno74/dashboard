// How a dashboard page is shown: its widgets, or only its links (links, eclass rooms). The choice
// is kept per page in this browser's settings (`Settings.linksOnlyPages`).

export type DashboardView = 'widgets' | 'links';

/** Id of the dashboard's single page; the key its view is kept under. */
export const DASHBOARD_PAGE_ID = 'main';

export function viewOf(linksOnlyPages: readonly string[], pageId: string): DashboardView {
  return linksOnlyPages.includes(pageId) ? 'links' : 'widgets';
}

/** The links-only pages after setting one page's view; other pages keep theirs. */
export function withView(linksOnlyPages: readonly string[], pageId: string, view: DashboardView): string[] {
  const others = linksOnlyPages.filter((id) => id !== pageId);
  return view === 'links' ? [...others, pageId] : others;
}
