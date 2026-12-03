import { afterEach, describe, expect, it, vi } from 'vitest';
import { getServerHistory, getServerProcesses, getServerStatus, STATUS_NOT_COLLECTED, STATUS_NOT_OWNER } from './api.ts';
import type { ServerStatus } from './model.ts';

afterEach(() => {
  vi.unstubAllGlobals();
});

/** The shape internal/serverstatus answers. */
const status: ServerStatus = {
  at: 1_796_294_517_000,
  level: 'warn',
  reasons: [{ level: 'warn', metric: 'disk', name: '/', value: 89.7, limit: 85 }, { level: 'problem', metric: 'report', name: 'apps', value: null, limit: null }],
  thresholds: { cpu: { warn: 85, problem: 95 }, memory: { warn: 85, problem: 95 }, disk: { warn: 85, problem: 95 }, temperature: { warn: 80, problem: 90 } },
  uptimeSeconds: 93784,
  cpu: { percent: 1.5, cores: [0, 3], load: [0.21, 0.18, 0.15] },
  memory: { total: 29158760448, used: 10172796928, percent: 34.9, swapTotal: 8589930496, swapUsed: 2393759744 },
  disks: [{ mount: '/', total: 105089261568, used: 89455063040, percent: 89.7 }],
  network: [{ name: 'eth0', rxRate: 747, txRate: null, rxTotal: 1, txTotal: 2 }],
  temperatures: [{ name: 'k10temp Tctl', celsius: 30.9 }],
  units: [{ name: 'web', up: true, state: 'active (running)', lastRunFailed: false, changedAt: 1_796_094_495_000 },
    { name: 'tunnel', up: null, state: 'unknown', lastRunFailed: false, changedAt: null },
    { name: 'study', up: true, state: 'running (healthy)', lastRunFailed: false, changedAt: 1_796_094_495_000 }],
  reporters: [{ account: 'apps', answered: false }],
  unavailable: ['units'],
};

describe('server status API', () => {
  it('reads the status the server answers', async () => {
    const fetchMock = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) => Response.json(status));
    vi.stubGlobal('fetch', fetchMock);
    expect(await getServerStatus()).toEqual(status);
    expect(fetchMock.mock.calls[0]?.[0]).toBe('/api/server-status');
  });

  it.each([
    ['an unknown level', { ...status, level: 'fine' }],
    ['a unit without a state', { ...status, units: [{ name: 'web', up: true }] }],
    ['no reporters', { ...status, reporters: undefined }],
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
      ? [{ at: 1, cpu: 2, memory: null, disk: 4, extra: 5 }]
      : [{ user: 'root', command: 'systemd', memoryBytes: 1024, cmdline: 'never' }])));
    expect(await getServerHistory()).toEqual([{ at: 1, cpu: 2, memory: null, disk: 4 }]);
    expect(await getServerProcesses()).toEqual([{ user: 'root', command: 'systemd', memoryBytes: 1024 }]);
  });
});
