import type { ReactNode } from "react";

/** A message about something that went wrong, announced when it appears. */
export function ErrorNotice({ children }: { children: ReactNode }) {
  return (
    <div className="notice notice-error" role="alert">
      {children}
    </div>
  );
}

/** What a page shows until its data has arrived. */
export function Loading({ error }: { error: Error | null }) {
  return error ? <ErrorNotice>{error.message}</ErrorNotice> : <p className="quiet">Loading…</p>;
}
