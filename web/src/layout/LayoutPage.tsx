import { type ReactNode, useMemo } from 'react';
import { ResponsiveGridLayout, useContainerWidth } from 'react-grid-layout';
import { LoginPanel } from '../dashboard/LoginPanel.tsx';
import { WidgetFrame } from '../dashboard/WidgetFrame.tsx';
import { BriefsLayout } from '../hackathons/BriefsTab.tsx';
import { HackathonsBoard } from '../hackathons/HackathonsPage.tsx';
import { RunnerLayout } from '../hackathons/RunnerTab.tsx';
import {
  BREAKPOINTS,
  breakpointFor,
  COLS,
  GRID_GAP,
  GRID_ROW_HEIGHT,
  normalizeLayout,
  placedLayouts,
  type Size,
} from '../lib/layout.ts';
import { type CardKey, DASHBOARD_LAYOUT, GRID_PAGES, type GridPageId, PAGE_CARDS } from '../lib/layoutConfig.ts';
import type { WidgetInstance } from '../lib/model.ts';
import { DASHBOARD_HASH } from '../lib/route.ts';
import { useActiveAccount } from '../lib/session.ts';
import { MailAccounts } from '../mail/MailPage.tsx';
import { StockDetail } from '../stocks/StockDetail.tsx';
import { StocksHome } from '../stocks/StocksHome.tsx';
import { StocksScheduleLayout, useDefaultSymbol, useStocksRefresh } from '../stocks/StocksPage.tsx';
import { Card, CardState, PlannedCard } from '../widgets/Card.tsx';
import { findWidget } from '../widgets/registry.ts';
import { PageLayout } from './PageLayout.tsx';

const MARGIN = [GRID_GAP, GRID_GAP] as const;
const NO_PADDING = [0, 0] as const;
/** Symbol for the stock tab preview when the watchlist is empty. */
const SAMPLE_SYMBOL = '005930';
const ignore = () => {};

/** A real card's place while signed out: its key, without the data it would load. */
function Stub({ name }: { name: string }) {
  return (
    <Card title={name}>
      <CardState kind="empty">로그인하면 실제 카드가 보입니다.</CardState>
    </Card>
  );
}

function stubCards<P extends GridPageId>(page: P): Record<CardKey<P>, ReactNode> {
  const cards: readonly string[] = PAGE_CARDS[page];
  return Object.fromEntries(cards.map((name) => [name, <Stub key={name} name={name} />])) as Record<CardKey<P>, ReactNode>;
}

/** The slots of the default dashboard: those DASHBOARD_LAYOUT places (`at`), planned ones included. */
const PLACED_SLOTS = DASHBOARD_LAYOUT.slots.filter((slot) => slot.at !== undefined);

/** The default dashboard from DASHBOARD_LAYOUT on the dashboard's own grid, without saved changes. */
function BoardPreview({ live }: { live: boolean }) {
  const { width, containerRef, mounted } = useContainerWidth();
  const { widgets, layouts } = useMemo(() => {
    const instances: WidgetInstance[] = PLACED_SLOTS.map((slot, index) => ({
      id: `layout-preview-${index}`,
      type: 'widget' in slot ? slot.widget : 'planned',
      config: {},
    }));
    const placements = PLACED_SLOTS.flatMap((slot, index) =>
      slot.at === undefined ? [] : [{ i: `layout-preview-${index}`, ...slot.at, w: slot.w, h: slot.h }],
    );
    const sizes = new Map<string, Size>(PLACED_SLOTS.map((slot, index) => [`layout-preview-${index}`, slot]));
    return normalizeLayout(
      { version: 1, widgets: instances, layouts: placedLayouts(placements) },
      (widget) => sizes.get(widget.id) ?? { w: 4, h: 4 },
    );
  }, []);

  return (
    <div ref={containerRef}>
      {mounted && (
        <ResponsiveGridLayout
          width={width}
          breakpoint={breakpointFor(width)}
          breakpoints={BREAKPOINTS}
          cols={COLS}
          layouts={layouts}
          rowHeight={GRID_ROW_HEIGHT}
          margin={MARGIN}
          containerPadding={NO_PADDING}
          dragConfig={{ enabled: false }}
          resizeConfig={{ enabled: false }}
        >
          {widgets.map((widget, index) => {
            const slot = PLACED_SLOTS[index];
            if (slot === undefined) return null;
            return (
              <div key={widget.id} className="widget" data-slot={'widget' in slot ? slot.widget : 'planned'}>
                {'planned' in slot ? (
                  <PlannedCard slot={slot} />
                ) : live ? (
                  <WidgetFrame widget={widget} editing={false} onConfigChange={ignore} />
                ) : (
                  <Stub name={findWidget(slot.widget)?.title ?? slot.widget} />
                )}
              </div>
            );
          })}
        </ResponsiveGridLayout>
      )}
    </div>
  );
}

/** The stocks tabs need account data; their refresh runs only while signed in. */
function StocksRefresh() {
  useStocksRefresh();
  return null;
}

function StockDetailPreview({ accountId }: { accountId: number }) {
  const symbol = useDefaultSymbol() ?? SAMPLE_SYMBOL;
  return <StockDetail accountId={accountId} symbol={symbol} />;
}

/** Each grid page from GRID_PAGES, built by its own page module. */
function gridPreview(page: GridPageId, accountId: number | null): ReactNode {
  if (page === 'mail') {
    // MailAccounts is the inbox itself; the stand-ins get the same full-height frame.
    if (accountId !== null) return <MailAccounts accountId={accountId} />;
    return <div className="mail-page-inbox"><PageLayout page="mail" cards={stubCards('mail')} /></div>;
  }
  if (accountId === null) return <PageLayout page={page} cards={stubCards(page)} />;
  switch (page) {
    case 'stocksHome':
      return <StocksHome selected={null} onOpen={ignore} />;
    case 'stocksDetail':
      return <StockDetailPreview accountId={accountId} />;
    case 'stocksSchedule':
      return <StocksScheduleLayout />;
    case 'hackathons':
      return <HackathonsBoard />;
    case 'hackathonsRunner':
      return <RunnerLayout />;
    case 'hackathonsBriefs':
      return <BriefsLayout />;
  }
}

/** Page class each preview sits in, for that page's colour tokens and rules. */
const PAGE_CLASS: Record<GridPageId, string> = {
  stocksHome: 'stocks',
  stocksDetail: 'stocks',
  stocksSchedule: 'stocks',
  hackathons: 'hackathons',
  hackathonsRunner: 'hackathons',
  hackathonsBriefs: 'hackathons',
  mail: 'mail-page',
};

function Section({ id, title, hash, children }: { id: string; title: string; hash: string; children: ReactNode }) {
  return (
    <section className="layout-preview-section" aria-labelledby={`layout-preview-${id}`}>
      <header className="layout-preview-head">
        <h2 id={`layout-preview-${id}`}>{title}</h2>
        <a href={hash}>{hash}</a>
        <code>{id}</code>
      </header>
      {children}
    </section>
  );
}

/**
 * #/layout: every page as lib/layoutConfig.ts places it. Real cards render as
 * they do on their page (signed in) or as labelled stand-ins (signed out);
 * planned features are dashed cards. Each slot shows its config key.
 */
export function LayoutPage() {
  const { session, account } = useActiveAccount();
  const accountId = account?.id ?? null;

  return (
    <main className="page layout-preview">
      <header className="card page-bar">
        <h1>배치 미리보기</h1>
        <span className="card-note">lib/layoutConfig.ts · 실선 카드는 실제 기능, 점선 카드는 예정 기능</span>
        <a className="pill pill-quiet page-bar-exit" href={DASHBOARD_HASH} aria-label="대시보드로" title="대시보드로">
          ←
        </a>
      </header>
      {account === null && <LoginPanel session={session} />}
      {accountId !== null && <StocksRefresh />}
      <Section id="DASHBOARD_LAYOUT" title={`${DASHBOARD_LAYOUT.title} (기본 배치)`} hash={DASHBOARD_LAYOUT.hash}>
        {/* Outside `.dashboard`, so a widget double-click does not dive from the preview. */}
        <BoardPreview live={accountId !== null} />
      </Section>
      {(Object.keys(GRID_PAGES) as GridPageId[]).map((page) => (
        <Section key={page} id={page} title={GRID_PAGES[page].title} hash={GRID_PAGES[page].hash}>
          <div className={`layout-preview-page ${PAGE_CLASS[page]}`}>{gridPreview(page, accountId)}</div>
        </Section>
      ))}
    </main>
  );
}
