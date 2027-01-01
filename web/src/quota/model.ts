export const windows = { codex: 10080, claude5h: 300, claude7d: 10080 } as const;
export type WindowKey = keyof typeof windows;
export type Reading = { observedAt: number; resetsAt: number; usedPercent: number; windowMinutes: number };
export type Observation = Reading | { observedAt: number };
export type Snapshot = Partial<Record<WindowKey, Observation>>;
