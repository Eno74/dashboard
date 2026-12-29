import { afterEach, describe, expect, it, vi } from 'vitest';
import { getServerHistory, getServerProcesses, getServerStatus, getServerVm, STATUS_NOT_COLLECTED, STATUS_NOT_OWNER } from './api.ts';
import type { ServerStatus, VmStatus } from './model.ts';

afterEach(() => {
  vi.unstubAllGlobals();
});

/** The shape internal/serverstatus answers. */
const status: ServerStatus = {
  at: 1_796_294_517_000,
  level: 'warn',
  reasons: [{ level: 'warn', metric: 'disk', name: '/', value: 89.7, limit: 85 }, { level: 'problem', metric: 'report', name: 'apps', value: null, limit: null },
    { level: 'problem', metric: 'load', name: '', value: 96.5, limit: 32 }, { level: 'problem', metric: 'orca', name: '', value: null, limit: null },
    { level: 'problem', metric: 'process', name: 'omp (PID 123, alice)', value: 9e9, limit: 8589934592 }],
  thresholds: { cpu: { warn: 85, problem: 95 }, memory: { warn: 85, problem: 95 }, disk: { warn: 85, problem: 95 }, temperature: { warn: 80, problem: 90 } },
  uptimeSeconds: 93784,
  cpu: { percent: 1.5, cores: [0, 3], load: [0.21, 0.18, 0.15] },
  memory: { total: 29158760448, used: 10172796928, percent: 34.9, swapTotal: 8589930496, swapUsed: 2393759744 },
  gpu: { name: 'AMD Radeon 780M', percent: 12.5, celsius: 41.3, memory: { total: 4294967296, used: 72192000, percent: 1.7, borrowed: 14151680 } },
  disks: [{ mount: '/', total: 105089261568, used: 89455063040, percent: 89.7 }],
  network: [{ name: 'eth0', rxRate: 747, txRate: null, rxTotal: 1, txTotal: 2 }],
  temperatures: [{ name: 'k10temp Tctl', celsius: 30.9 }],
  units: [{ name: 'web', up: true, state: 'active (running)', lastRunFailed: false, changedAt: 1_796_094_495_000 },
    { name: 'tunnel', up: null, state: 'unknown', lastRunFailed: false, changedAt: null },
    { name: 'study', up: true, state: 'running (healthy)', lastRunFailed: false, changedAt: 1_796_094_495_000 }],
  reporters: [{ account: 'apps', answered: false }],
  backup: { result: 'failed', startedAt: null, succeededAt: 1_796_094_495_000, failedAt: 1_796_180_895_000, nextAt: null },
  unavailable: ['units', 'processes'],
};

describe('server status API', () => {
  it('reads the status the server answers', async () => {
    const fetchMock = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) => Response.json(status));
    vi.stubGlobal('fetch', fetchMock);
    expect(await getServerStatus()).toEqual(status);
    expect(fetchMock.mock.calls[0]?.[0]).toBe('/api/server-status');
  });

  it.each([
    ['no graphics card', null],
    ['a card of which only the use was read', { name: '', percent: 3, celsius: null, memory: null }],
  ])('reads a status with %s', async (_name, gpu) => {
    vi.stubGlobal('fetch', vi.fn(async () => Response.json({ ...status, gpu })));
    expect((await getServerStatus()).gpu).toEqual(gpu);
  });

  it.each([
    ['a graphics card without memory figures', { ...status, gpu: { ...status.gpu, memory: { total: 1 } } }],
    ['an unknown level', { ...status, level: 'fine' }],
    ['a unit without a state', { ...status, units: [{ name: 'web', up: true }] }],
    ['no reporters', { ...status, reporters: undefined }],
    ['an unknown backup result', { ...status, backup: { ...status.backup, result: 'maybe' } }],
    ['a load of two figures', { ...status, cpu: { ...status.cpu, load: [1, 2] } }],
  ])('refuses %s', async (_name, body) => {
    vi.stubGlobal('fetch', vi.fn(async () => Response.json(body)));
    await expect(getServerStatus()).rejects.toThrow('서버 응답의 형식이 올바르지 않습니다.');
  });

  it.each([[403, STATUS_NOT_OWNER], [503, STATUS_NOT_COLLECTED]])('explains HTTP %d', async (code, message) => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response('secret detail', { status: code })));
    await expect(getServerStatus()).rejects.toThrow(message);
    await expect(getServerHistory()).rejects.toThrow(message);
  });

  it('keeps only the known fields of samples and processes', async () => {
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => Response.json(String(input).endsWith('/history')
      ? [{ at: 1, cpu: 2, memory: null, disk: 4, gpu: 6, gpuMemory: null, extra: 5 }]
      : [{ user: 'root', command: 'systemd', memoryBytes: 1024, cmdline: 'never' }])));
    expect(await getServerHistory()).toEqual([{ at: 1, cpu: 2, memory: null, disk: 4, gpu: 6, gpuMemory: null }]);
    expect(await getServerProcesses()).toEqual([{ user: 'root', command: 'systemd', memoryBytes: 1024 }]);
  });
});

/** The shape GET /api/server-status/vm answers. */
const vm: VmStatus = {
  enabled: true,
  level: 'warn',
  reasons: [{ level: 'warn', metric: 'stale', name: '', value: 20, limit: 15 }],
  thresholds: { cpu: { warn: 85, problem: 95 }, memory: { warn: 85, problem: 95 }, disk: { warn: 85, problem: 95 }, temperature: { warn: 80, problem: 90 } },
  online: false,
  receivedAt: 1_796_294_517_000,
  attemptedAt: 1_796_295_717_000,
  error: 'ssh_failed',
  uptimeSeconds: 3600,
  cpu: { cores: 1, percent: null, load: [0.5, 0.25, 0.1] },
  memory: { total: 6, used: 1, percent: 16.7, swapTotal: 0, swapUsed: 0 },
  disk: { mount: '/', total: 100, used: 12, percent: 12.4 },
  container: { name: 'contest-harness', state: 'exited', up: false, startedAt: null },
};

describe('contest VM API', () => {
  it('reads the VM the server answers, on or off', async () => {
    const off: VmStatus = { ...vm, enabled: false, level: 'ok', reasons: [], online: false, receivedAt: null, attemptedAt: null,
      error: null, uptimeSeconds: null, cpu: null, memory: null, disk: null, container: null };
    for (const body of [vm, off]) {
      vi.stubGlobal('fetch', vi.fn(async () => Response.json(body)));
      expect(await getServerVm()).toEqual(body);
    }
  });

  it.each([
    ['a container without up', { ...vm, container: { name: 'contest-harness', state: 'running' } }],
    ['an unknown reason', { ...vm, reasons: [{ level: 'warn', metric: 'vm', name: '', value: null, limit: null }] }],
    ['no load', { ...vm, cpu: { cores: 1, percent: 3, load: null } }],
    ['no thresholds', { ...vm, thresholds: undefined }],
  ])('refuses %s', async (_name, body) => {
    vi.stubGlobal('fetch', vi.fn(async () => Response.json(body)));
    await expect(getServerVm()).rejects.toThrow('서버 응답의 형식이 올바르지 않습니다.');
  });
});
