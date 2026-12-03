import { expect, test } from "vitest";
import { outcome } from "./outcome";

const real = { planner: "claude", implementer: "claude", reviewer: "codex" };

// Most of these are from TestMatch in internal/hosting.
test.each([
  " https://github.com/me/my.repo ",
  "https://github.com/me/my.repo.git",
  "https://GitHub.com/me/my.repo.git/",
  "https://github.com:443/me/my.repo",
  "https://token@github.com/me/my.repo",
  "https://github.com/me/my%2Erepo%2Egit",
  "git@github.com:me/my.repo.git",
  "github.com:me/my.repo",
  "git@github.com:/me/my.repo",
  "ssh://git@github.com/me/my.repo.git",
  "ssh://git@github.com:22/me/my.repo",
  "ssh://github.com/me/my.repo",
  "ssh://git@github.com:/me/my.repo",
  "ssh://git@ssh.github.com:443/me/my.repo.git",
])("%s gets a pull request", (url) => {
  expect(outcome("git", url, real)).toBe("Opens a pull request on me/my.repo.");
  expect(outcome("git", url, { ...real, reviewer: "simulated" })).toBe("Simulated agents: nothing will be pushed.");
});

test.each([
  "/home/me/github.com/me/x",
  "https://github.com/me",
  "https://github.com/me/",
  "https://github.com/me/x/tree/main",
  "https://github.com.example.org/me/x",
  "https://example.org/github.com/me/x",
  "https://github.com@example.org/me/x",
  "https://notgithub.com/me/x",
  "https://github.com:8443/me/x",
  "https://github.com/me/x?y=1",
  "https://github.com/me/x%",
  "https://github.com/me/..",
  "https://github.com/../x",
  "https://github.com/me/.git",
  "git@example.org:github.com/me/x",
  "ssh://git@github.com:2222/me/x",
  "ssh://git@ssh.github.com/me/x",
  "https://ssh.github.com/me/x",
  "http://github.com/me/x",
])("%s stays local", (url) => expect(outcome("git", url, real)).toMatch(/stays on a new branch/));

test("without a repo", () => {
  expect(outcome("new", "https://github.com/me/todo", real)).toBe("The result stays in a local repo.");
  expect(outcome("git", " ", real)).toMatch(/depends on the repo/);
});
