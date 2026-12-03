import { useEffect, useState } from "react";
import { formatDuration } from "../format";

/** The time since a moment, counting up. */
export function Elapsed({ since }: { since: string }) {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, []);
  return <span className="elapsed">{formatDuration(Math.max(0, now - Date.parse(since)))}</span>;
}
