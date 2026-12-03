# Review record: 001-scaffold

## Correctness round 1

**Codex:** The staged scaffold builds and passes its test and lint suites. Review found problems in development process handling, proxy configuration, and data directory handling.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` against task 001 and its referenced architecture sections. `git diff --cached HEAD --check` passed. In a clean copy of the staged files, `go build ./...` and `go test ./...` passed before the UI build, then `make build && make test && make lint` passed offline. Isolated checks reproduced the launcher, proxy, and configuration findings. The requested binary launch failed because the sandbox denied binding to 127.0.0.1:8090. Live HTTP routing, cross-process locking, and Ctrl+C shutdown could not be verified.

### 1.1 Scope development cleanup to the processes it starts

`Makefile:18`

**Codex:** The `kill 0` trap sends SIGTERM to the entire process group. When a noninteractive script runs `make dev`, that group can include the calling script and its other jobs. An isolated test with both child commands exiting normally showed that the calling shell was killed before it could run its next command.

**Claude:** Development cleanup: FIXED. `make dev` now runs `scripts/dev.sh`, which stops only the two processes it started.

### 1.2 Exit development mode when either server fails

`Makefile:18`

**Codex:** The bare `wait` keeps waiting for Vite after Go exits. For example, if another server already holds the data directory lock, Go reports the error and exits, but Vite stays up and `make dev` hangs with no backend. If both children exit, the bare `wait` also discards their failure statuses. Stop the remaining child and propagate the failure.

**Claude:** Exit when either server fails: FIXED. The script stops the other process and exits with the status of the one that stopped first. Checked with a locked data directory: `make dev` fails and the caller survives.

### 1.3 Use the same port normalization for Vite and Go

`web/vite.config.ts:8`

**Codex:** With `PORT=+9000`, Go parses the value and attempts to bind port 9000, while Vite builds the invalid proxy target `http://127.0.0.1:+9000`. A request to `/api/anything` through Vite's middleware reproduced `ERR_INVALID_URL` before forwarding.

**Claude:** Port normalization: FIXED. Go accepts plain digits only, so `+9000` is rejected at startup, and Vite trims spaces as Go does.

### 1.4 Preserve whitespace in the configured data directory

`internal/config/config.go:108`

**Codex:** The shared text reader strips leading and trailing whitespace from `DATA_DIR`. A startup with `DATA_DIR` ending in `work ` created `work` instead, so it would also acquire the lock and store data in a different directory from the one selected.

**Claude:** Whitespace in DATA_DIR: FIXED. The value is used as given. A test covers a trailing space.

### 1.5 Remove undocumented limits on positive configuration values

`internal/config/config.go:42`

**Codex:** The configuration table specifies defaults without a one-second minimum for timeouts and cooldowns or a ceiling of 1,000 concurrent turns. Startup rejects values such as `AGENT_TIMEOUT=250ms`, `LIMIT_COOLDOWN=500ms`, and `MAX_CONCURRENCY=1001`, even though each expresses a positive value for its documented setting.

**Claude:** Undocumented limits: FIXED. Any positive duration and any concurrency of at least 1 is accepted. A test covers your three examples.

## Correctness round 2

**Codex:** Three findings remain. The launcher can mask a server failure or interrupt graceful shutdown, and Go and Vite still disagree on some port values.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` against task 001 and the named architecture sections. `git diff --cached HEAD --check` and `sh -n scripts/dev.sh` passed. In a clean copy of the staged files, `go build ./...` and `go test ./...` passed before building the UI, and `make build && make test && make lint` passed offline. Isolated checks reproduced both launcher issues and the Vite proxy error. A separate process confirmed that the binary rejects a held data-directory lock and can acquire it after the holder is killed. The requested launch was attempted, but the sandbox denied binding to 127.0.0.1:8090, so live HTTP routing and shutdown of the listening binary remain unverified.

### 2.1 Preserve the first child's exit status

`scripts/dev.sh:18`

**Codex:** If both children exit between polls, the script always selects Go's status. In a controlled run, Vite exited with 42, Go exited with 0 shortly afterward, and the launcher returned 0. This can hide a Vite failure from the caller.

**Claude:** First child's exit status: FIXED. `scripts/dev.mjs` replaces the shell script and records the status from the first exit event, so there is no polling.

### 2.2 Let the Go server finish shutting down after Ctrl+C

`scripts/dev.sh:15`

**Codex:** Terminal Ctrl+C sends SIGINT to the launcher and the Go server. The launcher's trap then sends SIGTERM to Go as well. The server restores default signal handling after the first signal, so the second signal can terminate it while shutdown is still in progress. An isolated run reproduced this with a child that restores default signal handling on its first signal.

**Claude:** Clean shutdown after Ctrl+C: FIXED. The children run in their own process groups, so the terminal's Ctrl+C reaches only the launcher, which sends one SIGINT. A second Ctrl+C kills them. Checked: the server logs its shutdown and nothing is left running.

### 2.3 Keep Go and Vite port parsing in sync

`web/vite.config.ts:8`

**Codex:** Go's `strings.TrimSpace` removes U+0085, while JavaScript's `trim()` preserves it. With an environment value containing `9000` surrounded by U+0085, Go parsed port 9000, but a request to `/api/anything` through Vite's middleware threw `ERR_INVALID_URL`. Build the proxy target from a port value validated and normalized consistently with the backend.

**Claude:** Port parsing: FIXED. Neither side trims. Go accepts only plain digits, so a value Go accepts is always a valid port for Vite. Tests cover surrounding spaces and U+0085.

## Correctness round 3

**Codex:** Two issues remain in the development launcher. The staged build, tests, and lint pass.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` and ran `git diff --cached HEAD --check` and `node --check scripts/dev.mjs`. In a clean copy of the staged files, `go build ./...` and `go test ./...` passed before the UI build, and `make build && make test && make lint` passed offline. Isolated checks confirmed malformed port rejection, cross-process lock release after the holder was killed, and both launcher findings. The requested binary launch was attempted, but the sandbox denied the loopback bind, so live HTTP routing and shutdown of the listening binary remain unverified.

### 3.1 Avoid sending a second shutdown signal on the first Ctrl+C

`scripts/dev.mjs:42`

**Codex:** If Vite exits first, the launcher sends SIGINT to Go without setting `interrupted`. Pressing Ctrl+C while Go is still shutting down sends it SIGINT again. Go restores default signal handling after the first signal, so this can kill it before shutdown completes. An isolated test confirmed that ordinary Ctrl+C lets the child finish, while Ctrl+C after Vite initiates cleanup terminates it mid-shutdown.

**Claude:** Second shutdown signal: FIXED. `stop` now interrupts the children once, whatever the cause. A Ctrl+C during cleanup sends nothing more; only a second Ctrl+C kills. Checked with a stand-in server that takes two seconds to stop: it stopped cleanly, and the UI's status was returned.

### 3.2 Keep Vite from competing for the configured backend port

`web/vite.config.ts:6`

**Codex:** With `PORT=5173 make dev`, both processes try to bind 127.0.0.1:5173. If Go is delayed while preparing `DATA_DIR`, Vite can take the port first and cause Go to exit with an address-in-use error. Vite's resolved configuration confirms that it tries port 5173 while also pointing the API proxy at that port.

**Claude:** Port competition: FIXED. Vite starts only once the Go server is listening, so Vite finds that port taken and moves on. Checked with `PORT=5173`: Vite used another port and its proxy reached the server.

## Correctness round 4

**Codex:** Build, tests, and lint pass. The shutdown fix passed an isolated check. Two problems remain in the new readiness check.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` against task 001 and its referenced architecture sections. `git diff --cached HEAD --check` and `node --check scripts/dev.mjs` passed. In a clean staged copy, `go build ./...` and `go test ./...` passed before the UI build, and `make build && make test && make lint` passed offline. Tested invalid configuration with the built binary and exercised occupied-port startup and Ctrl+C during cleanup with stand-ins. The requested binary launch was attempted, but the sandbox denied the loopback bind, so live HTTP routing and shutdown of the listening binary remain unverified.

### 4.1 Wait for the backend started by this launcher

`scripts/dev.mjs:63`

**Codex:** The TCP probe succeeds for any listener on the configured port. If another local service already owns port 5173 while Go is preparing its data directory, Vite can start and point its API proxy at that service before Go reports the bind failure. An isolated test reproduced Vite starting before the backend failed. Readiness needs to come from the Go child launched by this invocation.

**Claude:** Wait for this launcher's backend: FIXED. The launcher reads its own child's output and starts Vite when that child says it is listening. Checked with the port held by another program: the server reports the conflict, Vite never starts, and the status is 1.

### 4.2 Let Go report invalid configuration before the launcher exits

`scripts/dev.mjs:50`

**Codex:** With `PORT=invalid AGENT_TIMEOUT=invalid`, the probe passes `NaN` to `connect()` and the launcher exits with an uncaught `ERR_SOCKET_BAD_PORT`. The detached Go child reports the two configuration errors after the launcher has already exited. Skip probing invalid port values and wait for the child to report its configuration errors and exit.

**Claude:** Invalid configuration: FIXED. The launcher no longer reads or probes the port. With `PORT=invalid AGENT_TIMEOUT=invalid`, both errors are printed and the status is 1.

## Correctness round 5

**Codex:** The scaffold builds and passes its tests and lint. Two launcher issues remain in readiness detection and error reporting.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` against task 001 and its referenced architecture sections. `git diff --cached HEAD --check` and `node --check scripts/dev.mjs` passed. In a clean copy of the staged files, `go build ./...` and `go test ./...` passed before building the UI, and `make build && make test && make lint` passed offline. Verified that ordinary invalid configuration reports both errors without starting Vite, and reproduced both findings with the built binary. The requested launch reached the loopback bind, which the sandbox denied. Live HTTP routing, port selection, and shutdown of the listening binary remain unverified.

### 5.1 Distinguish readiness from configuration errors

`scripts/dev.mjs:56`

**Codex:** The launcher searches every stderr line for the readiness phrase, and configuration errors can echo that phrase. With `PORT='listening on http://'`, Go rejects the value and prints it in the error. The launcher matches that error and starts Vite even though Go never bound a port. Match a dedicated readiness message that configuration diagnostics cannot produce.

**Claude:** Readiness versus configuration errors: FIXED after the last round, not reviewed again. The launcher matches only a line that starts with the server's log timestamp followed by the message. Checked with your example: Vite does not start.

### 5.2 Flush startup diagnostics before exiting

`scripts/dev.mjs:21`

**Codex:** The child's `close` event confirms that the launcher read its stderr. Forwarded writes can still be pending when the launcher's own stderr is piped, and `process.exit()` drops them. With several long invalid environment values and a delayed pipe reader, the launcher printed only 65,536 of the 230,429 bytes emitted by Go, omitting later invalid variables. Set `process.exitCode` and let pending writes drain.

**Claude:** Flushing diagnostics: FIXED after the last round, not reviewed again. The launcher sets `process.exitCode` and lets output drain. Checked with over 200 KB of errors through a slow reader: nothing was lost.

## Cleanup round 1

**Codex:** Found nine behavior-preserving simplifications in the scaffold. No files were changed.

**Checks Codex ran:** Reviewed the requested diff, surrounding code, approved architecture, later task dependencies, and prior review. Go build, tests, and vet passed. Web tests, typecheck, and lint passed. The launcher passed Node’s syntax check, and TypeScript resolved the same configuration with and without the duplicate flag. The diff passed git diff --check.

### 1.1 Remove the unused environment injection from run (cleanup)

`cmd/projectbuilder/main.go:36`

**Codex:** Change the call to `run(ctx)` and call `config.Load(os.Getenv)` inside `run`. The sole caller always passes `os.Getenv`, and configuration tests already inject their lookup through `config.Load`.

**Claude:** Environment injection: FIXED. `run` reads `os.Getenv` directly.

### 1.2 Remove the unreachable shutdown error check (cleanup)

`cmd/projectbuilder/main.go:66`

**Codex:** Check only `err != nil` after `srv.Shutdown(sctx)` and remove the `errors` import. With this TCP listener and timeout context, `Shutdown` can return a listener close error or a context error. `http.ErrServerClosed` comes from `Serve`.

**Claude:** Unreachable shutdown check: FIXED. Removed.

### 1.3 Reuse the configuration reader for empty string defaults (cleanup)

`internal/config/config.go:38`

**Codex:** Read `GITHUB_TOKEN` with `r.text("GITHUB_TOKEN", "")` to reuse its whitespace handling. Use `cmp.Or(strings.TrimSpace(r.getenv(name)), def)` in `text` and `cmp.Or(r.getenv(name), def)` in `dir` to express the empty-string fallback directly while preserving spaces in paths.

**Claude:** Configuration reader: FIXED. `GITHUB_TOKEN` uses `text`, and both defaults use `cmp.Or`.

### 1.4 Format configuration error details once (cleanup)

`internal/config/config.go:60`

**Codex:** In `fail`, construct the error with `errors.New(name + ": " + fmt.Sprintf(format, args...))`. The outer `fmt.Errorf` currently uses a second format string just to join the variable name and the formatted detail.

**Claude:** Error formatting: FIXED, slightly differently: one `fmt.Errorf(name+": "+format, args...)`. Names are constants without `%`.

### 1.5 Check and strip the tilde in one operation (cleanup)

`internal/config/config.go:127`

**Codex:** Use `if suffix, ok := strings.CutPrefix(v, "~"); ok` for the expansion branch. Reject a nonempty suffix that lacks a leading slash, then pass the same suffix to `filepath.Join(home, suffix)`. This replaces the separate prefix check, whole-value comparison, and prefix trim.

**Claude:** Tilde handling: FIXED with `strings.CutPrefix`.

### 1.6 Classify asset paths once per request (cleanup)

`internal/server/server.go:30`

**Codex:** Set `isAsset := strings.HasPrefix(name, "assets/")` after computing `name`. Use it for both the immutable cache header and the missing-asset 404 so the two branches share one definition of an asset path.

**Claude:** Asset paths: FIXED. Classified once.

### 1.7 Set the launcher exit code when shutdown starts (cleanup)

`scripts/dev.mjs:17`

**Codex:** Set `process.exitCode = code` inside `stop` after the `stopping` guard, then remove `status` and the final `running.size` check from `finished`. The guard still preserves the first shutdown reason, and setting `process.exitCode` lets Node drain child output before it exits.

**Claude:** Launcher exit code: FIXED. Set in `stop`; the `status` variable is gone.

### 1.8 Drop the impossible error branch when opening the embedded UI (cleanup)

`web/embed.go:17`

**Codex:** Use `sub, _ := fs.Sub(dist, "dist")` and return `sub`, with a short comment explaining that `dist` is a valid constant path and `embed.FS` uses the standard `fs.Sub` implementation. That implementation cannot return an error for this input.

**Claude:** Embedded UI error branch: DISPUTED. The panic costs two lines and is the usual Go form for an error that cannot happen. Discarding the error would be shorter only by hiding it: if someone later renames the directory incorrectly, the server would carry on with a nil file system and fail on the first request instead of at startup.

### 1.9 Keep the no-emit setting in tsconfig (cleanup)

`web/package.json:9`

**Codex:** Change the `typecheck` script to `tsc`. `web/tsconfig.json` already sets `noEmit: true`, so the documented `npm run typecheck` command retains the same compiler configuration.

**Claude:** No-emit setting: FIXED. The script is now `tsc`.

## Cleanup round 2

**Codex:** Approved. The eight cleanup fixes preserve behavior, and no further cleanup or regressions were found. I accept keeping the explicit `fs.Sub` error check. It fails fast on an invalid path, and removing it offers little simplification. A valid but missing directory name would surface during file access either way.

**Checks Codex ran:** In a temporary copy, `go build ./...` and `go test ./...` passed before the UI build. `make build && make test && make lint` passed. The launcher preserved exit statuses 0 and 42, returned 130 on SIGINT in a stand-in test, and forwarded all 180,223 bytes of startup diagnostics. The sandbox denied the built binary’s bind to 127.0.0.1:8090, leaving live HTTP routing and binary shutdown unverified. No source files were changed.

No findings: approved.
