import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { beforeEach, expect, test, vi } from "vitest";
import { fakeTheme } from "../testing";
import { Markdown } from "./Markdown";

// Diagram.test.tsx has the tests with the real one.
const mermaid = vi.hoisted(() => ({ initialize: vi.fn(), render: vi.fn() }));
vi.mock("mermaid", () => ({ default: mermaid }));

let setTheme: ReturnType<typeof fakeTheme>;

beforeEach(() => {
  setTheme = fakeTheme();
  mermaid.initialize.mockClear();
  mermaid.render.mockReset().mockImplementation(async (_id: string, source: string) => {
    if (source.includes("broken")) throw new Error("Parse error on line 2");
    return { svg: `<svg viewBox="0 0 2000 300" style="max-width: 2000px" width="100%"><text>${source}</text></svg>` };
  });
});

const show = (text: string, props: Omit<Parameters<typeof Markdown>[0], "text"> = {}) =>
  render(
    <MemoryRouter>
      <Markdown text={text} {...props} />
    </MemoryRouter>,
  );

const diagram = (source: string) => `\`\`\`mermaid\n${source}\n\`\`\`\n`;

test("renders tables and highlighted code", () => {
  const { container } = show("| A | B |\n|---|---|\n| 1 | 2 |\n\n```go\nfunc main() {}\n```\n");
  expect(screen.getByRole("cell", { name: "2" })).toBeInTheDocument();
  expect(container.querySelector(".hljs-keyword")).toHaveTextContent("func");
  expect(mermaid.render).not.toHaveBeenCalled();
});

test("an unknown language is shown as it is", () => {
  show("```nonsense\nx = 1\n```");
  expect(screen.getByText("x = 1")).toBeInTheDocument();
});

test("nothing in a document runs or loads", () => {
  const { container } = show(
    '<script>window.x = 1</script>\n\n<img src="https://evil.example/a.png" onerror="x">\n\n' +
      "![a chart](https://evil.example/b.png)\n\n[click](javascript:alert(1))\n\n[data](data:text/html,x)",
  );
  expect(container.querySelector("script, img, iframe, [onerror]")).toBeNull();
  expect(screen.getByText(/Image not shown: a chart/)).toBeInTheDocument();
  for (const name of ["click", "data"]) expect(screen.getByText(name).getAttribute("href")).toBeFalsy();
});

test("links", () => {
  show("# Data model\n\n[web](https://example.com) [module](b.md) [other](c.md) [section](#data-model)", {
    resolve: (href) => (href === "b.md" ? "/b" : undefined),
  });
  expect(screen.getByRole("link", { name: "web" })).toHaveAttribute("target", "_blank");
  expect(screen.getByRole("link", { name: "web" })).toHaveAttribute("rel", "noreferrer");
  expect(screen.getByRole("link", { name: "module" })).toHaveAttribute("href", "/b");
  expect(screen.getByRole("link", { name: "module" })).not.toHaveAttribute("target");
  const section = screen.getByRole("link", { name: "section" }).getAttribute("href")!;
  expect(document.querySelector(section)).toHaveTextContent("Data model");
});

test("draws diagrams in strict mode and at their natural size", async () => {
  const { container } = show(diagram("graph LR"));
  await waitFor(() => expect(container.querySelector("svg")).toBeInTheDocument());
  expect(mermaid.initialize).toHaveBeenCalledWith(expect.objectContaining({ securityLevel: "strict", theme: "neutral" }));
  expect(container.querySelector("svg")).toHaveAttribute("width", "2000");
  expect(container.querySelector("svg")!.style.maxWidth).toBe("");

  fireEvent.click(screen.getByRole("button", { name: "Show the source" }));
  expect(container.querySelector("svg")).toBeNull();
  expect(container.querySelector("code")).toHaveTextContent("graph LR");
  fireEvent.click(screen.getByRole("button", { name: "Show the diagram" }));
  expect(container.querySelector("svg")).toBeInTheDocument();
});

test("follows the theme", async () => {
  show(diagram("graph LR"));
  await waitFor(() => expect(mermaid.render).toHaveBeenCalledTimes(1));
  setTheme("dark");
  await waitFor(() => expect(mermaid.render).toHaveBeenCalledTimes(2));
  expect(mermaid.initialize).toHaveBeenLastCalledWith(expect.objectContaining({ theme: "dark" }));
});

test("a broken diagram shows its source and error beside a working one", async () => {
  const comment = vi.fn();
  const { container } = show(`Before\n\n${diagram("graph TD\nbroken")}\n${diagram("graph LR")}\nAfter`, { onDiagramError: comment });
  expect(await screen.findByText("Parse error on line 2")).toBeInTheDocument();
  expect(container.querySelector("code")).toHaveTextContent("graph TD broken");
  await waitFor(() => expect(container.querySelectorAll("svg")).toHaveLength(1));
  expect(screen.getByText("After")).toBeInTheDocument();
  fireEvent.click(screen.getByRole("button", { name: "Comment on this" }));
  expect(comment).toHaveBeenCalledWith('The diagram that starts with "graph TD" can\'t be drawn:\nParse error on line 2');
});

test.each([
  "Failed to fetch dynamically imported module: http://127.0.0.1:8090/assets/flowDiagram-1a.js",
  "error loading dynamically imported module: http://127.0.0.1:8090/assets/flowDiagram-1a.js",
  "Importing a module script failed.",
])("a page from before an update asks for a reload: %s", async (message) => {
  mermaid.render.mockRejectedValue(new TypeError(message));
  show(diagram("graph LR"), { onDiagramError: vi.fn() });
  expect(await screen.findByRole("button", { name: "Reload" })).toBeInTheDocument();
  expect(screen.getByText("graph LR")).toBeInTheDocument();
  expect(screen.queryByText(/can't be drawn/)).toBeNull();
  expect(screen.queryByRole("button", { name: "Comment on this" })).toBeNull();
});

test("without a review, a broken diagram can't be commented on", async () => {
  show(diagram("broken"));
  await screen.findByText("Parse error on line 2");
  expect(screen.queryByRole("button", { name: "Comment on this" })).not.toBeInTheDocument();
});

test("a link to a heading in another document opens it there", async () => {
  const scrolled = vi.spyOn(Element.prototype, "scrollIntoView");
  const text = "[there](b.md#the-end)\n\n# The end\n";
  render(
    <MemoryRouter>
      <Markdown text="# The end" />
      <Markdown id="doc" text={text} resolve={() => "/design?document=b.md"} />
    </MemoryRouter>,
  );
  const link = screen.getByRole("link", { name: "there" });
  expect(link).toHaveAttribute("href", "/design?document=b.md#doc-h-the-end");
  expect(scrolled).not.toHaveBeenCalled();
  fireEvent.click(link);
  await waitFor(() => expect(scrolled.mock.contexts).toEqual([screen.getAllByRole("heading", { name: "The end" })[1]]));
  scrolled.mockRestore();
});

test("footnotes lead to their text and back", () => {
  const { container } = show("# FN-1\n\n# N-FN-1\n\nFast[^1].\n\n[^1]: Measured.\n");
  const [there, back] = screen.getAllByRole("link");
  const target = (link: HTMLElement) => container.querySelector(link.getAttribute("href")!);
  expect(target(there!)).toHaveTextContent("Measured.");
  expect(target(back!)).toBe(there);
});

test("a drawing stays when only the callbacks change", async () => {
  const page = (onDiagramError: () => void) => (
    <MemoryRouter>
      <Markdown text={diagram("graph LR")} resolve={() => undefined} onDiagramError={onDiagramError} />
    </MemoryRouter>
  );
  const { container, rerender } = render(page(() => {}));
  await waitFor(() => expect(container.querySelector("svg")).not.toBeNull());
  const drawing = container.querySelector("svg");
  rerender(page(() => {})); // as with each key while writing a comment
  expect(container.querySelector("svg")).toBe(drawing);
  expect(mermaid.render).toHaveBeenCalledTimes(1);
});

test("opens full screen with zoom", async () => {
  show(diagram("graph LR"));
  fireEvent.click(await screen.findByRole("button", { name: "Full screen" }));
  expect(screen.getByRole("dialog")).toBeInTheDocument();
  expect(screen.getByText("100%")).toBeInTheDocument();
  fireEvent.click(screen.getByRole("button", { name: "Zoom in" }));
  expect(screen.getByText("150%")).toBeInTheDocument();
  for (let i = 0; i < 4; i++) fireEvent.click(screen.getByRole("button", { name: "Zoom out" }));
  expect(screen.getByText("25%")).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Zoom out" })).toBeDisabled();
  fireEvent.click(screen.getByRole("button", { name: "Close" }));
  expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
});
