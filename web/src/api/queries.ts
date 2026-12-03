import {
  useInfiniteQuery,
  useMutation,
  useMutationState,
  useQuery,
  useQueryClient,
  type QueryClient,
} from "@tanstack/react-query";
import { getJSON, getText, sendJSON } from "./client";
import type {
  ActionName,
  CreateProjectRequest,
  EditRequest,
  Event,
  HistoryEntry,
  Meta,
  Project,
  ProjectSummary,
  Run,
  RunDetails,
  TaskDetails,
} from "./types";

// Everything about one project starts with its key, so a live update can refetch
// all of it at once.
export const keys = {
  meta: ["meta"],
  projects: ["projects"],
  project: (id: string) => ["project", id],
  create: ["create"],
};

const projectPath = (id: string) => `/projects/${encodeURIComponent(id)}`;

/** The agents and defaults, checked again whenever they are shown. */
export function useMeta() {
  return useQuery({ queryKey: keys.meta, queryFn: ({ signal }) => getJSON<Meta>("/meta", signal), staleTime: 0 });
}

export function useProjects() {
  return useQuery({ queryKey: keys.projects, queryFn: ({ signal }) => getJSON<ProjectSummary[]>("/projects", signal) });
}

export function useProject(id: string) {
  return useQuery({
    queryKey: keys.project(id),
    queryFn: ({ signal }) => getJSON<Project>(projectPath(id), signal),
  });
}

/** A design document. The user can edit its file, so it is read again when it is opened. */
export function useDesign(id: string, revision: number, path: string) {
  const document = path.split("/").map(encodeURIComponent).join("/");
  return useQuery({
    queryKey: ["design", id, revision, path],
    queryFn: ({ signal }) => getText(`${projectPath(id)}/designs/${revision}/${document}`, signal),
    staleTime: 0,
    gcTime: 0, // no old text, which could be approved, while the new one loads
  });
}

const part = (id: string, ...rest: (string | number)[]) => [...keys.project(id), ...rest];

export function useTask(id: string, number: string) {
  return useQuery({
    queryKey: part(id, "tasks", number),
    queryFn: ({ signal }) =>
      getJSON<TaskDetails>(`${projectPath(id)}/tasks/${encodeURIComponent(number)}`, signal),
  });
}

/** Every exchange, oldest first. */
export function useHistory(id: string) {
  return useQuery({
    queryKey: part(id, "history"),
    queryFn: ({ signal }) => getJSON<HistoryEntry[]>(`${projectPath(id)}/history`, signal),
  });
}

/** Every agent turn, newest first. */
export function useRuns(id: string) {
  return useQuery({
    queryKey: part(id, "runs"),
    queryFn: ({ signal }) => getJSON<Run[]>(`${projectPath(id)}/runs`, signal),
  });
}

export function useRun(projectId: string, runId: string) {
  return useQuery({
    queryKey: part(projectId, "runs", runId),
    queryFn: ({ signal }) => getJSON<RunDetails>(`/runs/${encodeURIComponent(runId)}`, signal),
  });
}

/** The timeline in pages, newest first. */
export function useEvents(id: string) {
  return useInfiniteQuery({
    queryKey: part(id, "events"),
    queryFn: ({ pageParam, signal }) =>
      getJSON<Event[]>(`${projectPath(id)}/events?before=${pageParam}`, signal),
    initialPageParam: 0, // the newest
    getNextPageParam: (page) => {
      const oldest = page.at(-1);
      return oldest?.type === "created" ? undefined : oldest?.id;
    },
  });
}

/** The state of the last mutation with a key, whichever component started it. */
function useLast(mutationKey: string[]) {
  return useMutationState({ filters: { mutationKey } }).at(-1);
}

// Times are in UTC, with as many decimals as they need. Dates would lose some of them.
const changedAt = (project: Project) => project.updated_at.replace("Z", "");

/** Shows the project that a change returned, unless a live update has brought a newer one
 * since. Fetches it again in any case, because it may have changed after the answer. */
function showChanged(client: QueryClient, project: Project) {
  client.setQueryData<Project>(keys.project(project.id), (shown) =>
    shown && changedAt(shown) >= changedAt(project) ? shown : project,
  );
  void client.invalidateQueries({ queryKey: keys.projects }); // has the name too
  return client.invalidateQueries({ queryKey: keys.project(project.id) });
}

/** Creates one project at a time. The state is that of the last one, whichever form it
 * was sent from, so a user who leaves and comes back sees how it went. The callback is
 * called even if they don't. */
export function useCreateProject(onCreated: () => void) {
  const client = useQueryClient();
  const { mutate } = useMutation({
    mutationKey: keys.create,
    mutationFn: (body: CreateProjectRequest) => sendJSON<Project>("POST", "/projects", body),
    onSuccess: (project) => {
      void showChanged(client, project);
      onCreated();
    },
  });
  const last = useLast(keys.create);
  const create = (body: CreateProjectRequest) => {
    if (client.isMutating({ mutationKey: keys.create }) === 0) mutate(body);
  };
  return { create, isPending: last?.status === "pending", error: last?.error ?? null, project: last?.data as Project | undefined };
}

/** Changes a project. Only one change of a kind can be under way, because the order in
 * which the server gets two is not certain. The state is that of the last one, even if it
 * was sent before the user left the page and came back. */
function useChange<T>(id: string, kind: "act" | "edit", send: (change: T) => Promise<Project>) {
  const client = useQueryClient();
  const mutationKey = [kind, id];
  const { mutateAsync } = useMutation({
    mutationKey,
    mutationFn: send,
    onSuccess: (project) => showChanged(client, project),
    // The project has usually changed in the meantime.
    onError: () => client.invalidateQueries({ queryKey: keys.project(id) }),
  });
  const last = useLast(mutationKey);
  return {
    pending: last?.status === "pending",
    done: last?.status === "success",
    error: last?.error ?? null,
    dismiss: () => {
      const cache = client.getMutationCache();
      for (const mutation of cache.findAll({ mutationKey })) cache.remove(mutation);
    },
    /** Returns whether it worked. Otherwise, error says why. */
    run: async (change: T): Promise<boolean> => {
      if (client.isMutating({ mutationKey }) > 0) return false;
      return mutateAsync(change).then(
        () => true,
        () => false,
      );
    },
  };
}

/** Sends human actions such as "approve". */
export function useProjectActions(id: string) {
  const { pending, error, dismiss, run } = useChange(id, "act", ({ name, body }: { name: ActionName; body: unknown }) =>
    sendJSON<Project>("POST", `${projectPath(id)}/${name}`, body),
  );
  return { pending, error, dismiss, run: (name: ActionName, body: unknown = {}) => run({ name, body }) };
}

export type ProjectActions = ReturnType<typeof useProjectActions>;

/** Saves the name and notes. */
export function useUpdateDetails(id: string) {
  return useChange(id, "edit", (body: EditRequest) => sendJSON<Project>("PATCH", projectPath(id), body));
}
