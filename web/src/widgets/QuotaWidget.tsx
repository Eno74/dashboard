import { type MouseEvent, useEffect, useRef } from 'react';
import { createPortal } from 'react-dom';
import { QUOTA_HASH } from '../lib/route.ts';
import type { Observation } from '../quota/model.ts';
import { live, pace, percent } from '../quota/pace.ts';
import { useQuota } from '../quota/useQuota.ts';
import { diveIntoWidget } from '../space/portalTransition.ts';
import type { WidgetProps } from './types.ts';

function Summary({ label, row, now }: { label: string; row?: Observation; now: number }) {
  const value = live(row, now) ? row : null;
  return (
    <div className="quota-widget-row">
      <span>{label}</span>
      <strong>{value ? `${percent(100 - value.usedPercent)} 남음` : row ? '만료' : '미수집'}</strong>
      {value && <span className="quota-widget-track" title={`사용 ${percent(value.usedPercent)}`} aria-hidden="true">
        <span data-level={pace(value, now).level} style={{ width: `${value.usedPercent}%` }} />
      </span>}
    </div>
  );
}

export function QuotaWidget({ headerActionsTarget }: WidgetProps) {
  const { data, now, message } = useQuota();
  const flight = useRef<AbortController | null>(null);
  useEffect(() => () => flight.current?.abort(), []);
  function open(event: MouseEvent<HTMLElement>) {
    const frame = event.currentTarget.closest<HTMLElement>('.widget-frame');
    if (!frame || flight.current) return;
    const controller = new AbortController();
    flight.current = controller;
    void diveIntoWidget(frame, QUOTA_HASH, controller.signal).finally(() => { flight.current = null; });
  }
  const action = <button type="button" className="pill pill-quiet" onClick={open} title="사용 한도 집중 보기 · F 전체 화면">집중 보기</button>;
  return (
    // biome-ignore lint/a11y/noStaticElementInteractions: the header button provides keyboard access
    <div className="quota-widget" onDoubleClick={open}>
      {headerActionsTarget ? createPortal(action, headerActionsTarget) : action}
      {message ? <span role="status">{message}</span> : <>
        <Summary label="Codex Pro Lite · 주간" row={data.codex} now={now} />
        <Summary label="Claude Code · 5시간" row={data.claude5h} now={now} />
        <Summary label="Claude Code · 주간" row={data.claude7d} now={now} />
      </>}
    </div>
  );
}
