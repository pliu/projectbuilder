import { useMutation, useMutationState, useQuery, useQueryClient } from "@tanstack/react-query";
import { getJSON, sendJSON } from "./client";
import type { CreateProjectRequest, Meta, Project, ProjectSummary } from "./types";

// Everything about one project starts with its key, so a live update can refetch
// all of it at once.
export const keys = {
  meta: ["meta"],
  projects: ["projects"],
  project: (id: string) => ["project", id],
  create: ["create"],
};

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
    queryFn: ({ signal }) => getJSON<Project>(`/projects/${encodeURIComponent(id)}`, signal),
  });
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
      client.setQueryData(keys.project(project.id), project);
      onCreated();
    },
  });
  const last = useMutationState({
    filters: { mutationKey: keys.create },
    select: ({ state }) => ({
      isPending: state.status === "pending",
      error: state.error,
      project: state.data as Project | undefined,
    }),
  }).at(-1);
  const create = (body: CreateProjectRequest) => {
    if (client.isMutating({ mutationKey: keys.create }) === 0) mutate(body);
  };
  return { create, isPending: last?.isPending ?? false, error: last?.error ?? null, project: last?.project };
}
