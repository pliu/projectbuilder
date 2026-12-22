import { useEffect, useRef, useState, type SubmitEvent } from "react";
import { useNavigate } from "react-router";
import { ApiError } from "../api/client";
import { useCreateProject, useDeliveryPreview, useMeta } from "../api/queries";
import type { Agents, Meta, SourceKind } from "../api/types";
import { Field } from "../components/Field";
import { ErrorNotice, Loading } from "../components/Notice";
import { useDraft } from "../draft";
import { ImprovementFields, initialSettings, settingsErrors, settingsFrom, type SettingsDraft } from "../project/improvement/ImprovementFields";
import { outcome } from "../outcome";

const roles: { role: keyof Agents; label: string }[] = [
  { role: "planner", label: "Planner" },
  { role: "implementer", label: "Implementer" },
  { role: "reviewer", label: "Reviewer" },
];

interface Draft {
  improve?: boolean;
  settings?: SettingsDraft | (Omit<SettingsDraft, "duration" | "unit"> & { minutes: string });
  name: string;
  brief: string;
  notes: string;
  kind: SourceKind;
  url: string;
  branch: string;
  pullRequest?: boolean;
  agents: Partial<Agents>; // only those that were chosen; the others are defaults
}

const empty: Draft = { name: "", brief: "", notes: "", kind: "new", url: "", branch: "", agents: {} };

function readSettings(saved: Draft["settings"] = initialSettings): SettingsDraft {
  if (!("minutes" in saved)) return saved;
  const { minutes, ...rest } = saved;
  return { ...rest, unit: "minutes", duration: minutes };
}

export function NewProject() {
  const { data: meta, error } = useMeta();
  return (
    <>
      <h1>New project</h1>
      {meta ? <Form meta={meta} /> : <Loading error={error} />}
    </>
  );
}

function Form({ meta }: { meta: Meta }) {
  const [draft, setDraft, clearDraft] = useDraft("draft:new-project", empty);
  const { create, isPending, error, project } = useCreateProject(clearDraft);
  const navigate = useNavigate();
  const form = useRef<HTMLFormElement>(null);
  const [earlier] = useState(project?.id); // created before this form was opened

  const set = (change: Partial<Draft>) => setDraft({ ...draft, ...change });
  const agents: Agents = { ...meta.defaults, ...draft.agents };
  const isGit = draft.kind === "git";
  const improving = isGit && draft.improve === true;
  const settings = readSettings(draft.settings);
  const url = isGit ? draft.url.trim() : "";
  const pullRequest = meta.has_github_token && draft.pullRequest === true;
  const preview = useDeliveryPreview(url, agents, pullRequest);
  const waiting = url !== "" && (!preview.data || preview.isFetching || preview.isError);
  const selected = Object.values(agents).map((name) => meta.agents.find((agent) => agent.name === name));
  const liveReviews = meta.agents.some(a => a.name === agents.reviewer && !a.test_only);
  const buildFixes = meta.agents.some(a => a.name === agents.implementer && a.test_only)
    ? agents.implementer : meta.reviews.build_implementer;
  const required = new Set(liveReviews ? [meta.reviews.task_reviewer, ...meta.reviews.build_reviewers] : []);
  required.add(buildFixes);
  const unavailable = [...required].filter(name => !meta.agents.some(a => a.name === name && a.available));
  const missing = selected.includes(undefined);
  const real = selected.some((agent) => agent && !agent.test_only);
  const testing = selected.some((agent) => agent?.test_only);
  const marked = error instanceof ApiError ? Object.entries(error.fields) : [];
  // Without a repo, its fields and what was wrong with them are gone.
  const fields = Object.fromEntries(marked.filter(([name]) =>
    (isGit || !name.startsWith("source.")) && (improving ? name !== "brief" : !name.startsWith("improvement")),
  ));
  const invalid = improving ? settingsErrors(settings) : {};
  const problem =
    marked.length === 0
      ? error?.message
      : Object.keys(fields).length > 0 && "The project was not created. Check the marked fields.";

  useEffect(() => {
    if (error) form.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus();
  }, [error]);

  useEffect(() => {
    if (project && project.id !== earlier) void navigate(`/projects/${project.id}`);
  }, [project, earlier, navigate]);

  const submit = (event: SubmitEvent) => {
    event.preventDefault();
    if (waiting || missing || Object.keys(invalid).length > 0) return;
    create({
      ...(url && preview.data && { expected_delivery: preview.data.kind, pull_request: pullRequest }),
      name: draft.name,
      ...(improving ? { improvement: settingsFrom(settings) } : { brief: draft.brief }),
      notes: draft.notes,
      source: { kind: draft.kind, url: isGit ? draft.url : "", base_branch: isGit ? draft.branch : "" },
      agents,
    });
  };

  return (
    <form className="new-project" ref={form} onSubmit={submit} noValidate>
      {/* Edits made while it is being sent would be lost. */}
      <fieldset className="form" disabled={isPending}>
        {problem && <ErrorNotice>{problem}</ErrorNotice>}
        <Field label="Name" error={fields["name"]}>
          {(control) => <input {...control} value={draft.name} onChange={(e) => set({ name: e.target.value })} />}
        </Field>
        <fieldset className="project-options">
          <legend>Start from</legend>
          <label className="choice">
            <input type="radio" name="source" checked={!isGit} onChange={() => set({ kind: "new" })} />
            Scratch
          </label>
          <label className="choice">
            <input type="radio" name="source" checked={isGit} onChange={() => set({ kind: "git" })} />
            Existing git repo
          </label>
          {isGit && (
            <div className="nested">
              <Field label="Address" hint="An https or ssh URL, or a folder on this computer" error={fields["source.url"]}>
                {(control) => (
                  <input {...control} inputMode="url" value={draft.url} onChange={(e) => set({ url: e.target.value, pullRequest: false })} />
                )}
              </Field>
              <Field label="Base branch (optional)" hint="Empty means the default branch" error={fields["source.base_branch"]}>
                {(control) => (
                  <input {...control} value={draft.branch} onChange={(e) => set({ branch: e.target.value })} />
                )}
              </Field>
              {preview.data?.repository && preview.data.kind !== "dry_run" && (
                <div>
                  <label className="choice">
                    <input type="checkbox" checked={pullRequest} disabled={!meta.has_github_token}
                      onChange={(e) => set({ pullRequest: e.target.checked })} />
                    Push a branch and open a pull request on GitHub
                  </label>
                  {!meta.has_github_token && (
                    <p className="hint">Git can use your saved credentials or SSH key. Set GITHUB_TOKEN on the server to enable pull requests.</p>
                  )}
                </div>
              )}
            </div>
          )}
        </fieldset>

        {isGit && (
          <fieldset className="project-options">
            <legend>How should work begin?</legend>
            <label className="choice">
              <input type="radio" name="mode" checked={!improving} onChange={() => set({ improve: false })} />
              Build from a brief
            </label>
            <label className="choice">
              <input type="radio" name="mode" checked={improving} onChange={() => set({ improve: true })} />
              Improve existing project
            </label>
          </fieldset>
        )}
        {improving ? (
          <>
            <p className="quiet">Inspect the selected branch and suggest improvements. You choose what to build unless you delegate approval.</p>
            {fields["improvement"] && <ErrorNotice>{fields["improvement"]}</ErrorNotice>}
            <ImprovementFields draft={settings} onChange={settings => set({ settings })} errors={{ ...fields, ...invalid }} />
          </>
        ) : (
          <Field
            label="What should be built?"
            hint="Describe the goal and requirements. The planner will ask about anything unclear."
            error={fields["brief"]}
          >
            {(control) => (
              <textarea {...control} rows={5} value={draft.brief} onChange={(e) => set({ brief: e.target.value })} />
            )}
          </Field>
        )}

        <fieldset>
          <legend>Agents</legend>
          <div className="agents">
            {roles.map(({ role, label }) => (
              <Field key={role} label={label} error={fields[`agents.${role}`]}>
                {(control) => (
                  <select
                    {...control}
                    value={agents[role]}
                    onChange={(e) => set({ agents: { ...draft.agents, [role]: e.target.value } })}
                  >
                    {!meta.agents.some((a) => a.name === agents[role]) && (
                      <option value={agents[role]} disabled>
                        {agents[role]} (not on this server)
                      </option>
                    )}
                    {meta.agents.map((a) => (
                      <option key={a.name} value={a.name} disabled={!a.available}>
                        {a.name}
                        {!a.available && " (not installed or not logged in)"}
                      </option>
                    ))}
                  </select>
                )}
              </Field>
            ))}
          </div>
          {liveReviews && (
            <p className="quiet">
              The selected reviewer handles critique, scope and evaluation. {meta.reviews.task_reviewer} checks each task.
              {" "}Build reviewers run in parallel for correctness and cleanup ({meta.reviews.build_reviewers.join(", ")}).
              {" "}{buildFixes} consolidates findings and makes fixes.
            </p>
          )}
          {unavailable.length > 0 && (
            <p className="problem" role="status">
              Required review agents unavailable ({unavailable.join(", ")}). Install and sign in before starting
              to avoid a blocked build after paid work.
            </p>
          )}
        </fieldset>

        <Field label="Notes (optional)" hint="For you. Agents don't see them.">
          {(control) => (
            <textarea {...control} rows={2} value={draft.notes} onChange={(e) => set({ notes: e.target.value })} />
          )}
        </Field>

        {missing && <ErrorNotice>Choose a replacement for each agent that is no longer on this server.</ErrorNotice>}
        {real && (
          <p className="notice">
            Real agents run commands with your permissions, without a sandbox or approval prompts. Use only trusted repositories.
          </p>
        )}
        {url && preview.error ? (
          <ErrorNotice>
            Delivery preview unavailable. {preview.error.message}{" "}
            <button type="button" className="link" onClick={() => void preview.refetch()}>Try again</button>
          </ErrorNotice>
        ) : (
          <p className="outcome" aria-live="polite">
            {!isGit ? outcome({ kind: "none", repository: "" })
              : !url ? "What happens to the result depends on the repo."
              : !preview.data ? "Checking delivery…"
              : <>
                  {testing && preview.data.kind === "pull_request" && <strong>Simulated delivery is enabled. </strong>}
                  {improving && preview.data.kind === "pull_request"
                    ? "Accepted changes stay local until you publish to " + preview.data.repository + " or deliver a later manual build."
                    : outcome(preview.data)}
                </>}
          </p>
        )}
        <div>
          <button className="button button-primary" type="submit" disabled={waiting || missing}>
            {isPending ? (isGit ? "Checking the repo…" : "Creating…") : "Create project"}
          </button>
        </div>
      </fieldset>
    </form>
  );
}
