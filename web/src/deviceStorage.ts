// A rejected write must shadow any older persisted value for this page session.
// Only non-sensitive preferences and reading progress use this fallback.
// Connection credentials need explicit read, retry and conflict handling in servers.ts.
const temporary = new Map<string, string>();

export function readDevice(key: string): string | null {
  const pending = temporary.get(key);
  if (pending !== undefined) return pending;
  try {
    return globalThis.localStorage.getItem(key);
  } catch {
    return null;
  }
}

// Snapshot both storage layers before recovery starts deleting confirmed entries.
export function deviceKeys(prefix: string): string[] {
  const keys = new Set([...temporary.keys()].filter((key) => key.startsWith(prefix)));
  try {
    const storage = globalThis.localStorage;
    for (let i = 0; i < storage.length; i++) {
      const key = storage.key(i);
      if (key?.startsWith(prefix)) keys.add(key);
    }
  } catch {
    // Session-only checkpoints remain available when persistent storage is blocked.
  }
  return [...keys];
}

export function discardDevice(key: string) {
  temporary.delete(key);
  try {
    globalThis.localStorage.removeItem(key);
  } catch {
    // A retained checkpoint is safe to replay with its original revision.
  }
}

export function writeDevice(key: string, value: string): void {
  try {
    const storage = globalThis.localStorage;
    storage.setItem(key, value);
    if (storage.getItem(key) === value) {
      temporary.delete(key);
      return;
    }
  } catch {
    // Browsers can reject the storage getter, reads, or writes independently.
  }
  temporary.set(key, value);
}
