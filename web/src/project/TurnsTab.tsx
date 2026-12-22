import { useEffect, useRef, useState } from "react";
import { Link, useParams } from "react-router";
import { turnAction, turnContext } from "../activity";
import { useRun, useRuns } from "../api/queries";
import type { Project, Run, Usage } from "../api/types";
import { Elapsed } from "../components/Elapsed";
import { Loading } from "../components/Notice";
import { count, formatTime, runCost, runTime, totalCost, totalTime } from "../format";
import { isHeld } from "../status";
import { turnsPath } from "../routes";
import { RunLog } from "./RunLog";

export function TurnsTab({ project: p }: { project: Project }) {
  const { run: opened } = useParams();
  const { data: runs, error } = useRuns(p.id);
  const [agent, setAgent] = useState("");
  const [status, setStatus] = useState("");
  if (!runs) return <Loading error={error} />;
  if (runs.length === 0) return <p>Every turn of an agent appears here, with its time and cost.</p>;
  const agents = [...new Set(runs.map(r => r.agent))].sort();
  const shown = runs.filter(r => (!agent || r.agent === agent) && (!status || r.status === status));
  return (
    <section className="turn-list">
      <div className="turn-tools">
        <h2>{count(shown.length, "turn")}</h2>
        <select aria-label="Filter by agent" value={agent} onChange={e => setAgent(e.target.value)}>
          <option value="">All agents</option>
          {agents.map(a => <option key={a}>{a}</option>)}
        </select>
        <select aria-label="Filter by result" value={status} onChange={e => setStatus(e.target.value)}>
          <option value="">All results</option>
          {Object.entries(results).map(([key, text]) => <option key={key} value={key}>{key === "queued" ? "Queued" : text}</option>)}
        </select>
      </div>
      <details className="usage-details">
        <summary>Usage breakdown</summary>
        <Totals project={p} />
      </details>
      {shown.length === 0 ? (
        <p role="status">No matching turns. <button type="button" className="link" onClick={() => { setAgent(""); setStatus(""); }}>Clear filters</button></p>
      ) : (
        <div className="table">
          <table className="turns" aria-label="Agent turns">
            <thead>
              <tr>
                <th>Turn</th>
                <th>Agent and model</th>
                <th>Result</th>
                <th>Started</th>
                <th>Time</th>
                <th>Cost</th>
              </tr>
            </thead>
            <tbody>
              {shown.map((r) => (
                <Row key={r.id} projectId={p.id} run={r} open={r.id === opened} />
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}

const roles: Record<string, string> = {
  manager: "Product manager",
  critic: "Product critic",
  evaluator: "Evaluator",
  planner: "Planner",
  implementer: "Implementer",
  reviewer: "Reviewer",
  cleanup_reviewer: "Cleanup reviewer",
};

function Totals({ project: p }: { project: Project }) {
  const rows: [string, Usage][] = [
    ["Project", p.usage],
    ...Object.entries(roles).flatMap(([role, name]): [string, Usage][] => {
      const u = p.usage_by_role[role];
      return u ? [[name, u]] : [];
    }),
    ...Object.entries(p.usage_by_agent)
      .sort(([a], [b]) => a.localeCompare(b))
      .map(([agent, u]): [string, Usage] => [`Agent: ${agent}`, u]),
  ];
  return (
    <div className="table">
      <table className="totals" aria-label="Totals">
        <thead>
          <tr>
            <th>Total</th>
            <th>Turns</th>
            <th>Time</th>
            <th>Cost</th>
          </tr>
        </thead>
        <tbody>
          {rows.map(([name, u], i) => (
            <tr key={i}>
              <th scope="row">{name}</th>
              <td>{u.turns}</td>
              <td>{u.turns > 0 && totalTime(u)}</td>
              <td>{u.turns > 0 && totalCost(u)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

const results: Record<Run["status"], string> = {
  queued: "Waiting for a free slot",
  running: "Running",
  succeeded: "Succeeded",
  failed: "Failed",
  limited: "Met a usage limit",
  interrupted: "Interrupted",
};

function Row({ projectId, run: r, open }: { projectId: string; run: Run; open: boolean }) {
  const link = useRef<HTMLAnchorElement>(null);
  useEffect(() => {
    if (open) link.current?.scrollIntoView?.({ block: "nearest" });
  }, [open]);
  const context = turnContext(r);
  const action = turnAction(r);
  return (
    <>
      <tr className="turn-row">
        <td>
          <Link ref={link} to={turnsPath(projectId, open ? undefined : r.id)} aria-expanded={open}
            aria-label={context ? `${context} · ${action}` : action}>
            {context && <span className="turn-context">{context}<span className="visually-hidden"> · </span></span>}
            {action}
          </Link>
        </td>
        <td>
          {r.agent}
          {r.model && <span className="model"><span className="visually-hidden">, </span>{r.model}</span>}
        </td>
        <td><span className={`result result-${r.status}`}>{isHeld(r) ? `Held by a limit until ${formatTime(r.not_before)}` : results[r.status]}</span></td>
        <td>{r.started_at && formatTime(r.started_at)}</td>
        <td>{r.status === "running" && r.started_at ? <Elapsed since={r.started_at} /> : runTime(r)}</td>
        <td>{runCost(r)}</td>
      </tr>
      {open && (
        <tr>
          <td colSpan={6}>
            <Details projectId={projectId} run={r} />
          </td>
        </tr>
      )}
    </>
  );
}

const tokens = (n: number | null) => n?.toLocaleString("en-US") ?? "unknown";

function Details({ projectId, run }: { projectId: string; run: Run }) {
  const { data, error } = useRun(projectId, run.id);
  return (
    <div className="run">
      {run.error && <p className="problem">{run.error}</p>}
      {run.summary && <p className="text">{run.summary}</p>}
      {run.started_at && run.status !== "running" && (
        <dl className="facts">
          <dt>Input tokens</dt>
          <dd>{tokens(run.input_tokens)}</dd>
          <dt>Cached input tokens</dt>
          <dd>{tokens(run.cached_input_tokens)}</dd>
          <dt>Cache write tokens</dt>
          <dd>{tokens(run.cache_write_tokens)}</dd>
          <dt>Output tokens</dt>
          <dd>{tokens(run.output_tokens)}</dd>
        </dl>
      )}
      <details>
        <summary>Prompt</summary>
        {data ? (
          <pre className="log" tabIndex={0}>
            {data.prompt}
          </pre>
        ) : (
          <Loading error={error} />
        )}
      </details>
      <h3>Log</h3>
      <RunLog runId={run.id} running={run.status === "running" || run.status === "queued"} />
    </div>
  );
}
