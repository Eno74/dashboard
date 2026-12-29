import { describe, expect, it } from 'vitest';
import type { ServerSample } from './model.ts';
import { backupTexts, chartPath, dayTimeText, formatBytes, formatDuration, fullestDisk, reasonText } from './serverStatus.ts';

describe('server status display', () => {
  it.each([[0, '0 B'], [1023, '1023 B'], [1536, '1.5 KB'], [10 * 1024 ** 2, '10 MB'], [29158760448, '27 GB']])('formats %d bytes', (bytes, text) => {
    expect(formatBytes(bytes)).toBe(text);
  });

  it.each([[59, '0분'], [3720, '1시간 2분'], [93784, '1일 2시간']])('formats %d seconds', (seconds, text) => {
    expect(formatDuration(seconds)).toBe(text);
  });

  it('names the fullest disk', () => {
    const disks = [{ mount: '/', total: 1, used: 1, percent: 40 }, { mount: '/boot', total: 1, used: 1, percent: 90 }];
    expect(fullestDisk(disks)?.mount).toBe('/boot');
    expect(fullestDisk([])).toBeNull();
  });

  it('writes each reason with its limit', () => {
    expect(reasonText({ level: 'problem', metric: 'cpu', name: '', value: 97.4, limit: 95 })).toBe('CPU 97% (기준 95%)');
    expect(reasonText({ level: 'warn', metric: 'disk', name: '/', value: 89.7, limit: 85 })).toBe('디스크 / 90% (기준 85%)');
    expect(reasonText({ level: 'warn', metric: 'temperature', name: 'k10temp Tctl', value: 81.2, limit: 80 })).toBe('온도 k10temp Tctl 81℃ (기준 80℃)');
    expect(reasonText({ level: 'problem', metric: 'unit', name: 'web', value: null, limit: null })).toBe('web 꺼짐');
    expect(reasonText({ level: 'warn', metric: 'unit-run', name: 'runner', value: null, limit: null })).toBe('runner 마지막 실행 실패');
    expect(reasonText({ level: 'problem', metric: 'report', name: 'apps', value: null, limit: null })).toBe('apps 계정 상태 보고 없음');
    expect(reasonText({ level: 'warn', metric: 'backup', name: '', value: 37, limit: 36 })).toBe('마지막 백업 성공 37시간 전 (기준 36시간)');
    expect(reasonText({ level: 'problem', metric: 'load', name: '', value: 96.53, limit: 32 })).toBe('부하 96.5 (기준 32, 10분 이상)');
    expect(reasonText({ level: 'problem', metric: 'process', name: 'omp (PID 123, alice)', value: 8.4 * 1024 ** 3, limit: 8 * 1024 ** 3 }))
      .toBe('프로세스 메모리 omp (PID 123, alice) 8.4 GB (기준 8.0 GB)');
    expect(reasonText({ level: 'problem', metric: 'orca', name: '', value: null, limit: null })).toBe('Orca 응답 없음');
    expect(reasonText({ level: 'warn', metric: 'stale', name: '', value: 20, limit: 15 })).toBe('마지막 수신 20분 전 (기준 15분)');
    expect(reasonText({ level: 'problem', metric: 'stale', name: '', value: 72, limit: 60 })).toBe('마지막 수신 1시간 12분 전 (기준 1시간)');
    expect(reasonText({ level: 'problem', metric: 'stale', name: '', value: null, limit: null })).toBe('VM 상태를 받은 적 없음');
  });

  it('names the day of a time', () => {
    const now = new Date(2026, 11, 31, 10, 30).getTime();
    const at = (day: number, hour: number, minute: number) => dayTimeText(new Date(2026, 11, day, hour, minute).getTime(), now);
    expect([at(29, 4, 20), at(30, 23, 59), at(31, 0, 0), at(32, 4, 20), at(33, 4, 20)])
      .toEqual(['12. 29. 04:20', '어제 23:59', '오늘 00:00', '내일 04:20', '1. 2. 04:20']);
  });

  it('describes each backup state', () => {
    const now = new Date(2026, 11, 24, 10, 23).getTime();
    const today = (hour: number, minute: number) => new Date(2026, 11, 24, hour, minute).getTime();
    const none = { result: 'none', startedAt: null, succeededAt: null, failedAt: null, nextAt: null } as const;
    const nextAt = new Date(2026, 11, 25, 4, 20).getTime();
    expect(backupTexts(none, now)).toEqual({ succeeded: '기록 없음', result: '기록 없음', next: '예정 없음' });
    expect(backupTexts({ ...none, result: 'success', succeededAt: today(4, 23), nextAt }, now))
      .toEqual({ succeeded: '오늘 04:23, 6시간 0분 전', result: '성공', next: '내일 04:20' });
    expect(backupTexts({ ...none, result: 'failed', succeededAt: today(4, 23) - 86_400_000, failedAt: today(4, 25), nextAt }, now))
      .toEqual({ succeeded: '어제 04:23, 1일 6시간 전', result: '실패 · 오늘 04:25', next: '내일 04:20' });
    expect(backupTexts({ ...none, result: 'running', startedAt: today(10, 20) }, now))
      .toEqual({ succeeded: '기록 없음', result: '진행 중 · 오늘 10:20 시작', next: '이번 백업이 끝나면 정해짐' });
  });

  it('draws a line that breaks at gaps and missing figures', () => {
    const minute = 60_000;
    const noGpu = { gpu: null, gpuMemory: null };
    const samples: ServerSample[] = [
      { at: -minute, cpu: 10, memory: null, disk: null, ...noGpu }, // before the window
      { at: 0, cpu: 0, memory: null, disk: null, ...noGpu },
      { at: minute, cpu: 50, memory: null, disk: null, ...noGpu },
      { at: 2 * minute, cpu: null, memory: null, disk: null, ...noGpu },
      { at: 3 * minute, cpu: 100, memory: null, disk: null, ...noGpu },
      { at: 10 * minute, cpu: 150, memory: null, disk: null, ...noGpu }, // after a gap; clamped to 100
    ];
    expect(chartPath(samples, 'cpu', 0, 10 * minute, 100, 50)).toBe('M0.0 50.0 L10.0 25.0 M30.0 0.0 M100.0 0.0');
    expect(chartPath(samples, 'memory', 0, 10 * minute, 100, 50)).toBe('');
  });
});
