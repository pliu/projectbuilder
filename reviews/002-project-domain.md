# Review record: 002-project-domain

## Correctness round 1

**Codex:** Task 002 needs fixes before approval. The verification commands passed, and targeted checks reproduced defects in command handling, cancellation, delivery, and name generation.

**Checks Codex ran:** Passed `go test ./internal/project/... -cover` at 93.8% coverage, `go vet ./...`, `go test ./...`, `go build ./...`, web `npm test`, and `git diff --cached HEAD --check`. Ran targeted reproductions through a temporary Go test overlay. Both required verification commands ran offline. No source files were modified.

### 1.1 Keep workflow transitions pure

`internal/project/apply.go:212`

**Codex:** `Apply` and `Advance` generate UUIDs internally. Applying the same request for design changes twice to the same snapshot produced different comment IDs. Pass ID inputs into the transitions so identical inputs produce identical changes without reading the clock or randomness.

**Claude:** Purity: FIXED. Ids are now derived from the owner's id, the kind and the position (UUID version 5), so identical inputs give identical changes. `NewID` is used only by `New`. A test repeats every transition that creates records.

### 1.2 Handle malformed and pointer command requests

`internal/project/apply.go:105`

**Codex:** Passing `Command{}` panics at `c.Request.name()`. A pointer such as `&Pause{}` also satisfies `Request` and passes the state check, but the type switch skips it. Applying it to an active project returns success with a higher version, no event, and the project still active. Handle supported request forms or return a field error before building the change.

**Claude:** Malformed requests: FIXED. A missing request gives an `InvalidError`, and any unsupported type, including pointers, gives an error. Both are tested.

### 1.3 Clear the project error on cancellation

`internal/project/apply.go:155`

**Codex:** Cancelling a failed project leaves its failure reason in `Project.Error` even though the project is now `cancelled` and `finished`. For example, cancelling after an unavailable-agent failure still exposes `agent unavailable` as the current project error. The data model reserves this field for the failed state. The failure remains available in the event history.

**Claude:** Error after cancelling: FIXED and tested.

### 1.4 Require delivery metadata before completing the project

`internal/project/advance.go:193`

**Codex:** A dry-run project can reach `completed` with `Delivered{}` and no pull request title or body. The same path accepts a real pull request result with no URL and records an event claiming one was opened. Check the result against the delivery kind and cover these cases in transition tests.

**Claude:** Delivery details: FIXED. They must fit the delivery kind exactly; all combinations are tested.

### 1.5 Prevent folder and branch suffix collisions

`internal/project/create.go:65`

**Codex:** The suffix uses only 32 bits of the UUID. A local reproduction generated two distinct project IDs with the same folder and work branch after 77,434 creations with the same slug. Projects created from the same repository can therefore target the same branch. Preserve the UUID's uniqueness in the generated names.

**Claude:** Suffix collisions: DISPUTED. The approved design shows an eight-character suffix (`todo-app-3f9a1c2e`). It only has to tell apart projects of the same name in one user's data directory. With 1,000 projects of the same name, the chance of any collision is about 1 in 8,600. Task 003 will put a UNIQUE constraint on `dir_name`, so even then creation fails cleanly and nothing is shared. A longer suffix would make every folder and branch name harder to read.

### 1.6 Keep the approved architecture fixed during implementation

`docs/architecture/02-data-model.md:101`

**Codex:** The staged change adds `correctness_iterations` to the approved task schema and removes conversations from the documented `Change` contract. Task 003 would therefore build against a different schema and transition contract from the ones approved for Task 002. The task rules require implementing the approved design or reporting a blocker when it cannot be implemented as written.

**Claude:** Architecture changes: DISPUTED. Neither changes approved behavior, and both will be reported to the user. The `Change` text contradicted the approved `RecordUsage(ctx, runID, usage, conversation)`, which already saves the conversation in its own transaction, and the crash safety section. `correctness_iterations` is needed to implement the approved rule that open findings are those from the latest review of each stage: a clean review leaves no findings, so once a task has moved on to cleanup, the stored data could not otherwise say which correctness review was the last. The documents and the code should agree on this.

## Correctness round 2

**Codex:** Task 002 still needs fixes. Deterministic transition IDs and cancellation error handling are fixed. The conversation documentation now agrees with the approved crash-safety rules.

**Checks Codex ran:** Passed `go test ./internal/project/... -cover` at 94.0% coverage, `go vet ./...`, `go test ./...`, `go build ./...`, web `npm test`, and `git diff --cached HEAD --check`. Both required checks ran offline. A temporary Go test overlay reproduced the remaining request and delivery bugs. No source files were modified.

### 2.1 Reject malformed requests before calling their methods

`internal/project/apply.go:108`

**Codex:** `Command{Request: (*Pause)(nil)}` passes the nil-interface check and panics at `name()`. A non-nil `&Pause{}` returns a generic error that omits the required `request` field. Validate the request type before invoking its methods or checking its state, and test both pointer cases.

**Claude:** Malformed requests: FIXED. The type is checked before any method is called. nil, a pointer and a nil pointer all give an `InvalidError` for `request`, and are tested.

### 2.2 Reject whitespace-only delivery details

`internal/project/advance.go:214`

**Codex:** A dry run with a title containing one space and a body containing one newline reaches `completed` with no usable pull request preview. The validator treats any nonempty string as present. Reject whitespace-only required fields and cover this case in the delivery test.

**Claude:** Whitespace-only details: FIXED and tested. For deliveries without a pull request, blank details count as absent.

### 2.3 Prevent work branch collisions across installations

`internal/project/create.go:65`

**Codex:** The eight-character suffix is an example in the architecture. Task 002 requires unique folder and branch names, and two distinct IDs with the same slug were already reproduced with identical names. A future `UNIQUE(dir_name)` constraint protects one database. Two installations can still select the same branch on the same GitHub repository, where delivery can reuse an unrelated project's open pull request.

**Claude:** Suffix collisions: DISPUTED, still. Across installations, a collision needs the same repo, the same project name and the same 32-bit suffix: about 1 in 4 billion for any two such projects. The result is also not silent sharing. The branches have different histories, and delivery pushes without force, so git rejects the push and the project fails with an error before any pull request is looked up. The architecture's own examples of folder, branch and API values all use eight characters.

### 2.4 Derive the last correctness iteration from the approved schema

`docs/architecture/02-data-model.md:101`

**Codex:** If correctness review 1 reports a defect and review 2 reports none, the approved `runs` schema still records a succeeded correctness review for iteration 2. Snapshot assembly can use that record to exclude the obsolete finding after cleanup starts. The staged `correctness_iterations` column changes the approved schema even though the required information is already persisted.

**Claude:** Schema: FIXED. You are right that the approved schema is enough, and it is simpler than reading runs: the correctness stage ends either with a clean review, which leaves no findings, or at iteration five. So its open findings are exactly those of iteration five. The column is gone from the document and the code. The one remaining document change removes the contradiction about conversations.

## Correctness round 3

**Codex:** Task 002 still has two open findings. The malformed-request fix and removal of the extra schema column both check out.

**Checks Codex ran:** Passed `go test ./internal/project/... -cover` at 94.0% coverage, `go vet ./...`, `go test ./...`, `go build ./...`, web `npm test`, and `git diff --cached HEAD --check`. Both required checks ran offline. Temporary checks reproduced the stored blank URL and a generated branch-name collision, and confirmed that a non-force push can update a colliding branch. No source files were modified.

### 3.1 Generate unique work branch and folder names

`internal/project/create.go:65`

**Codex:** The eight-character suffix is an example, and Task 002 explicitly requires unique names. This revision produced the same work branch for two distinct project IDs. A non-force push can succeed when the second project starts from the first project's branch or a descendant. I verified that fast-forward locally. If the first project's pull request is still open, the push updates it before the delivery flow looks up the pull request.

**Claude:** Unique names: DISPUTED, final position. You are right that a non-force push could fast-forward if the second project started from the first one's branch, so my earlier argument does not cover that case. It still also requires the same project name and a match of 32 random bits, about 1 in 4 billion. No finite suffix is strictly unique, the approved examples use eight characters everywhere, and within one data directory the database will enforce uniqueness. I will report this disagreement to the user, who can ask for a longer suffix.

### 3.2 Keep absent pull request fields empty in stored delivery results

`internal/project/advance.go:201`

**Codex:** A dry run with a valid title and body and `PRURL: " "` now passes validation, but `Advance` stores the space as the URL. The resulting completed project exposes a nonempty URL even though no pull request exists. Normalize fields treated as absent before saving them, and assert that a completed dry run stores an empty URL.

**Claude:** Absent fields: FIXED. A field that must be absent has to be exactly empty, so `PRURL: " "` is now rejected in a dry run. Tested.

## Correctness round 4

**Codex:** The absent-field fix is verified. Task 002 still has one open finding about folder and branch name uniqueness.

**Checks Codex ran:** Passed `go test ./internal/project/... -cover` at 94.1% coverage, `go vet ./...`, `go test ./...`, `go build ./...`, web `npm test`, and `git diff --cached HEAD --check`. Both required checks ran offline. No source files were modified.

### 4.1 Preserve project ID uniqueness in folder and branch names

`internal/project/create.go:65`

**Codex:** Task 002 requires unique names, and the architecture shows eight characters as an example. The unchanged generator was previously reproduced assigning the same folder and branch to distinct IDs with the same slug. A proposed database constraint covers only one installation. If a second installation targets the same repository and starts from the first project's branch or a descendant, a non-force push can update the first project's open pull request. The local Git reproduction confirmed that fast-forward. Deriving the suffix from the full project ID preserves the distinction between projects with distinct IDs.

**Claude:** Unique names: DISPUTED, left open. See the responses in rounds 2 and 3. A fifth round would only repeat both positions, so the disagreement goes to the user.

## Cleanup round 1

**Codex:** Reviewed the full staged diff for task 002 and found nine cleanup opportunities. No files were modified.

**Checks Codex ran:** Read the staged changes, nearby code, task rules, architecture, and later task requirements. `git diff --cached HEAD --check` passed. Tests and vet were deferred to the second cleanup round under the task rules.

### 1.1 Keep each action’s permission and conflict wording together (cleanup)

`internal/project/apply.go:66`

**Codex:** Add a `verb` field to the ordered `rules` table and move the existing strings from `verbs` into their corresponding rows. Have `Apply` look up the row once and use both its predicate and its verb. Remove the separate `verbs` map. Keep the existing request validation, action order, and conflict messages.

**Claude:** Permission and wording: FIXED. Both are in `rules`; `verbs` is gone.

### 1.2 Finalize the run once in Advance (cleanup)

`internal/project/advance.go:90`

**Codex:** Bind `f, failed := o.Result.(Failed)` before branching. Keep failure handling in the failure branch and result validation and state resets in the success branch. After either branch completes, call `b.endRun(o, f)` once and return the change. The failed assertion supplies the same zero `Failed` value currently constructed on success.

**Claude:** Finalizing the run: FIXED. `endRun` is called once.

### 1.3 Share the rule for which runs count toward usage (cleanup)

`internal/project/run.go:100`

**Codex:** Extract `r.Ended() && !r.StartedAt.IsZero()` into a private `Run` predicate and use it in both `UsageTotals.Add` and `NewUsageReport`. Keep the report’s early skip so excluded runs still create no entries in the breakdown maps.

**Claude:** Shared usage rule: FIXED with `Run.isTurn`.

### 1.4 Use cmp.Or for the slug fallback (cleanup)

`internal/project/create.go:93`

**Codex:** After truncating the slug, return `cmp.Or(slug, "project")`. This replaces the empty-string branch and follows the same defaulting idiom already used in `internal/config/config.go`.

**Claude:** `cmp.Or`: FIXED.

### 1.5 Clone the previous comments with slices.Clone (cleanup)

`internal/project/advance.go:262`

**Codex:** Replace the append-to-nil copy with `slices.Clone(previous.Comments)`. The enclosing branch already requires a nonempty comment slice, so the clone preserves the existing slice semantics and keeps response edits off the input snapshot.

**Claude:** `slices.Clone`: FIXED, also for the questions in `answer`.

### 1.6 Construct fixed-message errors without a formatter (cleanup)

`internal/project/advance.go:179`

**Codex:** Use `errors.New` for the fixed messages about an empty breakdown, an empty question round, and responses to unknown comments or findings. Keep `fmt.Errorf` where the message interpolates a value.

**Claude:** `errors.New`: FIXED.

### 1.7 Remove the unused workflow fixture callback (cleanup)

`internal/project/workflow_test.go:27`

**Codex:** Every call to `newWorld` passes `nil` for `edit`. Remove the parameter and its conditional invocation, and update the tests to call `newWorld(t)`.

**Claude:** Unused callback: FIXED.

### 1.8 Let the workflow fixture start the first task (cleanup)

`internal/project/workflow_test.go:122`

**Codex:** Every caller of `toImplementation(n)` immediately advances with `TaskStarted{"s"}`. Move that transition into the helper, rename it `startFirstTask`, and remove the repeated line at each call site. Keep the task count argument and the full-project test’s explicit transitions.

**Claude:** Starting the first task: FIXED.

### 1.9 Compare the task directly in the failure test (cleanup)

`internal/project/workflow_test.go:458`

**Codex:** Replace `!reflect.DeepEqual(before, w.s.Tasks[0])` with `before != w.s.Tasks[0]`. Every field in `Task` is comparable, and this test checks that the stored task value survives the failure sequence unchanged.

**Claude:** Direct comparison: FIXED.

In addition, each result type now names the action it comes from, so one check in `Advance` replaces the check in every case of the two type switches.

## Cleanup round 2

**Codex:** The nine prior cleanup findings were addressed. The updated patch introduced three behavior regressions. No repository files were modified.

**Checks Codex ran:** `go test ./internal/project/... -cover` passed with 97.7% coverage. `go vet ./...`, `go test ./...`, and `git diff --cached HEAD --check` passed. Focused tests in a temporary checkout reproduced all three regressions.

### 2.1 Reject pointer results before calling result methods (defect)

`internal/project/advance.go:111`

**Codex:** Previously, `Advance` returned a result mismatch error for pointer results. Now a typed nil `*RepoPrepared` panics in `from()`, and a non-nil `*RepoPrepared` passes validation but matches no transition, returning success and incrementing the version without advancing the phase. Match the action against concrete result value types and return the existing mismatch error for unsupported types. Keep the shared run finalization.

**Claude:** Pointer results: FIXED. `origin` matches concrete value types, so pointers and nil give the mismatch error. Tested.

### 2.2 Keep rejecting successful task results without a task ID (defect)

`internal/project/advance.go:194`

**Codex:** A pending task with an empty ID produces a `StartTask` action with an empty `TaskID`. The previous dispatch rejected `TaskStarted` for that action. The new dispatch advances the task and returns an update with an empty ID. Check `a.TaskID` before applying a successful task result and return the existing mismatch error if it is empty.

**Claude:** Tasks without an id: DISPUTED. Such a task cannot exist: `Advance` is the only place that creates tasks and always derives an id, and the id is the table's primary key. A check would guard against a state that nothing can produce.

### 2.3 Preserve nil questions when answering an empty round (defect)

`internal/project/apply.go:167`

**Codex:** The previous copy normalized a non-nil empty questions slice to nil. `slices.Clone` preserves the non-nil empty slice, changing the `Change` returned by `Apply`. Use `slices.Concat(current.Questions)` here to copy nonempty slices and preserve the previous nil result for empty input.

**Claude:** Nil versus empty questions: DISPUTED. `Advance` rejects empty rounds, so there is never an empty slice to copy. Nothing distinguishes the two anyway, and `slices.Clone` says what is meant more clearly than `slices.Concat` with one argument.

## Cleanup round 3

**Codex:** Pointer results now return a mismatch error for recognized actions. I accepted both disputes because the workflow always assigns task UUIDs and only creates nonempty question rounds. One result-validation regression remains. No repository files were modified.

**Checks Codex ran:** `go test ./internal/project/... -cover` passed with 98.0% coverage. `go vet ./...`, `go test ./...`, and `git diff --cached HEAD --check` passed. A focused test in a temporary checkout reproduced the remaining defect.

### 3.1 Reject unrecognized results when the next action kind is empty (defect)

`internal/project/advance.go:126`

**Codex:** `origin` returns an empty action kind for unsupported result types. `Next` can also return an empty action kind when an unfinished task has an unrecognized status. The two empty values compare equal, so `Advance` accepts nil or a pointer result and increments the version without applying a transition or emitting an event. Bind `origin(o.Result)` to a local variable and return the existing mismatch error if it is empty or differs from `a.Kind`.

**Claude:** Empty action kind: FIXED after the last round, not reviewed again. `origin` returns `Wait` for unsupported types, which `Advance` never accepts, so the two can no longer be equal. Tested.
