import { useState } from "react";
import { Link, useParams } from "react-router";
import { useTask } from "../api/queries";
import type { Project, Stage, TaskDetails } from "../api/types";
import { Markdown } from "../components/Markdown";
import { Loading } from "../components/Notice";
import { UsageTotal } from "../components/UsageTotal";
import { tasksOfBuild, taskStatus } from "../status";
import { IterationView } from "./Iteration";

export function TaskList({ project: p }: { project: Project }) {
  if (p.builds.length < 2) return <Tasks project={p} tasks={p.tasks} />;
  return (
    <div className="overview">
      {p.builds.slice().reverse().map((build) => (
        <section key={build.number} id={`build-${build.number}`}>
          <h2>Build {build.number}</h2>
          <Tasks project={p} tasks={tasksOfBuild(p, build.number)} />
        </section>
      ))}
    </div>
  );
}

function Tasks({ project: p, tasks }: { project: Project; tasks: Project["tasks"] }) {
  if (tasks.length === 0) return <p>Tasks are written after you approve the design.</p>;
  return (
    <>
      <ol className="tasks">
        {tasks.map((t) => (
          <li key={t.number}>
            <Link to={`/projects/${p.id}/tasks/${t.number}`}>
              {t.number}. {t.title}
            </Link>
            <span className={t.status === "done_with_issues" ? "attention" : undefined}>{taskStatus(t)}</span>
            {t.usage.turns > 0 && <UsageTotal usage={t.usage} />}
          </li>
        ))}
      </ol>
      {p.build_reviews.filter(r => r.build === tasks[0]?.build).map(r => (
        <section key={r.after_task}>
          <h3><Link to={`/projects/${p.id}/history?show=build-review-${r.after_task}`}>Build review after task {r.after_task}</Link></h3>
          <p className={r.status === "done_with_issues" ? "attention" : undefined}>{taskStatus(r)}</p>
          <UsageTotal usage={r.usage} />
        </section>
      ))}
    </>
  );
}

export function TaskPage({ project: p }: { project: Project }) {
  const { number = "" } = useParams();
  const { data: task, error } = useTask(p.id, number);
  if (!task) return <Loading error={error} />;
  return (
    <article className="task">
      <header>
        <Link to={`/projects/${p.id}/tasks`}>All tasks</Link>
        <h2>
          Task {task.number}: {task.title}
        </h2>
        <p>
          {taskStatus(task)}
          {task.commit && (
            <>
              , commit <code>{task.commit.slice(0, 10)}</code>
            </>
          )}
        </p>
        <UsageTotal usage={task.usage} />
      </header>
      <Document key={task.number} task={task} />
      <StageView projectId={p.id} task={task} stage="correctness" title="Correctness" />
      <StageView projectId={p.id} task={task} stage="cleanup" title="Cleanup" />
    </article>
  );
}

/** Starts open if there is nothing else yet, and stays as the reader leaves it. */
function Document({ task }: { task: TaskDetails }) {
  const [open] = useState(task.iterations.length === 0);
  return (
    <details open={open}>
      <summary>Task document</summary>
      <Markdown text={task.document} />
    </details>
  );
}

function StageView({ projectId, task, stage, title }: { projectId: string; task: TaskDetails; stage: Stage; title: string }) {
  const iterations = task.iterations.filter((it) => it.stage === stage);
  if (iterations.length === 0) return null;
  return (
    <section>
      <h3>{title}</h3>
      {iterations.map((it) => (
        <details key={it.iteration} open>
          <summary>Iteration {it.iteration}</summary>
          <IterationView projectId={projectId} iteration={it} all={iterations} finished={task.finished_at !== null} />
        </details>
      ))}
    </section>
  );
}
