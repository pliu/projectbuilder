import { useState } from "react";
import { Link, NavLink, Route, Routes, useMatch, useParams } from "react-router";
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
import { Overview, ProjectInfo } from "../project/Overview";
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
  const overview = !!useMatch("/projects/:id");
  const design = !!useMatch("/projects/:id/design");
  const build = p.builds.at(-1);
  const batch = p.improvement?.batches.at(-1);
  const session = batch && p.improvement?.stage !== "finished" && p.improvement?.stage !== "setup";
  const choosing = p.allowed_improvements.some(op => op === "select" || op === "reject" || op === "start");
  const improvements = <Improvements project={p} actions={actions} />;
  useDropAnswered(p);
  return (
    <>
      <div className="page-head project-head">
        <div className="project-title">
          <h1>{p.name}</h1>
          <StatusLabel status={status} />
          {session && <span>Batch {batch.number}</span>}
          {build && (!session || batch.build === build.number) && <span>Build {build.number}</span>}
        </div>
        <UsageTotal usage={p.usage} />
        <Controls project={p} actions={actions} />
      </div>
      <nav className="tabs" aria-label="Project">
        <Link to={`/projects/${p.id}`} aria-current={overview ? "page" : undefined}>Overview</Link>
        {tabs.map(([path, name]) => (
          <NavLink key={path} to={`/projects/${p.id}/${path}`}>{name}</NavLink>
        ))}
      </nav>
      {p.stopping && <div className="notice" role="status">The current step is still stopping.</div>}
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
      {/* Keep in-progress decisions and session edits when checking a log or design. */}
      <div hidden={!overview}>
        <PhaseBar phase={p.phase} tasksFinished={p.tasks_finished} tasksTotal={p.tasks_total} />
        <div className="project-board">
          <div className="project-work">
            {(overview || p.run_state !== "active") && <ActionPanel project={p} actions={actions} />}
            {choosing && improvements}
            {overview && <Overview project={p} />}
          </div>
          <aside className="project-info" aria-label="Project details">
            {!choosing && improvements}
            {overview && <ProjectInfo project={p} />}
          </aside>
        </div>
      </div>
      {!overview && status.kind === "needs-you" && (
        <div className="action-link" role="status">
          {design && review ? <h2>Review revision {review.number}</h2> : <NextStep project={p} />}
        </div>
      )}
      {!overview && <Routes>
        <Route path="design" element={<DesignTab project={p} actions={actions} />} />
        <Route path="tasks" element={<TaskList project={p} />} />
        <Route path="tasks/:number" element={<TaskPage project={p} />} />
        <Route path="history" element={<HistoryTab project={p} />} />
        <Route path="turns/:run?" element={<TurnsTab project={p} />} />
        <Route path="activity" element={<ActivityTab projectId={p.id} />} />
        <Route path="*" element={<NotFound />} />
      </Routes>}
    </>
  );
}

function NextStep({ project: p }: { project: Project }) {
  const path = `/projects/${p.id}`;
  if (p.allowed_actions.includes("approve")) return <Link to={path + "/design"}>Review the design</Link>;
  let text = "Review next steps";
  if (p.run_state === "failed") text = p.allowed_actions.includes("retry") ? "View error and retry" : "View error";
  else if (p.allowed_actions.includes("answers")) text = "Answer the planner’s questions";
  else if (p.allowed_actions.includes("product_review")) text = "Review the finished product";
  else if (p.allowed_improvements.includes("select")) text = "Choose improvements";
  else if (p.allowed_improvements.includes("reject")) text = "Review batch";
  return <Link to={path}>{text}</Link>;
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
      {p.allowed_actions.includes("finish_local") && (
        <ConfirmButton
          key={build}
          label="Finish without publishing"
          disabled={actions.pending}
          question="The build is already in your repo folder. Finish without waiting for the pull request? You can publish later. If the push had already begun, the branch or pull request may exist."
          confirm="Finish the build"
          refuse="Keep trying"
          onConfirm={() => void actions.run("finish_local", { build })}
        />
      )}
    </div>
  );
}
