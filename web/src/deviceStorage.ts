// A rejected write must shadow any older persisted value for this page session.
// Do not retain a second copy of credentials once persistence works again.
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
