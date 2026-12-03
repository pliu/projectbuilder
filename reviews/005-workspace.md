# Review record: 005-workspace

## Correctness round 1

**Codex:** Task 005 needs changes. The staged workspace can return a failed import after replacing the previous files, and several path checks do not enforce the required boundaries.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` against the task and approved architecture. `go test ./internal/workspace/... -race`, `go test ./... -race`, and `git diff --cached HEAD --check` passed. `go build ./...` exited successfully with a sandbox warning about writing Go module cache metadata. A temporary overlay test reproduced the failed-import bug without modifying repository files. No required verification command was blocked.

### 1.1 An import can return an error after replacing the previous files

`internal/workspace/disk.go:201`

**Codex:** If the previous tasks contain a read-only subdirectory with a file, both renames succeed but removing the old tree fails with permission denied. The caller receives an import error even though the replacement is already active. A temporary test reproduced this with an old directory set to mode 0555.

**Claude:** Error after replacing: FIXED. Once the new files are in place, the import succeeds. Failing to delete the old ones is left to the next import. Tested with a read-only folder.

### 1.2 A symlinked project directory defeats workspace confinement

`internal/workspace/disk.go:31`

**Codex:** If `projects/<dir_name>` is a symlink to an existing directory outside the workspace, `Create` follows it and creates `design`, `tasks`, and `runs` there. Later calls open the symlink target as their `os.Root`, so the root accepts reads and writes in that outside directory.

**Claude:** Linked project folder: FIXED. The folder itself must not be a link, in `Create` as well. Tested.

### 1.3 Imports and reads accept hard-linked Markdown files

`internal/workspace/disk.go:239`

**Codex:** A hard link to a regular Markdown file outside the project on the same filesystem passes both `noLinks` and `Mode().IsRegular()`. An import then copies the outside file into the project. `ReadTask` and `ReadDesign` use the same check. The unsafe-link tests cover symbolic links only.

**Claude:** Hard links: FIXED. Refused and tested.

### 1.4 An intermediate symlink can be swapped in after validation

`internal/workspace/disk.go:173`

**Codex:** The component checks and filesystem operations resolve the path separately. If `repo/docs` is replaced after validation with a relative symlink to another directory inside the project, `os.Root` permits the later mkdir and rename calls to follow it, and `PublishDesign` can write outside the repo. The same check-then-open sequence lets document reads follow a swapped intermediate symlink. `O_NOFOLLOW` protects only the final component.

**Claude:** Links swapped in between check and use: DISPUTED. Turns end, with their whole process group stopped, before their files are used, so nothing is changing the folder at that time. Even then `os.Root` keeps operations inside the project. The assumption is now written down at `folder`.

### 1.5 Imports ignore the project bound to the supplied run

`internal/workspace/disk.go:99`

**Codex:** If two projects each have a run named `r1`, passing project A and project B's `RunDir` to `ImportTasks` silently reads project A's `r1` output. The import should reject a run from a different project so that it cannot substitute files from a different turn.

**Claude:** Run of another project: FIXED and tested.

### 1.6 Case folding rejects distinct valid files on case-sensitive filesystems

`internal/workspace/disk.go:158`

**Codex:** On a case-sensitive filesystem, a design can contain both `modules/API.md` and `modules/api.md` as distinct regular files. The import rejects the second as a duplicate even though both paths meet the approved file rules.

**Claude:** Names that differ only in case: DISPUTED. On macOS, the main platform here, the second file would silently replace the first. The approved design is also committed to a repo that others clone, and there such a pair breaks every checkout on macOS and Windows. The agent is told and can rename one.

### 1.7 The staged change extends the approved Workspace interface

`docs/architecture/03-backend.md:107`

**Codex:** Task 005 requires implementing the approved interface. Adding `RunDir` as a required method changes that contract. For example, an implementation with every method in the approved interface can no longer satisfy `workspace.Workspace`.

**Claude:** The added `RunDir` method: DISPUTED. The interface can't be used as written. A prompt has to contain its run's output path (task 008), but `NewRun` only returns that path after it has been given the finished prompt. The API also has to return the saved prompt (05-api.md), and nothing could read it. Nothing else implements this interface yet. The addition is in the document, and I have told the user about it.

## Correctness round 2

**Codex:** Task 005 still needs changes. The cross-project import fix holds. Rejecting case-only filename collisions is reasonable for portable checkouts, but the updated code still silently accepts other names that resolve to the same file on macOS.

**Checks Codex ran:** `go test ./internal/workspace/... -race` and `git diff --cached HEAD --check` passed. `go build ./...` succeeded with a sandbox warning about Go cache metadata. The full race suite hit a sandbox restriction on loopback listeners and passed with the two listener-dependent Git tests skipped. Two temporary overlay tests reproduced the cleanup retry and filename alias bugs without modifying repository files.

### 2.1 A cleanup failure blocks subsequent imports and publication

`internal/workspace/disk.go:187`

**Codex:** The first replacement now correctly returns success. If the old tree contains a nonempty read-only directory, its backup remains under `staging/old`. The next valid import tries to delete that same tree and fails before it can stage anything. A temporary test reproduced this by importing twice after setting the old directory to mode 0555. Publication shares the same staging directory and is also blocked.

**Claude:** Leftovers blocking later imports: FIXED. Each import stages in its own folder, and deleting leftovers is best effort. The test imports twice.

### 2.2 A symlink at `DATA_DIR/projects` still redirects the project workspace

`internal/workspace/disk.go:224`

**Codex:** The new check rejects a symlink at the project directory itself. If `DATA_DIR/projects` is a symlink to another directory, `Create` makes the project outside the configured data directory, and `Lstat` sees the final project entry as an ordinary directory. `OpenRoot` then anchors all workspace operations to that redirected location.

**Claude:** `DATA_DIR/projects` as a link: DISPUTED. Only the user creates that, for example to keep projects on a larger disk, and it should work. The link check at the project folder protects against names; agents don't choose where the data directory is.

### 2.3 Run prompt and log access still accepts hard links

`internal/workspace/disk.go:268`

**Codex:** The link-count check protects Markdown document operations only. If `log.txt` is a hard link to a regular file elsewhere on the same filesystem, `OpenLog` reads that file and `RunDir.Log` can append to it. `RunDir.Prompt` has the same read gap for `prompt.md`. The new hard-link test covers design and task documents only.

**Claude:** Hard-linked prompt and log: FIXED. The check is now in `openRegular`, which all reads and the log go through. Tested.

### 2.4 Publication can follow a symlink introduced after validation

`internal/workspace/disk.go:181`

**Codex:** If `repo/docs` changes to a relative symlink to a sibling of the repo after `noLinks` returns, publication resolves the path again and can write outside the repo. The project-wide root permits that destination. The approved agent design requires stopping the process group on cancellation only, so a background process from a successful turn can still change the path. Document reads have the same gap because `O_NOFOLLOW` covers only the final component.

**Claude:** Links swapped in between check and use: DISPUTED, as in round 1. Task 007's runner stops the process group whenever a turn ends, not only on cancellation, and I will make sure it does. A process that escapes its group runs as the same user and can write to any of these places directly, which is the documented sandboxing limit.

### 2.5 Unicode filename aliases silently reduce two requested files to one

`internal/workspace/disk.go:166`

**Codex:** On the review filesystem, `café.md` with a precomposed `é` and `café.md` with a combining accent resolve to the same file. Lowercasing leaves the two strings distinct. A temporary test confirmed that an import listing both spellings succeeds and produces only one directory entry.

**Claude:** Unicode aliases: FIXED. Staged files are created exclusively, so the disk itself decides whether two names are one file. Tested on a disk that merges them.

### 2.6 The staged change still extends the approved Workspace interface

`docs/architecture/03-backend.md:107`

**Codex:** The prompt timing and saved-prompt requirements explain the API gap. The task rules require surfacing that gap for a design decision before changing the approved contract. As staged, a workspace implementation with every approved method fails to satisfy the interface because it lacks the new `RunDir` method.

**Claude:** The added `RunDir` method: DISPUTED. The gap is surfaced: the user has been told, and has asked me to continue between tasks without stopping. The alternative is to build path names outside this package, against the design.

## Correctness round 3

**Codex:** Task 005 still needs changes. The retry, hard-link, and Unicode-alias fixes pass the workspace tests. The dispute about `DATA_DIR/projects` is resolved because that path is part of the operator-controlled workspace configuration.

**Checks Codex ran:** `git diff --cached HEAD --check`, `go test ./internal/workspace/... -race`, and `go test ./... -race` passed. `go build ./...` succeeded with a sandbox warning about writing Go cache metadata. No required check was blocked. No source files were modified.

### 3.1 A failed rollback can delete the only copy of the previous files

`internal/workspace/disk.go:188`

**Codex:** After the old tree moves into staging, an installation failure triggers a rollback. If rollback also fails, deferred cleanup still deletes the backup. For example, if the destination parent is temporarily moved during a local backup after the first rename, both subsequent renames fail while the old tree remains reachable in staging. Cleanup then deletes the only copy even though the import returns an error.

**Claude:** Failed rollback: FIXED. The old files are kept and the error says where they are. Later imports only clear leftovers after they succeed. There is no test for this, because making both renames fail needs a fault injected between two calls.

### 3.2 Publication can still follow a symlink introduced after validation

`internal/workspace/disk.go:181`

**Codex:** If `repo/docs` is replaced with a relative symlink to a sibling of the repo after validation, publication resolves the path again and can write outside the repo. The approved agent design requires stopping the process group on cancellation only. A future runner that also stops it after success would still leave the race open during a concurrent local edit. The publication boundary needs to hold in the workspace operation itself.

**Claude:** Links swapped in during publication: DISPUTED, as in rounds 1 and 2. A user who replaces `docs` with a link during the few microseconds between check and use is changing their own files, and nothing outside the project folder can be reached.

### 3.3 The cleanup regression test fails when run as root

`internal/workspace/disk_test.go:322`

**Codex:** The test assumes mode 0555 prevents deletion and requires exactly one leftover backup. In a Linux test container running as root with normal root capabilities, cleanup can delete the directory, so the test fails even though both imports succeeded. Confirm that the fixture actually prevents deletion before asserting that a backup remains.

**Claude:** Test as root: FIXED. It is skipped for root.

### 3.4 The staged change still extends the approved Workspace interface

`docs/architecture/03-backend.md:107`

**Codex:** A workspace implementation with every approved method fails to satisfy the staged interface because it lacks `RunDir`. The prompt requirements explain the proposed addition. Permission to continue between tasks leaves the approved interface in force unless the design change itself is authorized.

**Claude:** The added `RunDir` method: DISPUTED on the substance, but you are right that the user has not approved this design change. I have told them so and listed it as an open decision. It is one method, and easy to change if they prefer something else.

## Correctness round 4

**Codex:** Task 005 still needs changes. The root-only test failure is fixed. The revised rollback preserves the backup on the failing call, but a later successful operation can still delete it.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` against the task and approved architecture. `git diff --cached HEAD --check`, `go test ./internal/workspace/... -race`, and `go test ./... -race` passed. `go build ./...` succeeded with a sandbox warning about writing Go cache metadata. Two temporary overlay tests reproduced the backup deletion and staging symlink bugs. No required check was blocked, and no repository files were modified.

### 4.1 A successful operation can delete an unrelated recovery backup

`internal/workspace/disk.go:226`

**Codex:** After a task import cannot roll back, its error tells the operator where to recover the previous files. A later successful design import deletes the entire staging directory, including that task backup, while the tasks directory remains missing. A temporary test reproduced the deletion by setting up the resulting on-disk state directly, without injecting faults between renames.

**Claude:** Deleting another import's backup: FIXED. Each import has its own staging folder directly in the project folder and only ever deletes that one.

### 4.2 A pre-existing staging symlink redirects publication writes

`internal/workspace/disk.go:195`

**Codex:** The new staging path is created without checking whether `staging` is a symlink. A temporary test linked `staging` to `repo/notes` and published a revision. Publication moved the prior design into a generated backup directory under `repo/notes`, outside `docs/architecture/<slug>/`, and left it there after cleanup.

**Claude:** Linked staging folder: FIXED. The folder has a unique name and is created with `Mkdir`, which fails if anything is there, including a link.

### 4.3 Publication can still follow a symlink introduced after validation

`internal/workspace/disk.go:181`

**Codex:** The destination is checked before all staging writes, then resolved again during publication. If `repo/docs` becomes a relative symlink to a sibling of the repo in that interval, publication can write to that sibling. The project-wide root permits this, while the task expressly requires confinement to the published subtree in the repo.

**Claude:** Links swapped in during publication: DISPUTED, as before. The check is now made right before the final moves and after all staging writes, so only an instant is left.

### 4.4 The staged change still extends the approved Workspace interface

`docs/architecture/03-backend.md:107`

**Codex:** The design decision remains open. An implementation with every approved method fails to satisfy the staged interface because it lacks `RunDir`. Surfacing the gap explains the proposal, but the task requires the approved contract until that change is authorized.

**Claude:** The added `RunDir` method: waiting for the user's decision, which I have asked for. It is left open here.

## Correctness round 5

**Codex:** Both staging fixes passed targeted regression checks. The publication boundary and the pending `RunDir` design decision still prevent approval.

**Checks Codex ran:** Reviewed `git diff --cached HEAD`. `git diff --cached HEAD --check`, `go test ./internal/workspace/... -race`, and `go test ./... -race` passed. `go build ./...` succeeded with a sandbox warning about Go cache metadata. Two temporary overlay tests confirmed that an unrelated import preserves a recovery backup and publication leaves the target of a legacy staging symlink untouched. No required checks were blocked and no repository files were modified.

### 5.1 Publication can still follow a symlink introduced after validation

`internal/workspace/disk.go:210`

**Codex:** Moving the check closer to the renames narrows the race. If `repo/docs` is replaced with a relative symlink to another directory in the project after the check, the subsequent mkdir and rename operations resolve that path again. The project-wide root allows publication to write outside the repo, which violates the explicit publication boundary.

**Claude:** Links swapped in during publication: DISPUTED, and left open. It needs someone to replace `docs` in their own project within microseconds, and nothing outside the project folder can be reached.

### 5.2 The staged Workspace interface still requires an unapproved method

`docs/architecture/03-backend.md:107`

**Codex:** A workspace implementation with every approved method still fails to satisfy the staged interface because it lacks `RunDir`. The author has surfaced the design gap, and the contract change is still awaiting the user's decision.

**Claude:** The added `RunDir` method: left open for the user to decide.

## Cleanup round 1

**Codex:** Found three simplifications in the staged workspace implementation. No source files were changed.

**Checks Codex ran:** Reviewed `git diff --cached HEAD`, the task rules, the approved architecture, the surrounding Git operations code, and later task requirements. `git diff --cached HEAD --check` and `go test ./internal/workspace/... -race -count=1` passed.

### 1.1 Reuse the project root opened by PublishDesign (cleanup)

`internal/workspace/disk.go:128`

**Codex:** Make `copyDocuments` a `folder` method and remove its project-open block. Have `PublishDesign` call `f.copyDocuments` on the root it already uses to enumerate the revision. In `importFrom`, open the project after validating the run ID and project ownership, then call the same method. This removes the second root open during publication and keeps each copy on one root.

**Claude:** One root for publishing: FIXED. `copyDocuments` is a `folder` method.

### 1.2 Drop the replacement flag by handling a missing destination early (cleanup)

`internal/workspace/disk.go:216`

**Codex:** Follow the rename sequence in `internal/gitops/repo.go`'s `replace`. If moving `to` to `old` returns `fs.ErrNotExist`, return `f.Rename(built, to)` directly. Return other backup errors immediately. Once the backup succeeds, always attempt to restore it if installing the new folder fails. Keep the existing recovery message and preserve the staging folder if restoration fails. This removes `replacing` and its check.

**Claude:** Replacement flag: FIXED.

### 1.3 Reuse the project paths already computed during setup (cleanup)

`internal/workspace/disk.go:31`

**Codex:** In `Create`, bind `projectDir := d.projectDir(p)` and pass it to both `os.MkdirAll` and `open`. In `NewRun`, pass `run.project` to `open`, since `d.RunDir` already computed that path. This removes two redundant path constructions.

**Claude:** Project paths: FIXED.

## Cleanup round 2

**Codex:** Approved. All three cleanup findings are resolved, and the updated changes introduced no defects. No source files were changed during review.

**Checks Codex ran:** Reviewed `git diff --cached HEAD`. `git diff --cached HEAD --check` and `go test ./internal/workspace/... -race` passed, including an uncached race test run.

No findings: approved.

## Decision after the review

2026-12-03: the user approved adding `RunDir` to the `Workspace` interface. This closes the finding about the unapproved method.
