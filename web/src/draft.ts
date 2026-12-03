import { useCallback, useEffect, useRef, useState } from "react";

function read<T>(key: string): T | undefined {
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

/** State that survives a reload until it is cleared. Use a new key for new content. */
export function useDraft<T>(key: string, initial: T): [T, (value: T) => void, () => void] {
  const [state, setState] = useState<{ key: string; value: T | undefined }>(() => ({ key, value: read<T>(key) }));
  let value = state.value;
  if (state.key !== key) {
    value = read<T>(key);
    setState({ key, value });
  }
  const latest = useRef(value);
  useEffect(() => {
    latest.current = value;
  });
  const set = useCallback(
    (next: T) => {
      write(key, next);
      setState({ key, value: next });
    },
    [key],
  );
  const clear = useCallback(() => {
    // Another tab may have a newer draft.
    if (JSON.stringify(read(key)) === JSON.stringify(latest.current)) write(key, undefined);
    setState({ key, value: undefined });
  }, [key]);
  return [value ?? initial, set, clear];
}
