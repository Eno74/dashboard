// The machine the dashboard server runs on (internal/serverstatus). Sizes are bytes, rates bytes per
// second, shares percent (0–100), times Unix milliseconds.

/** Overall verdict: ok (정상), warn (주의), problem (문제). */
export type StatusLevel = 'ok' | 'warn' | 'problem';

/**
 * What a reason is about: a figure over its limit, a watched service down (`unit`), a watched
 * timer whose last run failed (`unit-run`), a service that could not be read (`unit-unknown`),
 * an account's status reporter that did not answer (`report`, `name` is the account), a last
 * successful backup that is too old (`backup`, value and limit in hours), a 1 minute load average
 * that stayed too high for 10 minutes (`load`), one process that holds too much memory (`process`,
 * `name` is "command (PID 1, account)", value and limit in bytes), Orca not answering (`orca`) or, for
 * the contest VM only, no reading lately (`stale`, value and limit in minutes, null when none came).
 */
export type ReasonMetric = 'cpu' | 'memory' | 'disk' | 'temperature' | 'unit' | 'unit-run' | 'unit-unknown' | 'report' | 'backup' | 'load' | 'process' | 'orca' | 'stale';

/** One cause of a verdict worse than ok. `name` is the mount, sensor, service, account or process ('' for the rest). */
export interface StatusReason {
  level: Exclude<StatusLevel, 'ok'>;
  metric: ReasonMetric;
  name: string;
  /** The figure and the limit it reached (percent, or °C for temperatures); null for services and Orca. */
  value: number | null;
  limit: number | null;
}

/** At or above `warn` is warn, at or above `problem` is problem. */
export interface StatusLimit {
  warn: number;
  problem: number;
}

export interface StatusThresholds {
  cpu: StatusLimit;
  memory: StatusLimit;
  disk: StatusLimit;
  temperature: StatusLimit;
}

export interface ServerCpu {
  /** All cores over the last minute; null just after the server started. */
  percent: number | null;
  cores: number[];
  /** 1, 5 and 15 minute load average; null when unreadable. */
  load: [number, number, number] | null;
}

export interface ServerMemory {
  total: number;
  /** Memory programs hold (total − available). */
  used: number;
  percent: number;
  swapTotal: number;
  swapUsed: number;
}

/** The graphics card. A figure that could not be read is null. */
export interface ServerGpu {
  /** The model, '' when unknown. */
  name: string;
  /** Average use over the last minute; null just after the server started. */
  percent: number | null;
  celsius: number | null;
  /** Dedicated memory. `borrowed` is the system memory used on top, already part of `ServerMemory.used`. */
  memory: { total: number; used: number; percent: number; borrowed: number | null } | null;
}

export interface ServerDisk {
  mount: string;
  total: number;
  used: number;
  percent: number;
}

export interface ServerInterface {
  name: string;
  /** Null on the first reading after the server started. */
  rxRate: number | null;
  txRate: number | null;
  rxTotal: number;
  txTotal: number;
}

export interface ServerSensor {
  name: string;
  celsius: number;
}

/** A watched service (DASHBOARD_STATUS_UNITS). */
export interface ServerUnit {
  name: string;
  /** Null when it could not be read this time. */
  up: boolean | null;
  /**
   * systemd's "active (running)", Podman's "running (healthy)" / "exited", "not-found", or
   * "running" / "not running" for a process check.
   */
  state: string;
  lastRunFailed: boolean;
  /** When it last went up or down; null before the first sighting was stored. */
  changedAt: number | null;
}

/** Another account whose watched services come from its status reporter (deploy/status-report). */
export interface ServerReporter {
  account: string;
  /** False when it did not answer this reading: its services are unknown. */
  answered: boolean;
}

/** How the latest backup run stands; `none` when no run is known. */
export type BackupResult = 'success' | 'failed' | 'running' | 'none';

/** The machine's own nightly backup. Times are null when unknown. */
export interface ServerBackup {
  result: BackupResult;
  /** Start of the run going on now. */
  startedAt: number | null;
  /** Ends of the last successful and the last failed run; both outlive a reboot. */
  succeededAt: number | null;
  failedAt: number | null;
  /** The timer's next run; null while a backup runs. */
  nextAt: number | null;
}

/** Sections the server could not read. */
export type StatusSection = 'uptime' | 'cpu' | 'load' | 'memory' | 'disks' | 'network' | 'temperatures' | 'units' | 'backup' | 'processes';

/** GET /api/server-status (status owner only): the latest reading, taken once a minute. */
export interface ServerStatus {
  at: number;
  level: StatusLevel;
  reasons: StatusReason[];
  thresholds: StatusThresholds;
  uptimeSeconds: number | null;
  cpu: ServerCpu;
  memory: ServerMemory | null;
  /** Null without a graphics card, or when nothing of it could be read. */
  gpu: ServerGpu | null;
  disks: ServerDisk[];
  network: ServerInterface[];
  temperatures: ServerSensor[];
  units: ServerUnit[];
  reporters: ServerReporter[];
  /** Null on a machine without the backup. */
  backup: ServerBackup | null;
  unavailable: StatusSection[];
}

/** One minute of GET /api/server-status/history (the last 24 hours); `disk` is the fullest disk. */
export interface ServerSample {
  at: number;
  cpu: number | null;
  memory: number | null;
  disk: number | null;
  /** The graphics card's use and dedicated memory; always null on a machine without one. */
  gpu: number | null;
  gpuMemory: number | null;
}

export type SampleMetric = Exclude<keyof ServerSample, 'at'>;

/** One of GET /api/server-status/processes: the biggest by resident memory. Never the command line. */
export interface ServerProcess {
  user: string;
  command: string;
  memoryBytes: number;
}

export interface VmCpu {
  cores: number;
  /** Use between the last two readings (about 5 minutes); null without two. */
  percent: number | null;
  /** 1, 5 and 15 minute load average. */
  load: [number, number, number];
}

/** The harness container on the VM; `state` as the services table writes it ('running (healthy)', 'exited', 'not-found'). */
export interface VmContainer {
  name: string;
  state: string;
  up: boolean;
  startedAt: number | null;
}

/**
 * GET /api/server-status/vm (status owner only): the contest VM as the harness export (every 5
 * minutes) last reported it, with a verdict of its own. With `enabled` false (the harness pull is
 * off) the rest is empty. `online`: the latest reading is at most 15 minutes old. `error`: the
 * latest pull's failure code. A figure is null when the VM could not read it.
 */
export interface VmStatus {
  enabled: boolean;
  level: StatusLevel;
  reasons: StatusReason[];
  /** the server's thresholds, which the VM is held to too. */
  thresholds: StatusThresholds;
  online: boolean;
  receivedAt: number | null;
  attemptedAt: number | null;
  error: string | null;
  uptimeSeconds: number | null;
  cpu: VmCpu | null;
  memory: ServerMemory | null;
  disk: ServerDisk | null;
  container: VmContainer | null;
}
