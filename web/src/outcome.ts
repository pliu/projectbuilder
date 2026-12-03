import type { Agents, SourceKind } from "./api/types";

// The same addresses as hosting.GitHub.Match accepts.
const github =
  /^(?:https:\/\/(?:[^/@]*@)?github\.com(?::(?:443)?)?\/|ssh:\/\/(?:[^/@]*@)?(?:github\.com(?::(?:22)?)?|ssh\.github\.com:443)\/|(?:[^/@:\s]+@)?github\.com:\/?)([\w-]+)\/(?!\.{1,2}\/?$|\.git\/?$)([\w.-]+?)(?:\.git)?\/?$/i;

/** Resolves escapes like %2E, which are part of URLs but not of other addresses. */
function unescape(address: string): string {
  try {
    return address.includes("://") ? decodeURIComponent(address) : address;
  } catch {
    return address;
  }
}

/** Says what will happen to the finished work. The server decides it in the same way. */
export function outcome(kind: SourceKind, url: string, agents: Agents): string {
  if (kind === "new") return "The result stays in a local repo.";
  const address = url.trim();
  if (address === "") return "What happens to the result depends on the repo.";
  const repo = github.exec(unescape(address));
  if (!repo) return "The result stays on a new branch in a local copy of the repo.";
  if (Object.values(agents).includes("simulated")) return "Simulated agents: nothing will be pushed.";
  return `Opens a pull request on ${repo[1]}/${repo[2]}.`;
}
