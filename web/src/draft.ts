import { useCallback, useEffect, useState } from "react";

// Drafts that could not be stored last as long as the page.
const unstored = new Map<string, unknown>();

/** Returns a draft as it is now, which another tab may have changed. */
export function readDraft<T>(key: string): T | undefined {
  if (unstored.has(key)) return unstored.get(key) as T;
  try {
    const text = localStorage.getItem(key);
    return text === null ? undefined : (JSON.parse(text) as T);
  } catch {
    return undefined;
  }
}

function write(key: string, value: unknown) {
  try {
    if (value === undefined) localStorage.removeItem(key);
    else localStorage.setItem(key, JSON.stringify(value));
    unstored.delete(key);
  } catch {
    if (value === undefined) unstored.delete(key);
    else unstored.set(key, value);
  }
}

const cleared = new EventTarget();
const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);

/** Removes a draft that can't be sent anymore. */
export const dropDraft = (key: string) => write(key, undefined);

/** State that survives a reload until it is cleared. Use a new key for new content. Clear
 * a draft with the function from when it was sent. */
export function useDraft<T>(key: string, initial: T): [T, (value: T) => void, () => void, () => void] {
  const [state, setState] = useState<{ key: string; value: T | undefined }>(() => ({ key, value: readDraft<T>(key) }));
  let value = state.value;
  if (state.key !== key) {
    value = readDraft<T>(key);
    setState({ key, value });
  }
  const set = useCallback(
    (next: T) => {
      write(key, next);
      setState({ key, value: next });
    },
    [key],
  );
  const clear = () => {
    // Another tab may have a newer draft.
    if (same(readDraft(key), value)) dropDraft(key);
    cleared.dispatchEvent(new CustomEvent(key, { detail: value }));
  };
  // The component that sent the draft may have been replaced by another since.
  useEffect(() => {
    const forget = (event: Event) => {
      const sent = (event as CustomEvent<unknown>).detail;
      setState((now) => (now.key === key && same(now.value, sent) ? { key, value: undefined } : now));
    };
    cleared.addEventListener(key, forget);
    return () => cleared.removeEventListener(key, forget);
  }, [key]);
  const reload = useCallback(() => setState({ key, value: readDraft<T>(key) }), [key]);
  return [value ?? initial, set, clear, reload];
}

/** A draft that several tabs can edit. Each change applies to the latest version. */
export function useSharedDraft<T>(key: string, initial: T): [T, (change: (now: T) => T) => void, () => void] {
  const [value, setValue, clear, reload] = useDraft(key, initial);
  useEffect(() => {
    const changed = (event: StorageEvent) => {
      if (event.key === key || event.key === null) reload(); // by another tab, or all were cleared
    };
    window.addEventListener("storage", changed);
    return () => window.removeEventListener("storage", changed);
  }, [key, reload]);
  return [value, (change) => setValue(change(readDraft<T>(key) ?? value)), clear];
}
