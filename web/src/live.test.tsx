import { act, screen, waitFor } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { FakeEventSource, fakeServer, project, renderApp, summary } from "./testing";

test("changes appear without a reload", async () => {
  const server = fakeServer({ "GET /projects": () => [summary()] });
  renderApp("/");
  expect(await screen.findByText("Working")).toBeInTheDocument();
  const before = server.requests.length;
  server.handlers["GET /projects"] = () => [summary({ run_state: "waiting" }), summary({ id: "p2", name: "Second" })];
  // A burst of events is one refetch.
  for (const id of ["p1", "p1", "p2"]) FakeEventSource.latest.send({ project_id: id, type: "questions_asked" });
  expect(await screen.findByText("Needs your answers")).toBeInTheDocument();
  expect(screen.getByRole("link", { name: "Second" })).toBeInTheDocument();
  expect(server.requests.length).toBe(before + 1);
});

test.each<[string, () => void]>([
  ["a change", () => FakeEventSource.latest.send({ project_id: "p1", type: "questions_asked" })],
  ["a new connection", () => FakeEventSource.latest.open()],
])("%s during the first fetch is not lost", async (_, happen) => {
  let answer: (list: unknown) => void;
  const server = fakeServer({ "GET /projects": () => new Promise((resolve) => (answer = resolve)) });
  renderApp("/");
  server.handlers["GET /projects"] = () => [summary({ run_state: "waiting" })];
  happen();
  await act(() => new Promise((resolve) => setTimeout(resolve, 200)));
  await act(async () => answer!([summary()])); // read before the change
  expect(await screen.findByText("Needs your answers")).toBeInTheDocument();
  expect(server.requests).toHaveLength(2);
});

test("a stream of changes does not keep answers from showing", async () => {
  const slow = (list: unknown) => new Promise((resolve) => setTimeout(() => resolve(list), 350));
  const server = fakeServer({ "GET /projects": () => [summary()] });
  renderApp("/");
  await screen.findByText("Working");
  server.handlers["GET /projects"] = () => slow([summary({ run_state: "waiting" })]);
  const events = setInterval(() => FakeEventSource.latest.send({ project_id: "p1", type: "run_changed" }), 200);
  try {
    expect(await screen.findByText("Needs your answers", {}, { timeout: 1000 })).toBeInTheDocument();
  } finally {
    clearInterval(events);
  }
});

test("only the changed project is refetched", async () => {
  const server = fakeServer({ "GET /projects/p1": () => project() });
  renderApp("/projects/p1");
  await screen.findByRole("heading", { name: "Todo app" });
  FakeEventSource.latest.send({ project_id: "p2", type: "created" });
  await act(() => new Promise((resolve) => setTimeout(resolve, 200)));
  expect(server.requests).toHaveLength(1);
  server.handlers["GET /projects/p1"] = () => project({ name: "Renamed" });
  FakeEventSource.latest.send({ project_id: "p1", type: "run_changed" });
  expect(await screen.findByRole("heading", { name: "Renamed" })).toBeInTheDocument();
});

test("a lost connection is shown, and everything is refetched after it", async () => {
  const server = fakeServer({ "GET /projects": () => [summary()] });
  renderApp("/");
  await screen.findByText("Working");
  const source = FakeEventSource.latest;
  source.open();
  source.fail();
  expect(screen.getByText(/Connection lost/)).toBeInTheDocument();
  server.handlers["GET /projects"] = () => [summary({ run_state: "paused" })];
  source.open();
  expect(await screen.findByText("Paused")).toBeInTheDocument();
  expect(screen.queryByText(/Connection lost/)).not.toBeInTheDocument();
});

test("a request without an answer does not hold up a new connection", async () => {
  const server = fakeServer({ "GET /projects": () => [summary()] });
  renderApp("/");
  await screen.findByText("Working");
  server.handlers["GET /projects"] = () => new Promise(() => {});
  FakeEventSource.latest.send({ project_id: "p1", type: "run_changed" });
  await waitFor(() => expect(server.requests).toHaveLength(2));
  FakeEventSource.latest.fail();
  server.handlers["GET /projects"] = () => [summary({ run_state: "waiting" })];
  FakeEventSource.latest.open();
  expect(await screen.findByText("Needs your answers")).toBeInTheDocument();
});

test("a request without an answer does not hold up later changes", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  const server = fakeServer({ "GET /projects": () => [summary()] });
  renderApp("/");
  await screen.findByText("Working");
  server.handlers["GET /projects"] = () => new Promise(() => {});
  FakeEventSource.latest.send({ project_id: "p1", type: "run_changed" });
  await waitFor(() => expect(server.requests).toHaveLength(2));
  server.handlers["GET /projects"] = () => [summary({ run_state: "waiting" })];
  FakeEventSource.latest.send({ project_id: "p1", type: "questions_asked" });
  await act(() => vi.advanceTimersByTimeAsync(10_500));
  expect(await screen.findByText("Needs your answers")).toBeInTheDocument();
});

test("a connection that the browser gave up is opened again", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  fakeServer({ "GET /projects": () => [summary()] });
  const { unmount } = renderApp("/");
  const source = FakeEventSource.latest;
  source.fail(FakeEventSource.CLOSED);
  act(() => vi.advanceTimersByTime(3000));
  await waitFor(() => expect(FakeEventSource.latest).not.toBe(source));
  unmount();
  expect(FakeEventSource.latest.readyState).toBe(FakeEventSource.CLOSED);
});

test("a hidden tab has no connection, and catches up when it is shown", async () => {
  let hidden = false;
  vi.spyOn(document, "hidden", "get").mockImplementation(() => hidden);
  const show = (shown: boolean) => {
    hidden = !shown;
    act(() => void document.dispatchEvent(new Event("visibilitychange")));
  };
  const server = fakeServer({ "GET /projects": () => [summary()] });
  renderApp("/");
  await screen.findByText("Working");
  const first = FakeEventSource.latest;
  show(false);
  expect(first.readyState).toBe(FakeEventSource.CLOSED);
  server.handlers["GET /projects"] = () => [summary({ run_state: "waiting" })];
  show(true);
  expect(FakeEventSource.latest).not.toBe(first);
  FakeEventSource.latest.open();
  expect(await screen.findByText("Needs your answers")).toBeInTheDocument();
});
