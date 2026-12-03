import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, expect, test } from "vitest";
import { fakeTheme } from "../testing";
import { Diagram } from "./Diagram";

// These tests draw with the bundled Mermaid. jsdom has no layout, so everything has the
// same size.
let setTheme: ReturnType<typeof fakeTheme>;

beforeEach(() => {
  setTheme = fakeTheme();
  const box = { x: 0, y: 0, width: 80, height: 20, top: 0, left: 0, right: 80, bottom: 20 };
  Object.assign(SVGElement.prototype, { getBBox: () => box, getComputedTextLength: () => 80 });
});

async function drawn(source: string) {
  const { container } = render(<Diagram source={source} />);
  await waitFor(() => expect(container.querySelector("svg")).not.toBeNull(), { timeout: 10_000 });
  return container;
}

test.each([
  ["a script in a diagram does not reach the page", ""],
  ["not even if the diagram tries to loosen the rules", '%%{init: {"securityLevel": "loose", "secure": []}}%%'],
])("%s", async (_, init) => {
  const container = await drawn(
    [
      init,
      "sequenceDiagram",
      "  participant A as <script>window.hacked = 1</script><img src=x onerror='window.hacked = 2'>Page",
      '  link A: Click @ javascript:window.hacked=3',
      "  A->>A: <script>window.hacked = 4</script>Hello",
    ].join("\n"),
  );
  expect(container).toHaveTextContent("Hello");
  expect(container.querySelector("script, iframe, [onerror], [onclick]")).toBeNull();
  for (const link of container.querySelectorAll("a")) {
    expect(link.getAttribute("href") ?? link.getAttribute("xlink:href") ?? "").not.toMatch(/^\s*javascript:/i);
  }
  expect(window).not.toHaveProperty("hacked");
}, 20_000);

test("a diagram can't choose its own theme", async () => {
  const styles = async (source: string) =>
    (await drawn(source)).querySelector("style")!.textContent.replace(/diagram\d+/g, "");
  const plain = "sequenceDiagram\n  A->>B: Hello";
  setTheme("dark");
  const expected = await styles(plain);
  expect(await styles(`---\nconfig:\n  theme: forest\n---\n${plain}`)).toBe(expected);
  expect(await styles(`%%{init: {"theme": "forest", "themeVariables": {"textColor": "#f00"}}}%%\n${plain}`)).toBe(expected);
  setTheme("light");
  expect(await styles(plain)).not.toBe(expected);
}, 20_000);

test("a full-screen diagram follows the theme too", async () => {
  await drawn("sequenceDiagram\n  A->>B: Hello");
  fireEvent.click(screen.getByRole("button", { name: "Full screen" }));
  const before = document.querySelector("dialog svg")!.id;
  setTheme("dark");
  await waitFor(() => expect(document.querySelector("dialog svg")!.id).not.toBe(before), { timeout: 10_000 });
  const drawings = [...document.querySelectorAll("svg")];
  expect(drawings).toHaveLength(2);
  for (const drawing of drawings) expect(drawing).toHaveTextContent("Hello");
}, 20_000);
