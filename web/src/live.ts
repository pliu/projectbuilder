import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { keys } from "./api/queries";
import type { LiveEvent } from "./api/types";

const batch = 150; // ms, so that a burst of events causes one refetch
const reopen = 3000; // ms, after the browser has given up

/** Returns a function that fetches again what is shown. Requests under way may have
 * missed the change, so it lets them finish first. Calls in the meantime add one more
 * round, so that a stream of changes neither piles up nor keeps answers from showing. */
function refetcher(client: QueryClient) {
  const again = new Map<string, boolean>(); // by key, while it is being fetched
  return async (queryKey: readonly string[]) => {
    const id = JSON.stringify(queryKey);
    if (again.has(id)) {
      again.set(id, true);
      return;
    }
    do {
      again.set(id, false);
      const underWay = client.getQueryCache().findAll({ queryKey, fetchStatus: "fetching" });
      await Promise.allSettled(underWay.map((query) => query.promise));
      await client.invalidateQueries({ queryKey });
    } while (again.get(id));
    again.delete(id);
  };
}

/** Refetches what changes on the server. Returns whether the connection is lost. */
export function useLiveUpdates(): boolean {
  const client = useQueryClient();
  const [lost, setLost] = useState(false);

  useEffect(() => {
    let source: EventSource | undefined;
    let retry: number | undefined;
    let flush: number | undefined;
    const changed = new Set<string>();
    const refetch = refetcher(client);

    const connect = () => {
      const opened = new EventSource("/api/events");
      source = opened;
      opened.onopen = () => {
        setLost(false);
        // Whatever was fetched before may have changed in the meantime, and requests
        // under way may never be answered.
        void client.cancelQueries().then(() => refetch([]));
      };
      opened.onmessage = (message: MessageEvent<string>) => {
        changed.add((JSON.parse(message.data) as LiveEvent).project_id);
        flush ??= window.setTimeout(() => {
          flush = undefined;
          void refetch(keys.projects);
          for (const id of changed) void refetch(keys.project(id));
          changed.clear();
        }, batch);
      };
      opened.onerror = () => {
        setLost(true);
        // Usually the browser reconnects by itself.
        if (opened.readyState === EventSource.CLOSED) retry = window.setTimeout(connect, reopen);
      };
    };
    const disconnect = () => {
      source?.close();
      source = undefined;
      window.clearTimeout(retry);
    };
    // Browsers allow only about six connections to a server, for all tabs together. Hidden
    // ones do without, and everything is refetched when they are shown again.
    const follow = () => {
      if (document.hidden) disconnect();
      else if (!source) connect();
    };
    follow();
    document.addEventListener("visibilitychange", follow);
    return () => {
      document.removeEventListener("visibilitychange", follow);
      disconnect();
      window.clearTimeout(flush);
    };
  }, [client]);

  return lost;
}
