import type { ErrorResponse } from "./types";

/** An error the server reported, or a failure to reach it (status 0). */
export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
    readonly fields: Record<string, string> = {},
  ) {
    super(message);
    this.name = "ApiError";
  }
}

async function send(
  method: string,
  path: string,
  body?: unknown,
  signal: AbortSignal | null = null,
): Promise<Response> {
  let response: Response;
  try {
    response = await fetch(`/api${path}`, {
      method,
      signal,
      ...(body !== undefined && { headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) }),
    });
  } catch {
    throw new ApiError(0, "The server can't be reached. Check that projectbuilder is running.");
  }
  if (response.ok) return response;
  const answer = (await response.json().catch(() => null)) as ErrorResponse | null;
  if (!answer?.error) throw new ApiError(response.status, `The server answered with status ${response.status}.`);
  throw new ApiError(response.status, answer.error.message, answer.error.fields);
}

const readTimeout = 10_000; // ms

/** Reads an answer. One that does not arrive must not hold up later updates. */
async function get<T>(path: string, signal: AbortSignal, read: (response: Response) => Promise<T>): Promise<T> {
  signal.throwIfAborted();
  const request = new AbortController(); // AbortSignal.any is too new for some browsers
  const abort = () => request.abort();
  signal.addEventListener("abort", abort);
  const timer = setTimeout(abort, readTimeout);
  try {
    return await read(await send("GET", path, undefined, request.signal));
  } finally {
    clearTimeout(timer);
    signal.removeEventListener("abort", abort);
  }
}

export function getJSON<T>(path: string, signal: AbortSignal): Promise<T> {
  return get<T>(path, signal, (response) => response.json());
}

export async function sendJSON<T>(method: "POST" | "PATCH", path: string, body: unknown): Promise<T> {
  return (await send(method, path, body)).json();
}

export function getText(path: string, signal: AbortSignal): Promise<string> {
  return get(path, signal, (response) => response.text());
}
