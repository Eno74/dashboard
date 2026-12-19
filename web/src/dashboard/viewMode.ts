// How a dashboard page is shown: its widgets, or only its links (links, eclass rooms). The choice
// is kept per page id in this browser's settings (`Settings.linksOnlyPages`). The page a layout saved
// before pages becomes keeps the id 'main', so a choice saved then stays with that page.

export type DashboardView = 'widgets' | 'links';

export function viewOf(linksOnlyPages: readonly string[], pageId: string): DashboardView {
  return linksOnlyPages.includes(pageId) ? 'links' : 'widgets';
}

/** The links-only pages after setting one page's view; other pages keep theirs. */
export function withView(linksOnlyPages: readonly string[], pageId: string, view: DashboardView): string[] {
  const others = linksOnlyPages.filter((id) => id !== pageId);
  return view === 'links' ? [...others, pageId] : others;
}
