import type { Run, Usage } from "./api/types";

export function formatDuration(ms: number): string {
  const seconds = Math.round(ms / 1000);
  const [h, m, s] = [Math.floor(seconds / 3600), Math.floor(seconds / 60) % 60, seconds % 60];
  if (h > 0) return `${h}h ${m}m`;
  return m > 0 ? `${m}m ${s}s` : `${s}s`;
}

export function formatDollars(amount: number): string {
  if (amount > 0 && amount < 0.005) return "<$0.01";
  return new Intl.NumberFormat("en-US", { style: "currency", currency: "USD" }).format(amount);
}

export function count(n: number, noun: string): string {
  return `${n} ${noun}${n === 1 ? "" : "s"}`;
}

/** A sum that leaves out some turns is a lower bound, or unknown if it has none. */
function total(sum: string, usage: Usage, unknown: number): string {
  if (unknown === 0) return sum;
  if (unknown === usage.turns) return "unknown";
  return `at least ${sum} (${count(unknown, "turn")} unknown)`;
}

export function totalTime(usage: Usage): string {
  return total(formatDuration(usage.duration_ms), usage, usage.unknown_duration);
}

export function totalCost(usage: Usage): string {
  const text = total(formatDollars(usage.cost_usd), usage, usage.unknown_cost);
  return usage.simulated && text !== "unknown" ? `${text}, simulated` : text;
}

const costLabels: Partial<Record<Run["cost_source"], string>> = { calculated: " (estimated)", simulated: " (simulated)" };

export function runCost(run: Run): string {
  return run.cost_usd === null ? "unknown" : formatDollars(run.cost_usd) + (costLabels[run.cost_source] ?? "");
}

/** The time of day, with the date unless it is today. */
export function formatTime(time: string, now = new Date(), locale?: string): string {
  const t = new Date(time);
  const clock = t.toLocaleTimeString(locale, { hour: "2-digit", minute: "2-digit" });
  if (t.toDateString() === now.toDateString()) return clock;
  const sameYear = t.getFullYear() === now.getFullYear();
  const date = t.toLocaleDateString(locale, { day: "numeric", month: "short", ...(!sameYear && { year: "numeric" }) });
  return `${date}, ${clock}`;
}
