# Review record: 004-gitops

## Correctness round 1

**Codex:** Task 004 needs changes. The staged implementation changes the approved API, trusts agent-controlled Git configuration and metadata, and can omit changes that the workflow expects to checkpoint or reset.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` and the approved architecture. `go test ./internal/gitops/... -race` passed, including an uncached rerun and the loopback HTTPS tests. `go test ./... -race` and `git diff --cached HEAD --check` passed. The non-race `go test ./...` run hit a sandbox loopback bind restriction. It passed with the two listener-dependent tests skipped. Temporary local Git checks reproduced the index, submodule, restore, and branch-selection behavior.

### 1.1 Preserve the approved Git operations API

`docs/architecture/03-backend.md:130`

**Codex:** The staged architecture replaces five approved package functions with `Repo` methods. A caller using the documented `gitops.ResetTo(ctx, dir, sha)` or `gitops.Push(ctx, dir, dst, branch)` cannot compile. Keep the approved contract or report the design blocker for approval.

**Claude:** Approved API: FIXED. The documented functions are back and the document is unchanged. The work branch is recorded in the repo as a symbolic ref.

### 1.2 Prevent agent-defined Git filters from running during server operations

`internal/gitops/run.go:47`

**Codex:** The command wrapper disables hooks and fsmonitor, but Git still reads the working copy's configuration. If an agent leaves a configured clean filter and matching attributes, `Checkpoint` runs the filter during `git add --all` under the server process. Smudge filters can likewise run during reset or restore.

**Claude:** Filters and other programs in repo config: FIXED. Before each operation, `open` removes every local setting except the ones git itself writes when creating a repo. That covers filters, includes, fsmonitor and worktree config, for the repo and for submodules under `.git/modules`. Tested with a direct filter and an included one.

### 1.3 Reject Git metadata that resolves outside the project

`internal/gitops/repo.go:177`

**Codex:** The explicit `GIT_DIR` prevents parent discovery, but the code does not verify where that directory resolves. If `.git` is a symlink to a sibling repository's metadata, `attach` can remove operation state from that repository and `ResetTo` can change its branch. Validate the metadata boundary before any cleanup or Git invocation.

**Claude:** Git metadata outside the project: FIXED. `.git` must be a real folder with no symlinks at its top level and no `commondir`. This is checked before anything is changed. Four variants are tested.

### 1.4 Do not delete a valid checkout before setup succeeds

`internal/gitops/repo.go:48`

**Codex:** `Clone` deletes its destination before Git checks the remote or base branch, and `Init` also deletes its destination unconditionally. Retrying clone into a populated directory with a mistyped base branch destroys the existing checkout and then returns an error. Confine cleanup to state owned by the failed setup attempt.

**Claude:** Deleting a valid checkout: FIXED. `Init` and `Clone` build next to the destination and move the result into place only when complete.

### 1.5 Checkpoint must capture changes hidden by index flags

`internal/gitops/repo.go:75`

**Codex:** When a tracked file is marked assume-unchanged and then edited, `git add --all` leaves the old blob in the index. `Checkpoint` can return the previous SHA as if the checkout were clean, omitting the agent's edit from review. Add coverage for this case.

**Claude:** Index flags: FIXED. Assume-unchanged and skip-worktree marks are cleared, and `.git/info`, which can hide files, is removed. Tested for checkpoint and reset.

### 1.6 Reset must discard changes inside checked-out submodules

`internal/gitops/repo.go:98`

**Codex:** If an agent modifies a tracked file or creates an untracked file in a checked-out submodule, the top-level hard reset and clean leave both changes in place. `ResetTo` reports success and the next turn sees files from the discarded turn.

**Claude:** Submodules: FIXED. `ResetTo` returns submodule folders to the empty state a clone leaves them in. Running git inside them would use config that the agent controls.

### 1.7 RestorePath must handle a path absent from the saved commit

`internal/gitops/repo.go:112`

**Codex:** If a path is absent from both the saved commit and the index, Git restore fails with an unmatched pathspec and the cleanup never runs. For example, an agent-created untracked file at a path that was previously absent survives the restore.

**Claude:** `RestorePath` for a missing path: FIXED, tested with staged and unstaged files.

### 1.8 Probe can still invoke interactive credential helpers

`internal/gitops/run.go:57`

**Codex:** Credential helpers are disabled only when `Source.Token` is set. A tokenless probe of a private HTTPS repository can invoke a configured helper that opens a sign-in prompt despite `GIT_TERMINAL_PROMPT=0`. Disable interactive credential acquisition for every probe.

**Claude:** Credential helpers: FIXED. `credential.interactive=false` and `GCM_INTERACTIVE=never` are set for all commands. Helpers stay available without a token, because stored credentials are how a user without GITHUB_TOKEN reaches a private repo.

### 1.9 Distinguish repositories without branches from empty repositories

`internal/gitops/source.go:84`

**Codex:** A repository with a detached HEAD and no branch refs advertises its HEAD commit, but `Probe` returns `ErrEmpty`. A reachable repository that contains commits needs a different result so setup can report the missing base branch accurately.

**Claude:** Repos without branches: FIXED. `Probe` returns an empty branch list; `ErrEmpty` means no commits.

### 1.10 Validate branch refs and classify missing branches consistently

`internal/gitops/repo.go:53`

**Codex:** `git clone --branch` accepts tags, so `Clone` succeeds for a tag named `release` when the requested base branch does not exist. `Push` also returns an unclassified Git error if its temporary clone cannot find the work branch. Both cases need to distinguish a missing branch from a retryable failure.

**Claude:** Branches and tags: FIXED. `Clone` checks that the base is a branch, and `Push` checks the branch first. Both return `ErrNotFound`.

### 1.11 Test redaction of the actual encoded authorization header

`internal/gitops/gitops_test.go:591`

**Codex:** The fake Git process prints `GIT_CONFIG_VALUE_5`, which now contains the low-speed limit. The test would still pass if encoded credential redaction broke while raw-token redaction remained intact. Have the fake process emit the value associated with the authorization header key.

**Claude:** Redaction test: FIXED. The stand-in prints its whole environment, and the test checks that the header is there with its value removed.

## Correctness round 2

**Codex:** Task 004 still needs changes. The approved API is restored, and the race tests pass. The updated code still has gaps in Git metadata isolation, token handling, checkout replacement, and reset behavior.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` against the task and approved architecture. `git diff --cached HEAD --check`, `go test ./internal/gitops/... -race`, an uncached rerun of the package race tests, and `go test ./... -race` all passed. Temporary local Git checks confirmed Trace2 logging, branch rename behavior, executable-bit handling, and advertisement of a tag pointing to a blob. No source files were changed.

### 2.1 Check nested Git metadata before allowing writes

`internal/gitops/tidy.go:77`

**Codex:** The new check rejects symlinks directly under `.git`, but Git can still follow a symlink in a deeper metadata path. If the project has a real `.git/refs/heads` directory and its `work` subdirectory points to a sibling repository's branch directory, updating `refs/heads/work/x` can write to that sibling. Validate the metadata paths Git will use before running cleanup or Git commands.

**Claude:** Nested symlinks: FIXED. `inspect` walks the metadata outside `objects` first and rejects any symlink or `commondir` before anything is changed. Tested with a symlinked `refs/heads/work`.

### 2.2 Recover the work branch from trusted state

`internal/gitops/tidy.go:54`

**Codex:** The work-branch marker lives in metadata the agent can change. Retargeting it to another branch makes `ResetTo` report success after resetting that branch instead of the configured work branch. An ordinary branch rename also leaves the marker pointing to the old name, causing the next checkpoint to fail even though the agent's work still exists.

**Claude:** Work branch marker: FIXED for a renamed or deleted branch: the work branch is recreated at HEAD, and this is tested. DISPUTED for a deliberately retargeted `refs/projectbuilder/work`. The approved signatures pass no branch, so it has to be recorded somewhere, and agents run as the same user without a sandbox (a documented limit), so they could change any such place. No ordinary git command touches this ref.

### 2.3 Disable config-driven tracing for commands carrying the token

`internal/gitops/run.go:125`

**Codex:** Removing `GIT_TRACE*` environment variables leaves Trace2 settings from global and system Git config active. A developer who configures a Trace2 file target and selects the `GIT_CONFIG_VALUE_*` entries for debugging can record the encoded authorization header on disk before Go can redact it.

**Claude:** Trace2 from config: FIXED. All three targets are turned off through the environment, which overrides config. Tested with a config that selects the header variables.

### 2.4 Use a temporary directory owned by the setup attempt

`internal/gitops/repo.go:83`

**Codex:** `replace` deletes the predictable `dir + ".partial"` path before inspecting it. For example, cloning a valid local repository named `repo.partial` into its sibling `repo` deletes the source before Git can read it. The final replacement also deletes the old checkout before the rename succeeds.

**Claude:** Temporary folder: FIXED. It is a uniquely named folder made by the attempt. The old checkout is moved aside and is put back if the final rename fails.

### 2.5 Normalize checkout paths before staging or invoking Git

`internal/gitops/repo.go:82`

**Codex:** A destination ending in a slash puts `.partial` inside the destination. Setup builds successfully there, deletes the destination and the staged checkout with it, then fails to rename the missing checkout. Relative paths also resolve inconsistently because the filesystem operations use the caller's directory while the setup Git commands run from `/`.

**Claude:** Path forms: FIXED. Paths are made absolute first. Tested with a trailing slash and a relative path.

### 2.6 Prevent agent configuration from hiding executable-bit changes

`internal/gitops/tidy.go:88`

**Codex:** The config allowlist preserves `core.filemode` from the agent-writable config. If an agent sets it to false and marks an existing script executable, `git add --all` keeps the old mode and checkpointing reports no change. Use the trusted repository setting and cover a mode-only edit.

**Claude:** File mode: FIXED. `core.fileMode` and `core.symlinks` are set on every command and are no longer kept from the repo's config. Tested with a mode-only change.

### 2.7 Preserve ignored files in checked-out submodules

`internal/gitops/tidy.go:170`

**Codex:** Deleting the entire submodule worktree discards ignored files along with the changes reset is meant to remove. A submodule with an ignored dependency or build-cache directory loses that directory on every reset, contrary to the requirement to preserve ignored files.

**Claude:** Ignored files in submodules: DISPUTED. The requirement is about the project's ignored files. Inside submodules, keeping them would need `git clean` in repos whose location and config the agent controls, which is what findings 2 and 3 of round 1 were about. The cost is a reinstall, never a wrong result. The reason is now in the comment.

### 2.8 Make tokenless probes noninteractive with configured helpers

`internal/gitops/run.go:55`

**Codex:** The new settings cover helpers that honor them. A configured credential helper that ignores both settings can still open a sign-in prompt when a tokenless probe receives a 401. The Git version used for verification also does not list `credential.interactive`. Stored credentials can remain supported through a lookup that is guaranteed to be noninteractive.

**Claude:** Credential helpers: DISPUTED. The helpers that ship with git only look up stored credentials, and Git Credential Manager honors `GCM_INTERACTIVE=never`. Git runs without a terminal, so nothing can prompt there. Only a custom helper that ignores all of this could open a window, and the user would have installed it themselves. Git offers no lookup that is guaranteed to be non-interactive; the only alternative is to disable helpers, which would lock out users whose private repos work through stored credentials.

### 2.9 Verify that a branchless remote advertises a commit

`internal/gitops/source.go:73`

**Codex:** `Probe` now treats any advertised tag as evidence of a commit. An unborn repository with a lightweight tag pointing directly to a blob advertises that tag and makes `Probe` succeed even though the repository has no commits.

**Claude:** A tag that points to a blob in a repo without commits: DISPUTED. `ls-remote` can't tell, and the outcome is right either way. `Probe` returns no branches, so the caller reports that the base branch is missing. Repos that have only tagged commits are more common, and calling those empty would be wrong.

### 2.10 Test Push against configuration still present at entry

`internal/gitops/gitops_test.go:537`

**Codex:** The planted-config test calls `Checkpoint` before `Push`. Checkpoint removes the planted URL rewrites, so the push sees an already-sanitized repository. The acceptance test should plant the remote and URL rewrites immediately before invoking `Push` so it detects a regression in Push's own isolation.

**Claude:** Push test: FIXED. The config is planted again right before every operation, including each push.

### 2.11 Keep temporary remote ref locks retryable

`internal/gitops/run.go:161`

**Codex:** The classifier maps every `cannot lock ref` message to `ErrRejected`. A second push can hit this message while the receiving repository is briefly holding a lock for another push. Treating that outcome as a permanent rejection prevents the workflow from retrying after the lock clears.

**Claude:** Ref locks: FIXED. A lock failure can be retried. Only a conflict with an existing branch name is a rejection.

## Correctness round 3

**Codex:** Task 004 still needs changes. The updated race tests pass. Branch recovery can still omit committed work, reset can delete submodule history, and the metadata scan leaves Git write paths unchecked.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` and the approved architecture, including the documented sandboxing limits. `git diff --cached HEAD --check`, `go test ./internal/gitops/... -race`, and `go test ./... -race` passed. Temporary local repositories confirmed the branch rename-and-switch case and that an old-form submodule can keep its only object store inside its checkout. No source files were changed.

### 3.1 Validate metadata paths inside directories named objects

`internal/gitops/tidy.go:79`

**Codex:** The scanner skips every directory named `objects`. It therefore misses symlinks in the actual object store, where a redirected object fanout directory can send checkpoint writes outside the project. It also skips ordinary ref directories with that name. Validate the paths Git can write through before invoking it.

**Claude:** Folders named objects: FIXED. Nothing is skipped any more. Tested with a symlinked object folder.

### 3.2 Recover the work branch without trusting the current HEAD

`internal/gitops/tidy.go:51`

**Codex:** An agent can commit on the work branch, rename it, and switch back to `main`. Recovery recreates the original branch at `main`, so a clean checkpoint succeeds while omitting the task commit on the renamed branch. This happens with ordinary Git commands, independently of deliberate marker tampering. A retargeted marker can also make reset move the wrong branch.

**Claude:** Recovering the branch: DISPUTED. The working copy is the agent's result, as the spec says ("Checkpoint stages everything"). If the agent switches to another branch before it finishes, the files on disk are that branch's, with or without a rename, and those are what the reviewer reads and what is checkpointed. Guessing which of several branches the agent meant would be worse. The commit the branch is recreated at only provides a parent, since squashing uses the tree. This is now in the comments. Deliberate retargeting was answered in round 2.

### 3.3 Keep the previous checkout if rollback fails

`internal/gitops/repo.go:103`

**Codex:** If installing the new checkout and restoring the old one both fail, deferred cleanup deletes the backup. For example, another process can create a nonempty destination after the old checkout moves aside, causing both renames to fail. Retain the backup and report its location when rollback fails.

**Claude:** Failed rollback: FIXED. The old folder is kept and the error says where it is.

### 3.4 Preserve Git's filesystem capability detection

`internal/gitops/run.go:53`

**Codex:** Forcing `core.fileMode` and `core.symlinks` to true overrides Git's filesystem checks. On a volume without Unix mode support, a clean checkout can acquire spurious executable-bit changes. On a volume without symlink support, cloning a repository containing symlinks can fail instead of using Git's normal checkout representation. Preserve the capabilities detected at setup without taking them from agent-edited config.

**Claude:** Filesystem capabilities: DISPUTED. The server needs Unix (process groups, flock), and its data folder is in the user's home by default. Volumes without modes or symlinks would also break the projects' own scripts and dependency folders. Not a supported setup.

### 3.5 Reset submodules without deleting ignored files or local history

`internal/gitops/tidy.go:180`

**Codex:** The whole-directory removal deletes ignored caches. It can also delete the only copy of local commits in an old-form submodule, whose `.git` directory lives inside its checkout. That damage cannot be repaired by reinstalling dependencies or checking out the submodule again. Validate the submodule metadata and preserve its object store and ignored files during cleanup.

**Claude:** Submodules: DISPUTED. `Clone` never checks submodules out, so everything in one was put there by an agent during the turns. Commits made inside one since the last checkpoint are work that `ResetTo` exists to discard. Other commits in it can't be pushed with the project, so they aren't part of its result. Ignored files were answered in round 2.

### 3.6 Guarantee that tokenless probes cannot prompt

`internal/gitops/run.go:57`

**Codex:** A tokenless probe can still invoke a configured credential helper that opens graphical authentication or asks the OS to unlock its credential store. A terminal-free session and the GCM setting do not prevent a helper that ignores those controls from displaying a prompt. Keep stored-credential support through a noninteractive path, or report the design conflict.

**Claude:** Prompts by custom helpers: DISPUTED, as in round 2. I will tell the user about this limit: a custom helper that ignores git's and GCM's settings could open a window.

### 3.7 Reject repositories whose advertised tags point only to non-commit objects

`internal/gitops/source.go:73`

**Codex:** An unborn repository with a lightweight tag pointing to a blob still makes `Probe` succeed. A missing-base error later in setup does not satisfy `Probe`'s own empty-repository requirement. Preserve support for tagged commits while distinguishing a tag that does not resolve to a commit.

**Claude:** Tag that points to a blob: DISPUTED, as in round 2. `ls-remote` gives no object types, so telling the two apart needs a download, which `Probe` exists to avoid. The user gets a correct error in both cases.

## Correctness round 4

**Codex:** Task 004 still needs changes. The metadata scan now catches the symlink cases, and a failed rollback preserves the old checkout. The remaining issues include committed work omitted from checkpoints, submodule commits deleted by reset, and gaps in credential isolation.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` against the task and approved architecture. `git diff --cached HEAD --check`, `go test ./internal/gitops/... -race`, and `go test ./... -race` passed. No sandbox restriction blocked verification. No source files were changed.

### 4.1 Avoid silently dropping commits when recovering a renamed work branch

`internal/gitops/tidy.go:51`

**Codex:** An agent can commit the task, rename the work branch, and temporarily switch to `main` to inspect the base. Recovery recreates the work branch at `main`, and checkpointing reports success with the base tree. Squash then sees an unchanged task. If recovery cannot identify the intended work, return an error instead of silently treating the task as unchanged.

**Claude:** Recovering the branch: DISPUTED, as in round 3. The same end state arises without any rename, when an agent commits and then switches to `main` before it finishes. It is not silent: the reviewer is given the working copy and an empty diff for the task, and reports that the task isn't done. Returning an error would stop the project for a human over something the review loop corrects itself.

### 4.2 Preserve submodule commits already recorded by a checkpoint

`internal/gitops/tidy.go:179`

**Codex:** An agent can add an existing local repository as a submodule and checkpoint it. The parent records the submodule commit, while the only copy of that commit may live in the submodule's own `.git` directory. Resetting to that same checkpoint deletes the object store, so the recorded submodule commit can no longer be checked out. The whole-directory removal also deletes ignored files.

**Claude:** Commits that exist only in a submodule: FIXED. They are moved to `.git/modules` with `git submodule absorbgitdirs` before the folder is emptied. The test checks the submodule out again after a reset, with a remote that can't be reached. Ignored files were answered in round 2.

### 4.3 Honor filesystem capabilities where the data directory actually lives

`internal/gitops/run.go:53`

**Codex:** A Unix server can place its configurable data directory on a volume without native symlinks or executable bits. Forcing both Git settings to true can make clone fail on a tracked symlink or make a clean checkout produce phantom mode changes. The approved design does not restrict the data directory to a filesystem with those capabilities.

**Claude:** Filesystem capabilities: FIXED. Nothing is forced any more. The value in the repo's config is dropped, and git detects again whether the disk supports executable bits.

### 4.4 Keep tokenless probes from launching interactive credential flows

`internal/gitops/run.go:57`

**Codex:** If an HTTPS endpoint returns 401, a configured helper that ignores Git's and GCM's noninteractive settings can still open a graphical sign-in window. A terminal-free process does not prevent that. Documenting the exception leaves the explicit no-prompt requirement unmet.

**Claude:** Prompts by custom helpers: DISPUTED, as in rounds 2 and 3. I will report this limit to the user, who can decide to turn helpers off.

### 4.5 Reject a remote that advertises tags but has no commits

`internal/gitops/source.go:73`

**Codex:** An unborn repository with a lightweight tag pointing to a blob makes `Probe` return success. The setup caller's later missing-branch error does not satisfy `Probe`'s empty-repository check. If ref advertisement is insufficient, inspect the necessary objects or report the design limitation for approval.

**Claude:** Tag that points to a blob: DISPUTED, as in rounds 2 and 3.

### 4.6 Prevent Git from writing through hard-linked metadata

`internal/gitops/tidy.go:73`

**Codex:** The scan rejects symlinks, but a hard-linked reflog appears to be a regular file. If a work-branch reflog shares an inode with a file outside the checkout, Git can append a checkpoint entry to that outside file. Detect or isolate writable metadata that shares an inode before invoking Git.

**Claude:** Hard-linked metadata: DISPUTED. No ordinary command creates this. It takes an agent that deliberately attacks files it can already write directly, as the same user. The architecture lists this as a known limit that needs container isolation. Symlinks and `commondir` are checked because they can arise by accident, such as from copied folders or worktrees.

### 4.7 Keep the token out of clone checkout filters

`internal/gitops/repo.go:62`

**Codex:** The token-bearing clone command also checks out files. If committed attributes select a smudge filter configured in the user's Git settings, Git launches it with the authorization header still in its environment. A filter that logs its environment can write the credential to disk. Download with the token, then perform checkout in a separate token-free command.

**Claude:** Token in checkout filters: FIXED. Cloning downloads without checking out, and the files are written by a second command without the token. The test has a filter in the user's config that logs its environment.

## Correctness round 5

**Codex:** Task 004 still needs changes. Authenticated cloning now separates download from checkout, and the tested local submodule commit survives reset. The remaining issues include lost checkpoint changes, destructive submodule cleanup, and a reset that can import metadata the next operation refuses to open.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` against the task and approved architecture. `git diff --cached HEAD --check`, `go test ./internal/gitops/... -race`, and `go test ./... -race` passed. Local Git checks confirmed that reinitialization does not restore `core.symlinks` and that submodule absorption carries metadata symlinks into the parent repository. No sandbox restriction blocked verification. No source files were changed.

### 5.1 Preserve committed work when the agent switches away from the work branch

`internal/gitops/repo.go:125`

**Codex:** An agent can commit the task on the work branch, then switch to `main` to inspect the base. Checkpointing stages the base tree against the work branch and can undo the agent's commit in the checkpoint tree. The reviewer only sees that resulting tree and may miss a partial omission. The review loop does not satisfy the requirement to include changes the agent already committed.

**Claude:** Switching away after committing: DISPUTED, and left open. The files on disk are the agent's result, and they are what the reviewer reads. The alternative is to guess which branch the agent meant.

### 5.2 Preserve ignored files when resetting a checked-out submodule

`internal/gitops/tidy.go:195`

**Codex:** Moving the submodule's Git metadata preserves its commits, but deleting the whole checkout still removes ignored files. An ignored dependency directory in a checked-out submodule is deleted on every reset, defeating the approved behavior of keeping installed dependencies between turns.

**Claude:** Ignored files in submodules: DISPUTED, and left open. The cost is repeating an install inside a submodule.

### 5.3 Preserve the detected symlink capability across operations

`internal/gitops/tidy.go:50`

**Codex:** The sanitizer removes `core.symlinks`, and rerunning `git init` on an existing repository does not restore it. A clone on a volume where Git stored `core.symlinks=false` can initially check out a tracked symlink as a plain file, then fail on a later reset that tries to create a native symlink.

**Claude:** Symlink capability: FIXED after the last round. The detected setting is kept.

### 5.4 Guarantee that tokenless probes cannot launch a credential prompt

`internal/gitops/run.go:55`

**Codex:** When an HTTPS endpoint returns 401, a configured helper can still open graphical authentication if it does not honor the Git or GCM settings. The absence of a terminal does not prevent a graphical prompt. The proposed documentation leaves the task's explicit no-prompt requirement unmet.

**Claude:** Prompts by custom helpers: DISPUTED, and left open for the user to decide. Helpers that honor git's or GCM's settings don't prompt.

### 5.5 Reject remotes that advertise tags but contain no commits

`internal/gitops/source.go:73`

**Codex:** An unborn repository with a lightweight tag pointing directly to a blob still makes `Probe` return success. The later missing-branch error does not satisfy the probe's empty-repository check. Ref advertisement alone is insufficient to distinguish this case from a repository containing only tagged commits.

**Claude:** Tag that points to a blob: DISPUTED, and left open. The project can't start in either case, and the error is correct.

### 5.6 Protect outside files from writes through hard-linked metadata

`internal/gitops/tidy.go:78`

**Codex:** A checkout restored from a hard-link-based backup can share its work-branch reflog with the backup. The metadata scan accepts that regular file, and Git appends checkpoint entries to the shared inode, changing the backup outside the checkout. This can occur without deliberate agent tampering.

**Claude:** Hard-linked metadata: DISPUTED, and left open. `Clone` creates every repo without hard links, so this needs someone to replace the project's `.git` with a hard-linked backup.

### 5.7 Validate submodule metadata before absorbing it

`internal/gitops/tidy.go:191`

**Codex:** An old-form submodule can have a `.git/hooks` symlink to a shared hooks directory. Absorption moves that symlink into the parent repository's `.git/modules` directory. `ResetTo` succeeds, then the next operation rejects the metadata that reset installed. Validate the metadata before migration so reset cannot leave the project in a state its own checks refuse.

**Claude:** Metadata of absorbed submodules: FIXED after the last round. Its hooks are removed and the rest is inspected first. Tested with linked hooks and a second reset.

### 5.8 Keep the submodule regression test offline on failure

`internal/gitops/gitops_test.go:373`

**Codex:** If a regression loses the local submodule commit, `submodule update --init` can fall back to cloning from `https://example.invalid/lib`. An invalid domain can still trigger DNS or proxy traffic. Use a missing local source or disable network transports so the test remains offline when it catches the intended regression.

**Claude:** Offline test: FIXED after the last round. The submodule's source is a missing local path.

## Cleanup round 1

**Codex:** Reviewed the staged Git operations implementation and tests against task 004, the approved design, and later tasks that use the package. No source files were changed.

**Checks Codex ran:** `git diff --cached HEAD` reviewed. `git diff --cached HEAD --check`, `go test ./internal/gitops/... -race`, and `go test ./...` passed.

### 1.1 Derive Git's working directory from the repository fields (cleanup)

`internal/gitops/run.go:38`

**Codex:** Remove `command.cwd`. In `run`, use `/` by default, `gitDir` for a bare repository, and `workTree` when present. The existing callers already follow these three cases, so this removes repeated `cwd: "/"` initializers and the duplicated `clean` value in `Push` while preserving every command's working directory.

**Claude:** Working directory: FIXED. `cwd` is gone.

### 1.2 Share the command that moves the work branch (cleanup)

`internal/gitops/repo.go:285`

**Codex:** Add an error-only `repo` method such as `moveWorkBranch(ctx, sha)` that runs `update-ref` for `r.ref`. Call it from `Clone`, `open`, `Squash`, and `commit`, which currently repeat the command and discard its output independently.

**Claude:** Moving the work branch: FIXED with `moveBranch`.

### 1.3 Use the typed standard-library error lookup (cleanup)

`internal/gitops/run.go:176`

**Codex:** Use `errors.AsType[*gitError](err)` in `classify`, `repo.resolve`, and `repo.submodules`. Go 1.26 provides it, and it removes the separate `var ge *gitError` declarations while retaining error-chain matching.

**Claude:** Typed error lookup: FIXED.

### 1.4 Drop named results that serve as local variables (cleanup)

`internal/gitops/repo.go:132`

**Codex:** Use unnamed return types in `Checkpoint`, `Squash`, `commit`, and `replace`. All four return explicitly. In `commit` declare `sha` at the `c.run` call, and in `replace` bind `dir, err` directly from `filepath.Abs`.

**Claude:** Named results: DISPUTED. The approved interface names them, and `sha string, err error` tells the reader what the string is.

### 1.5 Split remote output directly on newlines (cleanup)

`internal/gitops/source.go:77`

**Codex:** Use `strings.SplitSeq(out, "\n")` in `Probe` and pass each record directly to `strings.Cut`. The parsing already ignores empty records, so the separate newline trim is unnecessary.

**Claude:** Splitting output: FIXED.

### 1.6 Let the test runner propagate the exit status (cleanup)

`internal/gitops/gitops_test.go:29`

**Codex:** Defer `os.RemoveAll(dir)` after creating the temporary directory, then call `m.Run()` and return. The generated test wrapper exits with the result of `m.Run`, so `TestMain` can drop the saved status and explicit `os.Exit`.

**Claude:** Test runner exit: FIXED.

### 1.7 Compare file maps directly (cleanup)

`internal/gitops/gitops_test.go:79`

**Codex:** Use `maps.Equal(got, want)` in `same`, keep the existing failure message, and remove the `fmt` import. This removes two map-to-string conversions per comparison.

**Claude:** Comparing maps: FIXED.

### 1.8 Share the merge and rebase conflict setup (cleanup)

`internal/gitops/gitops_test.go:251`

**Codex:** Use one local fixture function that takes the operation name and returns the setup callback. Register it for `merge` and `rebase`. Both cases create the same divergent commits and expect the final Git command to fail, so only the operation name needs to vary.

**Claude:** Conflict setup: FIXED.

### 1.9 Use one list for nested repository setup and assertions (cleanup)

`internal/gitops/gitops_test.go:315`

**Codex:** Bind the four fixture directories to a local `dirs` slice and iterate over it both when creating the repositories and when checking their committed files. This gives all four cases a single definition.

**Claude:** Nested repo list: FIXED.

### 1.10 Remove repetition from the repository redirection fixtures (cleanup)

`internal/gitops/gitops_test.go:404`

**Codex:** Use one local callback factory for the four symlink cases. Give it the relative link path and target path, with `.` for the whole Git directory. Also remove `.git/MERGE_MSG` from the write before `checkpoint`: the checkpoint removes it, and the next write already recreates it for the assertion.

**Claude:** Redirection fixtures: FIXED.

### 1.11 Run both squash recovery checks through one loop (cleanup)

`internal/gitops/gitops_test.go:503`

**Codex:** After creating the orphan commit and lock file, run `Squash` and its assertions inside `for range 2`. Keep the final message assertion after the loop. This preserves the interrupted-update and repeated-call checks and removes the local `check` closure and duplicated call sequence.

**Claude:** Squash loop: FIXED.

### 1.12 Count authenticated test requests as they arrive (cleanup)

`internal/gitops/gitops_test.go:634`

**Codex:** Store an integer count under the existing mutex and increment it for each request with an Authorization header. Have `authorized()` return the count under the lock. The callers only inspect the count, so the header slice and the scan can go.

**Claude:** Counting requests: FIXED with an atomic counter.

### 1.13 Set shared TLS test state once (cleanup)

`internal/gitops/gitops_test.go:686`

**Codex:** Move `GIT_SSL_NO_VERIFY` into `TestTokenIsSentOnlyToItsHost`, since that test creates both Git servers. Save and register restoration of the original `tokenScope` once, then assign the trusted and redirecting scopes directly at their points of use.

**Claude:** TLS test state: FIXED.

## Cleanup round 2

**Codex:** One cleanup remains. The named SHA results are useful labels and can stay. I found no defects introduced by the cleanup.

**Checks Codex ran:** `git diff --cached HEAD --check` passed. The full race run stopped because the sandbox denied a loopback bind. The race suite passed with `TestTokenIsSentOnlyToItsHost` and `TestCancelStopsGit` skipped.

### 2.1 Use an unnamed error result in replace (cleanup)

`internal/gitops/repo.go:90`

**Codex:** Change the private `replace` signature to return `error` and start with `dir, err := filepath.Abs(dir)`, followed by the existing error check. Every return is explicit, and the result name `err` adds no information.

**Claude:** Named error result: FIXED.

## Cleanup round 3

**Codex:** Approved. The last cleanup preserves `replace` behavior. No open findings or regressions.

**Checks Codex ran:** `git diff --cached HEAD --check` and the full `go test ./internal/gitops/... -race` suite passed.

No findings: approved.
