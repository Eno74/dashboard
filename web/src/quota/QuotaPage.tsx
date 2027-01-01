import { useEffect, useRef, useState } from 'react';
import { DivePage } from '../layout/DivePage.tsx';
import { DASHBOARD_HASH } from '../lib/route.ts';
import { Card } from '../widgets/Card.tsx';
import type { Observation } from './model.ts';
import { duration, live, pace, percent } from './pace.ts';
import { useQuota } from './useQuota.ts';

const clock = new Intl.DateTimeFormat('ko-KR', { hourCycle: 'h23', hour: '2-digit', minute: '2-digit', second: '2-digit' });

function Observed({ at }: { at: number }) {
  const stamp = new Date(at).toISOString();
  return <time dateTime={stamp} title={stamp}>관측 {clock.format(at)}</time>;
}

function Meter({ label, row, now }: { label: string; row?: Observation; now: number }) {
  if (!live(row, now)) {
    return <div className="quota-meter quota-empty">
      <strong>{label}</strong>
      {row ? <><span>만료 · 다음 관측 대기</span><Observed at={row.observedAt} /></> : <span>미수집</span>}
    </div>;
  }
  const { usedPercent: used, resetsAt } = row;
  const { level, projected, elapsed, eta, behind } = pace(row, now);
  const reset = new Date(resetsAt).toISOString();
  const note = used === 100 ? '소진' : eta !== null ? `약 ${duration(eta)} 후 소진` : behind ? '여유' : '';
  return (
    <section className="quota-meter" aria-label={label} data-level={level}>
      <div className="quota-line">
        <strong>{label}</strong>
        <time dateTime={reset} title={reset}>{duration(resetsAt - now)} 후 초기화</time>
        {note && <span className="quota-note">{note}</span>}
        <span className="quota-left"><b>{percent(100 - used)}</b> 남음</span>
      </div>
      <div className="quota-track" title={`시간 경과 ${percent(elapsed)}`}>
        {projected !== null && <span className="quota-forecast" style={{ width: `${projected}%` }} />}
        <span className="quota-used" style={{ width: `${used}%` }} />
        <span className="quota-elapsed" style={{ left: `${elapsed}%` }} />
        <span className="sr-only">시간 경과 {percent(elapsed)}</span>
      </div>
      <div className="quota-line quota-details">
        <span className="quota-actual-label">사용 {percent(used)}</span>
        {projected !== null && <span className="quota-forecast-label">초기화 전 예상 {percent(projected)} · 시작부터 평균</span>}
        <Observed at={row.observedAt} />
      </div>
    </section>
  );
}

export function QuotaPage() {
  const { data, now, message } = useQuota();
  const screen = useRef<HTMLDivElement>(null);
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    const node = screen.current;
    if (!node) return;
    async function toggle(event: KeyboardEvent) {
      if (!node || event.repeat || event.defaultPrevented || event.isComposing || event.ctrlKey || event.altKey || event.metaKey ||
        document.querySelector('dialog[open]') || (event.target instanceof Element && event.target.closest('input, textarea, select, [contenteditable]'))) return;
      const active = document.fullscreenElement === node;
      if (event.key.toLowerCase() !== 'f' && !(active && event.key === 'Escape')) return;
      event.preventDefault();
      try {
        if (active) await document.exitFullscreen();
        else await node.requestFullscreen();
        setFailed(false);
      } catch {
        setFailed(true);
      }
    }
    window.addEventListener('keydown', toggle);
    return () => window.removeEventListener('keydown', toggle);
  }, []);

  return (
    <DivePage className="quota-page" bar={null}>
      <div className="quota-screen" ref={screen}>
        <h1 className="sr-only">사용 한도 · F 전체 화면, Esc 전체 화면 종료</h1>
        <a href={DASHBOARD_HASH} className="quota-back">대시보드로 돌아가기</a>
        {failed && <p role="alert">전체 화면을 열 수 없습니다. 브라우저의 전체 화면 기능을 사용하세요.</p>}
        {message ? <Card><p role="status">{message}</p></Card> : <>
          <Card title="Codex Pro Lite" titleClassName="quota-title" className="quota-provider">
            <Meter label="주간" row={data.codex} now={now} />
          </Card>
          <Card title="Claude Code" titleClassName="quota-title" className="quota-provider">
            <Meter label="5시간" row={data.claude5h} now={now} />
            <Meter label="주간" row={data.claude7d} now={now} />
          </Card>
        </>}
      </div>
    </DivePage>
  );
}
