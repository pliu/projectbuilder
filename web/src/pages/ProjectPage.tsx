import { useParams } from "react-router";
import { useProject } from "../api/queries";
import { Loading } from "../components/Notice";
import { PhaseBar } from "../components/PhaseBar";
import { StatusLabel } from "../components/Status";
import { UsageTotal } from "../components/UsageTotal";
import { projectStatus } from "../status";

export function ProjectPage() {
  const { id = "" } = useParams();
  const { data: p, error } = useProject(id);
  if (!p) return <Loading error={error} />;
  return (
    <>
      <div className="page-head">
        <h1>{p.name}</h1>
        <StatusLabel status={projectStatus(p)} />
        <UsageTotal usage={p.usage} />
      </div>
      <PhaseBar phase={p.phase} tasksFinished={p.tasks.filter((t) => t.finished_at).length} tasksTotal={p.tasks.length} />
    </>
  );
}
