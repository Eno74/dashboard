// Display helpers the server status widget and page share.
import type { SampleMetric, ServerDisk, ServerSample, StatusLevel, StatusLimit, StatusReason } from './model.ts';

export const LEVEL_NAMES: Readonly<Record<StatusLevel, string>> = { ok: '정상', warn: '주의', problem: '문제' };

/** Which side of its limits a figure is on, as the server judges it. */
export function limitLevel(value: number, limit: StatusLimit): StatusLevel {
  if (value >= limit.problem) return 'problem';
  return value >= limit.warn ? 'warn' : 'ok';
}

const UNITS = ['B', 'KB', 'MB', 'GB', 'TB'] as const;

/** 1536 → '1.5 KB' (powers of 1024, one decimal below 10, none above). */
export function formatBytes(bytes: number): string {
  let value = bytes;
  let unit = 0;
  while (value >= 1024 && unit < UNITS.length - 1) {
    value /= 1024;
    unit += 1;
  }
  const digits = unit === 0 || value >= 10 ? 0 : 1;
  return `${value.toFixed(digits)} ${UNITS[unit]}`;
}

export function formatRate(bytesPerSecond: number): string {
  return `${formatBytes(bytesPerSecond)}/s`;
}

/** 93784 → '1일 2시간', 3720 → '1시간 2분', 59 → '0분'. */
export function formatDuration(seconds: number): string {
  const minutes = Math.floor(seconds / 60);
  const days = Math.floor(minutes / 1440);
  const hours = Math.floor((minutes % 1440) / 60);
  if (days > 0) return `${days}일 ${hours}시간`;
  if (hours > 0) return `${hours}시간 ${minutes % 60}분`;
  return `${minutes}분`;
}

export function formatPercent(value: number): string {
  return `${Math.round(value)}%`;
}

/** The disk the widget names: the fullest one. */
export function fullestDisk(disks: readonly ServerDisk[]): ServerDisk | null {
  let fullest: ServerDisk | null = null;
  for (const disk of disks) if (fullest === null || disk.percent > fullest.percent) fullest = disk;
  return fullest;
}

/** One line per reason: 'CPU 97% (기준 95%)', 'stocks 꺼짐'. */
export function reasonText(reason: StatusReason): string {
  const over = reason.value === null || reason.limit === null ? '' : ` (기준 ${reason.metric === 'temperature'
    ? `${reason.limit}℃` : formatPercent(reason.limit)})`;
  const value = reason.value ?? 0;
  switch (reason.metric) {
    case 'cpu': return `CPU ${formatPercent(value)}${over}`;
    case 'memory': return `메모리 ${formatPercent(value)}${over}`;
    case 'disk': return `디스크 ${reason.name} ${formatPercent(value)}${over}`;
    case 'temperature': return `온도 ${reason.name} ${value.toFixed(0)}℃${over}`;
    case 'unit': return `${reason.name} 꺼짐`;
    case 'unit-run': return `${reason.name} 마지막 실행 실패`;
    case 'unit-unknown': return `${reason.name} 상태 확인 불가`;
    case 'report': return `${reason.name} 계정 상태 보고 없음`;
    case 'stale': return reason.value === null || reason.limit === null ? 'VM 상태를 받은 적 없음'
      : `마지막 수신 ${minutesText(reason.value)} 전 (기준 ${minutesText(reason.limit)})`;
  }
}

/** 15 → '15분', 60 → '1시간', 72 → '1시간 12분'. */
function minutesText(minutes: number): string {
  if (minutes < 60) return `${minutes}분`;
  return minutes % 60 === 0 && minutes < 1440 ? `${minutes / 60}시간` : formatDuration(minutes * 60);
}

/** How long ago at was: '방금', '7분 전', '2시간 5분 전'. */
export function agoText(at: number, now: number): string {
  const seconds = Math.max(now - at, 0) / 1000;
  return seconds < 60 ? '방금' : `${formatDuration(seconds)} 전`;
}

/** Samples further apart than this break the line (the server was down); the VM's come every 5 minutes. */
export const GAP_MS = 3 * 60_000;
export const VM_GAP_MS = 12 * 60_000;

/**
 * SVG path of one figure (0–100) over [from, to] in a width × height box, 100 at the top. A gap
 * longer than gapMs in the samples or a null figure breaks the line; samples outside the window are left out.
 */
export function chartPath(
  samples: readonly ServerSample[],
  key: SampleMetric,
  from: number,
  to: number,
  width: number,
  height: number,
  gapMs = GAP_MS,
): string {
  const parts: string[] = [];
  let lastAt: number | null = null;
  for (const sample of samples) {
    const value = sample[key];
    if (sample.at < from || sample.at > to || value === null) {
      lastAt = null;
      continue;
    }
    const x = ((sample.at - from) / (to - from)) * width;
    const y = height - (Math.min(Math.max(value, 0), 100) / 100) * height;
    const command = lastAt === null || sample.at - lastAt > gapMs ? 'M' : 'L';
    parts.push(`${command}${x.toFixed(1)} ${y.toFixed(1)}`);
    lastAt = sample.at;
  }
  return parts.join(' ');
}
