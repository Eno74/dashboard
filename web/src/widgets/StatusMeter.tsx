import { formatPercent, LEVEL_NAMES, limitLevel } from '../serverstatus/serverStatus.ts';
import type { StatusLevel, StatusLimit } from '../serverstatus/model.ts';

/** The verdict as a coloured pill: 정상, 주의, 문제. */
export function StatusLevelBadge({ level }: { level: StatusLevel }) {
  return <span className="status-level" data-level={level}>{LEVEL_NAMES[level]}</span>;
}

interface MeterProps {
  label: string;
  /** Percent; null shows a dash (not read yet, or unreadable). */
  value: number | null;
  /** The server's thresholds for this figure; without them the bar keeps the ok colour (swap, graphics card). */
  limit?: StatusLimit;
  /** Small text after the figure ('9.5 / 27 GB'). */
  detail?: string;
}

/** One percentage as a labelled bar, coloured by the server's thresholds. */
export function StatusMeter({ label, value, limit, detail }: MeterProps) {
  const level = value === null || limit === undefined ? 'ok' : limitLevel(value, limit);
  return (
    <div className="status-meter" data-level={level}>
      <span className="status-meter-label">{label}</span>
      <span className="status-meter-bar" aria-hidden="true">
        <span style={{ width: `${Math.min(Math.max(value ?? 0, 0), 100)}%` }} />
      </span>
      <span className="status-meter-value">{value === null ? '—' : formatPercent(value)}</span>
      {detail !== undefined && <span className="status-meter-detail">{detail}</span>}
    </div>
  );
}
