import {
  useInfiniteQuery,
  useMutation,
  useMutationState,
  useQuery,
  useQueryClient,
  type QueryClient,
} from "@tanstack/react-query";
import { ApiError, getDocument, getJSON, sendJSON } from "./client";
import type {
  ActionName,
  AnswersRequest,
  ApproveRequest,
  CancelRequest,
  ContinueRequest,
  FeedbackRequest,
  Improve,
  ProductReviewRequest,
  RetryRequest,
  Agents,
  DeliveryPreview,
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

// After a live update, everything whose key starts with the project's is out of date.
// Design documents have their own.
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

/** Only the server decides whether an existing repo will be pushed. */
export function useDeliveryPreview(url: string, agents: Agents, pullRequest: boolean) {
  const source = { kind: "git", url: url.trim() };
  const request = { source, agents, pull_request: pullRequest };
  return useQuery({
    queryKey: ["delivery-preview", request],
    enabled: source.url !== "",
    queryFn: ({ signal }) => sendJSON<DeliveryPreview>("POST", "/delivery-preview", request, signal),
    staleTime: 0,
    gcTime: 0,
  });
}

function useRead<T>(queryKey: string[], path: string) {
  return useQuery({ queryKey, queryFn: ({ signal }) => getJSON<T>(path, signal) });
}

export const useProjects = () => useRead<ProjectSummary[]>(keys.projects, "/projects");

export const useProject = (id: string) =>
  useQuery({
    queryKey: keys.project(id),
    queryFn: ({ signal }) => getJSON<Project>(projectPath(id), signal),
    refetchInterval: ({ state }) => {
      const project = state.data;
      if (project?.recovery_pending) return 1000;
      const session = project?.improvement;
      if (!session?.deadline || session.stage === "finished" || session.stage === "setup") return false;
      // An idle decision screen gets no event when its available actions expire.
      // Sessions can outlast the browser's maximum timer delay.
      const remaining = Date.parse(session.deadline) - Date.now();
      return remaining > 0 ? Math.min(remaining + 50, 2_147_000_000) : false;
    },
  });

/** A design document. The user can edit its file, so it is read again when it is opened. */
export function useDesign(id: string, revision: number, path: string, hash?: string) {
  const client = useQueryClient();
  const document = path.split("/").map(encodeURIComponent).join("/");
  return useQuery({
    queryKey: ["design", id, revision, path, hash],
    queryFn: async ({ signal }) => {
      const current = await getDocument(`${projectPath(id)}/designs/${revision}/${document}`, signal);
      if (hash !== undefined && current.hash !== null && current.hash !== hash) {
        // An edit between the project read and this one needs a new review.
        await client.invalidateQueries({ queryKey: keys.project(id), exact: true });
        throw new ApiError(409, "The document changed. Reopen the design to see the latest version.");
      }
      return current.text;
    },
    staleTime: 0,
    gcTime: 0, // no old text, which could be approved, while the new one loads
  });
}

const part = (id: string, ...rest: string[]) => [...keys.project(id), ...rest];

export const useTask = (id: string, number: string) =>
  useRead<TaskDetails>(part(id, "tasks", number), `${projectPath(id)}/tasks/${encodeURIComponent(number)}`);

/** Every exchange, oldest first. */
export const useHistory = (id: string) => useRead<HistoryEntry[]>(part(id, "history"), `${projectPath(id)}/history`);

/** Every agent turn, newest first. */
export const useRuns = (id: string) => useRead<Run[]>(part(id, "runs"), `${projectPath(id)}/runs`);

export const useRun = (projectId: string, runId: string) =>
  useRead<RunDetails>(part(projectId, "runs", runId), `/runs/${encodeURIComponent(runId)}`);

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
    onError: (error) => {
      if (error instanceof ApiError && error.status === 409) {
        return client.invalidateQueries({ queryKey: ["delivery-preview"] });
      }
    },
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

export type ImproveFields = Partial<Omit<Improve, "version" | "operation">>;

type ActionBodies = {
  answers: AnswersRequest;
  approve: ApproveRequest;
  cancel: CancelRequest;
  continue: ContinueRequest;
  feedback: FeedbackRequest;
  improve: Pick<Improve, "version" | "operation"> & ImproveFields;
  pause: undefined;
  product_review: ProductReviewRequest;
  resume: undefined;
  retry: RetryRequest;
};

type ActionArgs = {
  [K in ActionName]: ActionBodies[K] extends undefined ? [name: K] : [name: K, body: ActionBodies[K]];
}[ActionName];

export function useProjectActions(id: string) {
  const { pending, error, dismiss, run } = useChange<ActionArgs>(id, "act", ([name, body = {}]) =>
    sendJSON<Project>("POST", `${projectPath(id)}/${name}`, body),
  );
  return { pending, error, dismiss, run: (...args: ActionArgs) => run(args) };
}

export type ProjectActions = ReturnType<typeof useProjectActions>;

/** Saves the name and notes. */
export function useUpdateDetails(id: string) {
  return useChange(id, "edit", (body: EditRequest) => sendJSON<Project>("PATCH", projectPath(id), body));
}
