/** Narrows to a plain object; its fields stay `unknown` and callers check the ones they use. */
export function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}
