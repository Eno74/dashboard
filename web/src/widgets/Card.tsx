// Card shell shared by dashboard widgets and page sections (styles/layout.css).
import type { HTMLAttributes, ReactNode } from 'react';
import { useId } from 'react';
import type { PlannedSlot } from '../lib/layoutConfig.ts';

const ISSUES_URL = 'https://github.com/Eno74/dashboard/issues/';

export interface CardProps extends Omit<HTMLAttributes<HTMLElement>, 'title'> {
  /** Heading with the accent dot; the card is labelled by it unless aria-label is given. */
  title?: ReactNode;
  titleClassName?: string;
  /** Inline text after the title (totals, "as of" times). */
  meta?: ReactNode;
  /** Controls at the end of the head. */
  actions?: ReactNode;
  as?: 'section' | 'article' | 'nav' | 'li' | 'div';
  /** Fills a fixed-size cell (dashboard grid item) and scrolls its body. */
  fill?: boolean;
  bodyClassName?: string;
}

export function Card({
  title,
  titleClassName,
  meta,
  actions,
  as: Element = 'section',
  fill = false,
  className,
  bodyClassName,
  children,
  ...rest
}: CardProps) {
  const titleId = useId();
  const labelled = title !== undefined && rest['aria-label'] === undefined && rest['aria-labelledby'] === undefined;
  const classes = ['card', fill ? 'card-fill' : null, className].filter(Boolean).join(' ');
  return (
    <Element className={classes} aria-labelledby={labelled ? titleId : undefined} {...rest}>
      {(title !== undefined || actions !== undefined) && (
        <header className="card-head">
          {title !== undefined && (
            <h2 id={titleId} className={titleClassName ? `card-title ${titleClassName}` : 'card-title'}>
              {title}
            </h2>
          )}
          {meta}
          {actions !== undefined && <div className="card-actions">{actions}</div>}
        </header>
      )}
      <div className={bodyClassName ? `card-body ${bodyClassName}` : 'card-body'}>{children}</div>
    </Element>
  );
}

/**
 * Loading, empty and failed states inside a card. Data that has never been
 * fetched and an empty result are different states; say which one it is.
 */
export function CardState({ kind, children }: { kind: 'loading' | 'empty' | 'error'; children: ReactNode }) {
  if (kind === 'error') return <p className="cache-error" role="alert">{children}</p>;
  return (
    <p className="card-note" role={kind === 'loading' ? 'status' : undefined}>
      {children}
    </p>
  );
}

/** Dashed card for a planned feature (layoutConfig.ts); never shows sample numbers. */
export function PlannedCard({ slot }: { slot: PlannedSlot }) {
  return (
    <Card
      className="card-planned"
      title={slot.planned}
      actions={
        <>
          <span className="card-planned-chip">예정</span>
          {slot.issue !== undefined && (
            <a className="card-planned-issue" href={`${ISSUES_URL}${slot.issue}`} target="_blank" rel="noreferrer">
              #{slot.issue}
            </a>
          )}
        </>
      }
    >
      <p className="card-note">{slot.note}</p>
    </Card>
  );
}

/** Stand-in for one part of a real card whose data the app cannot get yet. */
export function PlannedNote({ what, compact = false }: { what?: string; compact?: boolean }) {
  if (compact) return <span className="card-planned-chip">예정</span>;
  return <p className="card-planned-note">{what === undefined ? '기능 추가 예정' : `${what} · 기능 추가 예정`}</p>;
}
