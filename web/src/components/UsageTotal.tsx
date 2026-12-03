import type { Usage } from "../api/types";
import { totalCost, totalTime } from "../format";

/** The time and cost of some turns, in the same words everywhere. */
export function UsageTotal({ usage }: { usage: Usage }) {
  if (usage.turns === 0) return <span className="quiet">No agent time yet</span>;
  return (
    <span className="usage">
      <span>{totalTime(usage)}</span> <span>{totalCost(usage)}</span>
    </span>
  );
}
