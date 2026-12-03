// Runs the Go server and Vite together. When either stops, stops the other and
// exits with the status of the one that stopped first.
import { spawn } from "node:child_process";
import { createInterface } from "node:readline";
import { fileURLToPath } from "node:url";

const root = fileURLToPath(new URL("..", import.meta.url));
const running = new Set();
let stopping = false;
let status;

// Each child gets its own process group. Ctrl+C then reaches only this script,
// which decides what to pass on.
function start(command, cwd, stderr = "inherit") {
  const child = spawn(command, { cwd, detached: true, stdio: ["ignore", "inherit", stderr] });
  running.add(child);
  const finished = (code) => {
    if (!running.delete(child)) return;
    stop(code);
    // Not process.exit, which would drop output that is still being written.
    if (running.size === 0) process.exitCode = status;
  };
  child.on("error", (err) => {
    console.error(err.message);
    finished(1);
  });
  // "close" comes after the last output has been read, unlike "exit".
  child.on("close", (code) => finished(code ?? 1));
  return child;
}

// Interrupts the children once, however many reasons there are to stop. A
// second interrupt would cut short the Go server's clean shutdown.
function stop(code) {
  if (stopping) return;
  stopping = true;
  status = code;
  for (const child of running) child.kill("SIGINT");
}

let interrupts = 0;
for (const signal of ["SIGINT", "SIGTERM"]) {
  process.on(signal, () => {
    interrupts++;
    stop(130);
    if (interrupts > 1) for (const child of running) child.kill("SIGKILL");
  });
}

// Start Vite once this server, and not some other program on its port, says it
// is listening. Vite moves on from a port that is taken, so the two never
// compete for one.
const server = start(`${root}bin/projectbuilder`, root, "pipe");
let uiStarted = false;
createInterface({ input: server.stderr }).on("line", (line) => {
  console.error(line);
  if (uiStarted || stopping || !/^[\d/]+ [\d:]+ listening on http:/.test(line)) return;
  uiStarted = true;
  start(`${root}web/node_modules/.bin/vite`, `${root}web`);
});
