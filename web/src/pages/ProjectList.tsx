import { Link } from "react-router";
import { useProjects } from "../api/queries";
import type { ProjectSummary } from "../api/types";
import { Loading } from "../components/Notice";
import { StatusLabel } from "../components/Status";
import { UsageTotal } from "../components/UsageTotal";
import { count, formatTime } from "../format";
import { byUrgency, phaseName, type Status } from "../status";

export function ProjectList() {
  const { data: projects, error } = useProjects();
  if (!projects) return <Loading error={error} />;
  if (projects.length === 0) {
    return (
      <section className="empty">
        <h1>No projects yet</h1>
        <p>
          Describe what you want to build. An agent asks questions and writes a design, you approve it or ask for
          changes, and agents then implement and review it task by task.
        </p>
        <NewProjectLink />
      </section>
    );
  }
  return (
    <>
      <div className="page-head">
        <h1>Projects</h1>
        <NewProjectLink />
      </div>
      <ul className="projects">
        {byUrgency(projects).map(({ project, status }) => (
          <Row key={project.id} project={project} status={status} />
        ))}
      </ul>
    </>
  );
}

function NewProjectLink() {
  return (
    <Link className="button button-primary" to="/projects/new">
      New project
    </Link>
  );
}

function Row({ project: p, status: s }: { project: ProjectSummary; status: Status }) {
  return (
    <li className={`project project-${s.kind}`}>
      <Link className="project-name" to={`/projects/${p.id}`}>
        {p.name}
      </Link>
      <StatusLabel status={s} />
      <span className="project-phase">
        {s.kind !== "finished" && phaseName(p.phase)}
        {p.tasks_total > 0 && (
          <span>
            {p.tasks_finished} of {count(p.tasks_total, "task")}
          </span>
        )}
      </span>
      <UsageTotal usage={p.usage} />
      <span className="project-updated quiet">
        <span className="visually-hidden">Updated </span>
        <time dateTime={p.updated_at}>{formatTime(p.updated_at)}</time>
      </span>
    </li>
  );
}
