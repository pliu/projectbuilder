import { useState } from "react";
import { NavLink, Route, Routes, useParams } from "react-router";
import { useProject, useProjectActions, type ProjectActions } from "../api/queries";
import type { Project } from "../api/types";
import { ConfirmButton } from "../components/Confirm";
import { ErrorNotice, Loading } from "../components/Notice";
import { PhaseBar } from "../components/PhaseBar";
import { StatusLabel } from "../components/Status";
import { UsageTotal } from "../components/UsageTotal";
import { ActionPanel } from "../project/ActionPanel";
import { ActivityTab } from "../project/ActivityTab";
import { DesignTab } from "../project/DesignTab";
import { HistoryTab } from "../project/HistoryTab";
import { Improvements } from "../project/improvement/Improvements";
import { Overview } from "../project/Overview";
import { useDropAnswered } from "../project/QuestionForm";
import { TaskList, TaskPage } from "../project/Tasks";
import { TurnsTab } from "../project/TurnsTab";
import { status as projectStatus } from "../status";
import { NotFound } from "./NotFound";

const tabs = [
  ["design", "Design"],
  ["tasks", "Tasks"],
  ["history", "History"],
  ["turns", "Turns"],
  ["activity", "Activity"],
] as const;

export function ProjectPage() {
  const { id = "" } = useParams();
  const { data, error } = useProject(id);
  return data ? <Loaded key={id} project={data} outdated={error !== null} /> : <Loading error={error} />;
}

function Loaded({ project: p, outdated }: { project: Project; outdated: boolean }) {
  const review = p.allowed_actions.includes("approve") ? p.revisions.at(-1) : undefined;
  const [baseline, setBaseline] = useState(review);
  if (review?.number !== baseline?.number) setBaseline(review);
  const changed = review?.documents.filter((_, i) => review.hashes[i] !== baseline?.hashes[i]) ?? [];
  const actions = { ...useProjectActions(p.id), approvalBlocked: changed.length > 0 };
  const status = projectStatus(p);
  useDropAnswered(p);
  return (
    <>
      <div className="page-head">
        <h1>{p.name}</h1>
        {p.builds.length > 1 && <span className="quiet">Build {p.builds.length}</span>}
        <StatusLabel status={status} />
        <UsageTotal usage={p.usage} />
        <Controls project={p} actions={actions} />
      </div>
      <PhaseBar phase={p.phase} tasksFinished={p.tasks_finished} tasksTotal={p.tasks_total} />
      {p.recovery_pending && (
        <div className="notice" role="status">
          Checkout recovery is pending. Unsaved turn changes will be discarded. Wait until recovery finishes. Save any local edits elsewhere before resuming.
        </div>
      )}
      {actions.error && (
        <ErrorNotice>
          {actions.error.message}{" "}
          {!outdated && `The project is now shown as it is: ${status.text.toLowerCase()}.`}{" "}
          <button type="button" className="link" onClick={actions.dismiss}>
            Dismiss
          </button>
        </ErrorNotice>
      )}
      {outdated && <ErrorNotice>The project could not be loaded again, so it may have changed.</ErrorNotice>}
      {changed.length > 0 && (
        <div className="notice" role="status">
          Review these changed documents again before approving. {changed.map((d) => d.path).join(", ")}{" "}
          <button type="button" className="link" onClick={() => setBaseline(review)}>
            I’ve reviewed the changes
          </button>
        </div>
      )}
      <ActionPanel project={p} actions={actions} />
      <Improvements project={p} actions={actions} />
      <nav className="tabs" aria-label="Project">
        <NavLink to={`/projects/${p.id}`} end>
          Overview
        </NavLink>
        {tabs.map(([path, name]) => (
          <NavLink key={path} to={`/projects/${p.id}/${path}`}>
            {name}
          </NavLink>
        ))}
      </nav>
      <Routes>
        <Route index element={<Overview project={p} />} />
        <Route path="design" element={<DesignTab project={p} actions={actions} />} />
        <Route path="tasks" element={<TaskList project={p} />} />
        <Route path="tasks/:number" element={<TaskPage project={p} />} />
        <Route path="history" element={<HistoryTab project={p} />} />
        <Route path="turns/:run?" element={<TurnsTab project={p} />} />
        <Route path="activity" element={<ActivityTab projectId={p.id} />} />
        <Route path="*" element={<NotFound />} />
      </Routes>
    </>
  );
}

function Controls({ project: p, actions }: { project: Project; actions: ProjectActions }) {
  const build = p.builds.at(-1)?.number ?? 1;
  return (
    <div className="buttons">
      {p.allowed_actions.includes("pause") && (
        <button type="button" className="button" disabled={actions.pending} onClick={() => actions.run("pause")}>
          Pause
        </button>
      )}
      {p.allowed_actions.includes("resume") && (
        <button type="button" className="button button-primary" disabled={actions.pending} onClick={() => actions.run("resume")}>
          Resume
        </button>
      )}
      {p.allowed_actions.includes("cancel") && (
        <ConfirmButton
          key={build}
          label="Cancel"
          disabled={actions.pending}
          question="Cancel this project for good? Unsaved turn changes will be discarded. The folder is kept."
          confirm="Cancel the project"
          refuse="Keep it"
          onConfirm={() => void actions.run("cancel", { build })}
        />
      )}
    </div>
  );
}
