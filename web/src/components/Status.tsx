import type { Status } from "../status";

export function StatusLabel({ status }: { status: Status }) {
  return <span className={`status status-${status.kind}`}>{status.text}</span>;
}
