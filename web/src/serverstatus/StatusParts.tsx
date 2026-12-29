// Pieces both server status tabs (the server and oracle) draw with: polling, the reasons list and the 24-hour charts.
import { useCallback, useEffect, useState } from 'react';
import { Card, CardState } from '../widgets/Card.tsx';
import { errorMessage } from '../widgets/SaveStatus.tsx';
import type { SampleMetric, ServerSample, StatusLimit, StatusReason, StatusThresholds } from './model.ts';
import { chartPath, GAP_MS, reasonText } from './serverStatus.ts';

const REFRESH_MS = 60_000;
const DAY_MS = 24 * 60 * 60_000;

export interface Polled<T> {
  data: T | null;
  /** When data was fetched. */
  at: number;
  error: string | null;
  /** Fetches again now; true when it worked. */
  reload: () => Promise<boolean>;
}

/** What load answers, on mount and every minute while mounted and enabled; load must be stable. */
export function usePolled<T>(load: () => Promise<T>, enabled = true): Polled<T> {
  const [state, setState] = useState<Omit<Polled<T>, 'reload'>>({ data: null, at: Date.now(), error: null });
  const reload = useCallback(async () => {
    try {
      const data = await load();
      setState({ data, at: Date.now(), error: null });
      return true;
    } catch (err) {
      setState((current) => ({ ...current, error: errorMessage(err) }));
      return false;
    }
  }, [load]);
  useEffect(() => {
    if (!enabled) return undefined;
    void reload();
    const timer = setInterval(() => void reload(), REFRESH_MS);
    return () => clearInterval(timer);
  }, [reload, enabled]);
  return { ...state, reload };
}

export function Reasons({ reasons }: { reasons: StatusReason[] }) {
  return (
    <ul className="server-status-reasons">
      {reasons.map((reason) => (
        <li key={`${reason.metric}:${reason.name}`} data-level={reason.level}>{reasonText(reason)}</li>
      ))}
    </ul>
  );
}

const CHART_W = 720;
const CHART_H = 120;

function Chart({ label, samples, metric, limit, from, to, gapMs }: {
  label: string;
  samples: ServerSample[];
  metric: SampleMetric;
  /** Without one (the graphics card is not judged) no limit line is drawn. */
  limit?: StatusLimit;
  from: number;
  to: number;
  gapMs: number;
}) {
  const latest = samples.findLast((sample) => sample[metric] !== null)?.[metric] ?? null;
  const y = (value: number) => CHART_H - (value / 100) * CHART_H;
  return (
    <figure className="server-status-chart">
      <figcaption>
        <span>{label}</span> <strong>{latest === null ? '—' : `${Math.round(latest)}%`}</strong>
      </figcaption>
      <svg viewBox={`0 0 ${CHART_W} ${CHART_H}`} preserveAspectRatio="none" role="img"
        aria-label={`${label} 지난 24시간, 지금 ${latest === null ? '모름' : `${Math.round(latest)}%`}`}>
        <line className="server-status-chart-grid" x1="0" x2={CHART_W} y1={y(50)} y2={y(50)} />
        {limit !== undefined && (
          <line className="server-status-chart-limit" x1="0" x2={CHART_W} y1={y(limit.warn)} y2={y(limit.warn)} />
        )}
        <path className="server-status-chart-line" d={chartPath(samples, metric, from, to, CHART_W, CHART_H, gapMs)} />
      </svg>
      <div className="server-status-chart-axis" aria-hidden="true">
        <span>24시간 전</span><span>12시간 전</span><span>지금</span>
      </div>
    </figure>
  );
}

/** CPU, memory, disk and, where a sample has them, the graphics card over the last 24 hours. note explains the samples; empty is shown before the first. */
export function HistoryCard({ samples, at, error, thresholds, note, empty, gapMs = GAP_MS }: {
  samples: ServerSample[] | null;
  at: number;
  error: string | null;
  thresholds: StatusThresholds;
  note: string;
  empty: string;
  gapMs?: number;
}) {
  const from = at - DAY_MS;
  return (
    <Card title="지난 24시간" meta={<span className="card-note">{note}</span>}>
      {error !== null && <CardState kind="error">{error}</CardState>}
      {samples === null && error === null && <CardState kind="loading">기록을 불러오는 중입니다.</CardState>}
      {samples !== null && samples.length === 0 && <CardState kind="empty">{empty}</CardState>}
      {samples !== null && samples.length > 0 && (
        <div className="server-status-charts">
          <Chart label="CPU" samples={samples} metric="cpu" limit={thresholds.cpu} from={from} to={at} gapMs={gapMs} />
          <Chart label="메모리" samples={samples} metric="memory" limit={thresholds.memory} from={from} to={at} gapMs={gapMs} />
          <Chart label="디스크" samples={samples} metric="disk" limit={thresholds.disk} from={from} to={at} gapMs={gapMs} />
          {samples.some((sample) => sample.gpu !== null) && (
            <Chart label="그래픽카드" samples={samples} metric="gpu" from={from} to={at} gapMs={gapMs} />
          )}
          {samples.some((sample) => sample.gpuMemory !== null) && (
            <Chart label="그래픽 메모리" samples={samples} metric="gpuMemory" from={from} to={at} gapMs={gapMs} />
          )}
        </div>
      )}
    </Card>
  );
}
