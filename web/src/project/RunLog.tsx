import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { ApiError, getLog } from "../api/client";
import { ErrorNotice } from "../components/Notice";

const interval = 1000; // ms between looks at a running log, and after a failure

const isFinal = (e: Error) => e instanceof ApiError && e.status >= 400 && e.status < 500;

/** A turn's log. While it runs, the newest lines stay in view unless the user has scrolled up. */
export function RunLog({ runId, running }: { runId: string; running: boolean }) {
  const [log, setLog] = useState({ text: "", offset: 0 });
  const [error, setError] = useState<Error>();
  const [read, setRead] = useState(false); // the end has been reached once
  const area = useRef<HTMLPreElement>(null);
  const follow = useRef(true);
  const { offset } = log;

  // Each part asks for the next one. At the end, it waits while the turn runs.
  useEffect(() => {
    const left = new AbortController();
    let timer: number | undefined;
    const load = () =>
      getLog(runId, offset, left.signal).then(
        ({ text, next }) => {
          if (left.signal.aborted) return;
          setError(undefined);
          if (next > offset) return setLog((old) => ({ text: old.text + text, offset: next }));
          setRead(true);
          if (running) timer = window.setTimeout(load, interval);
        },
        (e: Error) => {
          if (left.signal.aborted) return;
          setError(e);
          if (running || !isFinal(e)) timer = window.setTimeout(load, interval);
        },
      );
    void load();
    return () => {
      left.abort();
      window.clearTimeout(timer);
    };
  }, [runId, offset, running]);

  useLayoutEffect(() => {
    if (follow.current && area.current) area.current.scrollTop = area.current.scrollHeight;
  }, [log.text]);

  return (
    <>
      {error && <ErrorNotice>{error.message}</ErrorNotice>}
      {log.text === "" ? (
        read && <p className="quiet">{running ? "Nothing yet" : "The log is empty."}</p>
      ) : (
        <pre
          className="log"
          ref={area}
          tabIndex={0}
          aria-label="Log"
          onScroll={({ currentTarget: e }) => {
            follow.current = e.scrollHeight - e.scrollTop - e.clientHeight < 20;
          }}
        >
          {log.text}
        </pre>
      )}
    </>
  );
}
