// An in-memory localStorage for tests. Tests run in Node, which has no
// localStorage of its own that is safe to rely on.

export function memoryStorage(options: { rejectWrites?: boolean } = {}): Storage {
  const items = new Map<string, string>();
  return {
    get length() {
      return items.size;
    },
    clear: () => items.clear(),
    getItem: (key) => items.get(key) ?? null,
    key: (index) => [...items.keys()][index] ?? null,
    removeItem: (key) => {
      items.delete(key);
    },
    setItem: (key, value) => {
      if (options.rejectWrites) throw new DOMException('quota', 'QuotaExceededError');
      items.set(key, value);
    },
  };
}
