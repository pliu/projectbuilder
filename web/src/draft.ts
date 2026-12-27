import { useCallback, useEffect, useState } from "react";

/** Returns a draft as it is now, which another tab may have changed. */
export function readDraft<T>(key: string): T | undefined {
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
  } catch {
    // Without storage, the draft lasts as long as the page.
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

const none: Record<string, string> = {};

/** A draft of separate texts. Tabs can fill in different ones at the same time. */
export function useTextDrafts(key: string): [Record<string, string>, (id: string, text: string) => void, () => void] {
  const [texts, setTexts, clear, reload] = useDraft(key, none);
  useEffect(() => {
    const changed = (event: StorageEvent) => {
      if (event.key === key) reload(); // by another tab
    };
    window.addEventListener("storage", changed);
    return () => window.removeEventListener("storage", changed);
  }, [key, reload]);
  const set = (id: string, text: string) => setTexts({ ...(readDraft<Record<string, string>>(key) ?? texts), [id]: text });
  return [texts, set, clear];
}
