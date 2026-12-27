import type { ImproveFields } from "../../api/queries";
import type { Batch, ImprovementOperation, Project } from "../../api/types";
import { ConfirmButton } from "../../components/Confirm";
import { useSharedDraft } from "../../draft";
import { Evidence } from "./ImprovementHistory";

/** Resolves to whether the server accepted it. */
export type Send = (operation: ImprovementOperation, fields?: ImproveFields) => Promise<boolean>;

type Props = { project: Project; batch: Batch; send: Send };

const draftKey = (kind: string, p: Project, b: Batch) => `draft:${kind}:${p.id}:${b.session}:${b.number}`;

export function Comparison({ project, batch, send }: Props) {
  const [notes, change, clear] = useSharedDraft<Record<string,string>>(draftKey("batch-feedback", project, batch), {});
  const feedback = batch.items.flatMap(({ proposal }) => {
    const text = notes[proposal]?.trim();
    return text ? [{ proposal, text }] : [];
  });
  const can = (op: ImprovementOperation) => project.allowed_improvements.includes(op);
  return (
    <div>
      <h3>Review batch</h3>
      <Evidence id={project.id} batch={batch} feedback={(id, title) =>
        <label>Feedback on {title}
          <textarea rows={2} value={notes[id] ?? ""} onChange={e => change(now => ({ ...now, [id]: e.target.value }))} />
        </label>} />
      <p>Acceptance applies the entire batch locally. To adjust or remove an improvement, give feedback above and request changes.</p>
      {batch.verdict === "inconclusive" && <p>Verify the result yourself before accepting.</p>}
      <div className="buttons">
        {can("accept") && <button className="button button-primary" disabled={feedback.length > 0} onClick={() => send("accept")}>Accept batch</button>}
        {can("changes") && <button className="button" disabled={!feedback.length} onClick={async () => { if (await send("changes", { items: feedback })) clear(); }}>Request changes</button>}
        {can("rerun") && <button className="button" disabled={feedback.length > 0} onClick={() => send("rerun")}>Rerun evaluation</button>}
        <ConfirmButton label="Reject batch" question="Reject all work in this batch and assess the accepted version again?"
          confirm="Reject all" refuse="Keep reviewing" onConfirm={() => send("reject", { text: "Rejected by owner" })} />
      </div>
    </div>
  );
}

interface Selection {
  /** Ids of the selected proposals. */
  order: string[];
  briefs: Record<string,string>;
}

export function ProposalSelection({ project, batch, send }: Props) {
  const [draft, change, clear] = useSharedDraft<Selection>(draftKey("selection", project, batch), { order: [], briefs: {} });
  const { order, briefs } = draft;
  const setOrder = (reorder: (ids: string[]) => string[]) => change(now => ({ ...now, order: reorder(now.order) }));
  const remove = (id: string) => setOrder(ids => ids.filter(other => other !== id));
  const available = (ids: string[]) => ids.flatMap(id => batch.proposals.filter(v => v.id === id && v.status !== "dismissed"));
  const selected = available(order);
  const move = (id: string, offset: number) => setOrder(now => {
    const ids = available(now).map(v => v.id);
    const index = ids.indexOf(id);
    if (index < 0) return ids; // removed in another tab
    ids.splice(index, 1);
    ids.splice(Math.max(0, index + offset), 0, id);
    return ids;
  });
  return (
    <div>
      <h3>Choose improvements</h3>
      {batch.critique && <details><summary>Assessment</summary><p className="text">{batch.critique}</p></details>}
      {batch.proposals.map(v => {
        if (v.status === "dismissed") return <p key={v.id} className="quiet">{v.title} · dismissed</p>;
        const checked = order.includes(v.id);
        return (
          <div key={v.id} className="proposal">
            <label><input type="checkbox" checked={checked}
              onChange={() => checked ? remove(v.id) : setOrder(ids => [...ids.filter(id => id !== v.id), v.id])} /> <strong>{v.title}</strong></label>
            <p className="quiet">{v.priority} priority · {v.effort} effort · suggested by {v.suggested_by.join(" and ")}{v.status === "deferred" && " · deferred"}</p>
            <p>{v.benefit}</p>
            <p><strong>Why this priority</strong> · {v.rationale}</p>
            {!!v.dependencies.length && <p>Suggested prerequisites · {v.dependencies.join(", ")}</p>}
            <details><summary>Evidence and criteria</summary>
              <p>{v.evidence}</p>
              <ul>{v.criteria.map((x,n) => <li key={n}>{x}</li>)}</ul>
              {!checked && <div className="buttons">
                {v.status !== "deferred" && <button className="button" onClick={() => send("defer", { proposal: v.id })}>Defer</button>}
                <button className="button" onClick={() => send("dismiss", { proposal: v.id })}>Dismiss</button>
              </div>}
            </details>
          </div>
        );
      })}
      <h3>Batch order · {selected.length} selected</h3>
      <p className="quiet">Selection and order lock when you start. The planner checks dependencies before implementation.</p>
      <ol className="batch-order">
        {selected.map((v,n) => <li key={v.id}>
          <strong>{v.title}</strong>
          <div className="buttons">
            <button className="button" aria-label={`Move ${v.title} up`} disabled={!n} onClick={() => move(v.id,-1)}>Move up</button>
            <button className="button" aria-label={`Move ${v.title} down`} disabled={n === selected.length-1} onClick={() => move(v.id,1)}>Move down</button>
            <button className="link" aria-label={`Remove ${v.title}`} onClick={() => remove(v.id)}>Remove</button>
          </div>
          <label>Brief for {v.title}<textarea rows={3} value={briefs[v.id] ?? v.title+"\n"+v.benefit}
            onChange={e => change(now => ({ ...now, briefs: { ...now.briefs, [v.id]: e.target.value } }))} /></label>
        </li>)}
      </ol>
      <button className="button button-primary" disabled={!selected.length || selected.some(v => briefs[v.id]?.trim() === "")}
        onClick={async () => {
          if (await send("select", { items: selected.map(v => ({ proposal: v.id, text: briefs[v.id]?.trim() ?? "" })) })) clear();
        }}>Start batch</button>
    </div>
  );
}
