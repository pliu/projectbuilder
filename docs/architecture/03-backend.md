# Backend

One Go process that serves the API and the UI and runs the engine.

## Packages

| Package | Responsibility | Depends on |
|---|---|---|
| `cmd/projectbuilder` | Read config, wire everything, start, shut down | All |
| `internal/config` | Parse and check environment variables | |
| `internal/project` | Domain types and workflow rules; no I/O | |
| `internal/datadir` | Lock the data directory, so that only one server uses it | |
| `internal/store` | Persistence interface; `store/sqlite` implements it | `project` |
| `internal/markdown` | Put untrusted text into Markdown documents | |
| `internal/safefile` | Open files that agents wrote, refusing links, and create files next to them | |
| `internal/workspace` | Project folders, documents, run directories | `project`, `safefile` |
| `internal/githuburl` | Recognize GitHub HTTPS and SSH addresses | |
| `internal/gitops` | Git commands | `githuburl` |
| `internal/hosting` | Match repositories, check access and reconcile pull requests | `githuburl` |
| `internal/subprocess` | Start commands and clean up descendants for agents and verification checks | |
| `internal/agent` | Generic agent interface, registry and limits | |
| `internal/agent/simulated` | Generate the simulator header, interpret test directives and write placeholder output | `agent`, `roles`, `project`, `safefile`, `markdown` |
| `internal/roles` | Role prompts and output checks | `project`, `safefile`, `markdown` |
| `internal/engine` | Carry out the next action for every active project | `agent`, `project`, `store`, `workspace`, `gitops`, `hosting`, `roles`, `subprocess` |
| `internal/control` | Human commands and queries | `project`, `store`, `workspace`, `gitops`, `hosting`, `agent` |
| `internal/server` | HTTP, live updates, embedded UI | `control`, `project`, `agent` |

`control` and `engine` don't import each other. `control` changes stored state and then calls small `Wake` and `Interrupt` functions that `main` connects to the engine. It also checks the worker through `Busy` when reporting pending recovery.

## project

Domain types plus the three functions that define the workflow.

```go
// Next returns the single action to perform for a project in this state.
func Next(s Snapshot) Action

// Apply checks a human command against the current state and returns the change.
// It returns ErrConflict if the command is not allowed now.
func Apply(s Snapshot, c Command) (Change, error)

// Advance returns the change that follows from an action's outcome, such as
// questions asked, findings reported, or a failed attempt.
func Advance(s Snapshot, a Action, o Outcome) (Change, error)
```

`Snapshot` holds the project, its current question round, its current design revision with comments, and its tasks with their open findings.

| State | Action from `Next` |
|---|---|
| Run state is not `active` | `Wait` |
| `setup` | `PrepareRepo` |
| `planning` | `RunPlanner` |
| `breakdown`, design not committed | `PublishDesign` |
| `breakdown`, design committed | `DoBreakdown` |
| `implementation`, task `pending` | `StartTask` |
| `implementation`, task `implementing` | `DoImplement` |
| `implementation`, task `reviewing` | `DoReview`, for the task's current stage |
| `implementation`, task `finalizing` | `FinalizeTask` |
| `implementation`, no unfinished task | `EvaluateProduct` for standard builds or `MeasureCandidate` for improvements |
| `delivery` | `Deliver` |

All three functions are pure, so the whole workflow can be tested with tables and without agents, git or a database.

## store

```go
type Store interface {
    CreateProject(ctx context.Context, p project.Project, ev project.Event) error
    ListProjects(ctx context.Context) ([]project.Summary, error)
    Work(ctx context.Context, id string) (project.Records, error) // active workflow and turn inputs
    Snapshot(ctx context.Context, id string) (project.Snapshot, error)
    Records(ctx context.Context, id string) (project.Records, error) // snapshot inputs and runs together
    ActiveProjectIDs(ctx context.Context) ([]string, error)

    // Commit applies a workflow change and its events in one transaction.
    // Archiving a build also ends its planner conversation.
    // It returns ErrStale if the project's state_version is not c.BaseVersion.
    Commit(ctx context.Context, id string, c project.Change) error

    // UpdateDetails changes the name and notes without affecting the workflow,
    // and records the event.
    UpdateDetails(ctx context.Context, id string, d project.Details, ev project.Event) error

    // Run changes also record an event, so the UI sees them live.
    CreateRun(ctx context.Context, r project.Run, ev project.Event) error
    UpdateRun(ctx context.Context, r project.Run, ev project.Event) error
    // RecordUsage saves a turn's time, tokens, cost and conversation, and until
    // when the agent is held if the turn met a usage limit. It does not depend
    // on state_version, so a discarded result is still accounted for.
    RecordUsage(ctx context.Context, runID string, u project.RunUsage, c project.Conversation) error
    InterruptOpenRuns(ctx context.Context) error // called once at startup

    // Read-only queries for the UI.
    Run(ctx context.Context, id string) (project.Run, error)
    Runs(ctx context.Context, projectID string) ([]project.Run, error)
    Rounds(ctx context.Context, projectID string) ([]project.QuestionRound, error)
    Revisions(ctx context.Context, projectID string) ([]project.DesignRevision, error) // with comments
    History(ctx context.Context, projectID string) ([]project.HistoryEntry, error)     // oldest first
    Conversation(ctx context.Context, k project.ConversationKey) (project.Conversation, error)
    LastEventID(ctx context.Context) (int64, error)
    RunFolder(ctx context.Context, runID string) (string, error)
    EventsAfter(ctx context.Context, afterID int64, limit int) ([]project.Event, error)
    ProjectEvents(ctx context.Context, projectID string, beforeID int64, limit int) ([]project.Event, error)

    Close() error
}
```

`Change` carries everything a transition can write: new project state, a question round, a revision, design comments and their responses, tasks, findings and the finished run. Conversations are saved by `RecordUsage` instead, so that they survive a discarded result. One method for all transitions keeps the atomic step in a single place.

Live updates read the latest event ID with one indexed maximum query. Each log poll uses a single join from the run to its project folder. Both operations avoid loading the project workflow.

## workspace

```go
type Workspace interface {
    Create(p project.Project) error
    ProjectDir(p project.Project) string
    RepoDir(p project.Project) string
    PlannerDir(p project.Project) (string, func(), error)
    MarkReset(p project.Project, sha string) error
    PendingReset(p project.Project) (bool, error)
    ClearReset(p project.Project) error

    // RunDir names a run's directory. Prompts contain its output path, so it is
    // known before NewRun. It also gives access to the saved prompt.
    RunDir(p project.Project, runID string) RunDir
    // NewRun creates a run directory and saves the prompt.
    NewRun(p project.Project, runID, prompt string) (RunDir, error)

    // Use the same RunDir.Files() for validation and import to keep the checked bytes.
    ImportDesign(p project.Project, output OutputFiles, revision int, files []string) error
    ImportTasks(p project.Project, output OutputFiles, build int, files []string) error
    SaveApproval(p project.Project, build int, revision project.DesignRevision) error
    PublishDesign(p project.Project, build int, revision project.DesignRevision) error

    ReadDesign(p project.Project, build int, revision project.DesignRevision, path string) ([]byte, error)
    ReadTask(p project.Project, build int, path string) ([]byte, error)
    OpenLog(p project.Project, runID string) (io.ReadSeekCloser, error)
}
```

File names come from agents and URLs, so they are untrusted. Access goes through `os.Root`, which blocks paths and links that leave the folder. Only regular `.md` files up to 1 MB are imported. Git reserves `.git` at any depth, including case variants.

## gitops

Wraps the `git` command.

```go
func Probe(ctx context.Context, src Source) (RemoteInfo, error)  // reachable? empty? branches?
func Init(ctx context.Context, dir string) (sha string, err error)
func Clone(ctx context.Context, src Source, dir, base, workBranch string) (baseSHA string, err error)
func PlannerCheckout(ctx context.Context, src, dir, sha, docs string) error
func CheckDocuments(ctx context.Context, dir, sha, prefix string, files []string) error
func CheckContinuation(ctx context.Context, dir, branch, sha, design string) error
func CommitDesign(ctx context.Context, dir, message string) (string, error)
func Checkpoint(ctx context.Context, dir, message string) (sha string, err error) // no-op if clean
func Stage(ctx context.Context, dir, path string) error          // checkpoint it even if it is ignored
func KeepExact(ctx context.Context, dir, path string) error      // no conversion by attributes; repeat after each turn
func ResetTo(ctx context.Context, dir, sha string) error         // keeps ignored files
func RestorePath(ctx context.Context, dir, sha, path string) error
func Squash(ctx context.Context, dir, baseSHA, message string) (sha string, err error)
func Push(ctx context.Context, dir string, dst Source, branch, sha string) error
```

`Source` is a URL plus an optional token. Safety rules:

- **The token never touches disk or a command line.** It is passed as an HTTP header through git's environment-based config, limited to `https://github.com/`. A push with a token uses https even if the repo was given with an ssh URL, so it has the access that was checked when the project was created.
- **Commands using the token never run in a repo that agents can write to**, since an agent could plant hooks or config there. Cloning happens before any agent runs. `Push` leaves the checkout untouched and makes a temporary bare clone, which carries over neither hooks nor config, and pushes from that.
- **Every other git command** runs with hooks disabled and without the token in its environment.
- **With a token, git contacts the address that was checked.** The user's own `insteadOf` settings don't apply, and redirects are not followed with the token. If a repo on GitHub was renamed, git is given its new address, as long as that is on GitHub too.
- **Only** `https`, `ssh` and local paths are accepted as sources.

`Checkpoint` stages everything except new files that the repo ignores, including changes the agent committed itself. `ResetTo` keeps ignored files such as `node_modules`, so dependencies aren't reinstalled each turn. The engine uses `KeepExact` for the approved design, so that an agent can't change it by adding attributes that convert files.

## hosting

```go
type Provider interface {
    Name() string
    Match(repoURL string) (Repo, bool)
    CheckPush(ctx context.Context, r Repo) error
    CheckTarget(ctx context.Context, r Repo, head, base string) error
    // Recheck the base and update an existing pull request or create one.
    OpenPR(ctx context.Context, r Repo, pr PullRequest) (url string, err error)
}
```

GitHub is the only implementation, using `go-github` and `GITHUB_TOKEN`. Local delivery skips the GitHub write check. Without a token, repository probes and clones use Git’s noninteractive credentials.

## agent and roles

See [04-agents.md](04-agents.md). `agent` knows how to run a turn and nothing about projects. `roles` turns project state into a prompt, and an output directory into a checked result.

## engine

```go
func New(d Deps) *Engine
func (e *Engine) Start(ctx context.Context) error // recover, then run active projects
func (e *Engine) Wake(projectID string)           // state changed; look again
func (e *Engine) Interrupt(projectID string)      // stop the current turn
func (e *Engine) Stop(ctx context.Context) error
```

The worker reads the workflow and prompt inputs together through `Store.Work`. It loads the active build's rounds and revisions plus the last of each from the previous build for numbering. It reads the runs for the current action, or the entire session when a spending limit applies. Archived cycles supply decisions, commit IDs and proposals. Full logs and diffs remain available through `Records`.

At most one worker goroutine runs per project. Its loop follows these steps.

```
loop:
  records = Work(projectID)
  snapshot = records.Snapshot()
  action = Next(snapshot)
  if Wait: finish a reset that is still due, then exit the worker
  result = perform(action)
  commit the result, or record the failure
  if ErrStale: retry after steering alone, otherwise discard the result
```

For an agent turn, `perform` does the following:

1. Reset the repo to the checkpoint (implementer and reviewer only).
2. Build the prompt and create the run as `queued`.
3. Wait for a slot from that agent's gate, then mark the run `running`.
4. Call the agent with a timeout, measuring how long it runs.
5. Save time, tokens, cost and conversation, whatever the outcome.
6. Check the output with `roles` and import files.
7. Commit the results, the new state and the finished run together.

A wake that arrives while a worker is exiting must start it again, so worker registration and the wake flag share one lock.

**Gate.** Each agent has its own gate that limits concurrent turns and can be held until a given time after a usage limit. Agents have separate quotas, so one being held doesn't affect the others.

**Shutdown.** Stop accepting requests, cancel running turns, wait briefly, then exit. Those turns are marked `interrupted` and repeated on the next start.

## control

Holds one method for each human action and query. Commands follow one pattern: load the snapshot, call `project.Apply`, commit, then wake or interrupt the engine. It also performs the creation checks listed under [Setup](01-workflow.md#setup).

The actor is taken from the request context. Nothing sets it yet, so it is always `local`. When login is added, `server` will put the user there, and nothing else has to change.

The registry identifies test agents by their optional `TestOnly` method. Creation and delivery preview use the same check across all three roles. The workflow receives a `DryRun` decision and stores the delivery mode with the project. Agent names on existing projects stay fixed. A worker that encounters a disabled role stops before running another action.

## Configuration

| Variable | Default | Purpose |
|---|---|---|
| `PORT` | `8090` | Always bound to `127.0.0.1` |
| `DATA_DIR` | `~/projectbuilder` | Database and project folders |
| `GITHUB_TOKEN` | none | Optional for GitHub HTTPS clones, required for pull request delivery |
| `DEFAULT_PLANNER`, `DEFAULT_IMPLEMENTER`, `DEFAULT_REVIEWER` | `codex`, `codex`, `claude` | Preselected in the form |
| `CLAUDE_MODEL`, `CODEX_MODEL`, `AGY_MODEL` | `claude-opus-5-6`, `gpt-6.3-astra`, `gemini-4-neon-xhigh` | Model for each CLI |
| `AGENT_TIMEOUT` | `60m` | Limit for one turn |
| `MAX_CONCURRENCY` | `2` | Simultaneous turns per agent |
| `LIMIT_COOLDOWN` | `1h` | Hold time when a usage limit gives no reset time |
| `ENABLE_SIMULATED_AGENT` | `false` | Register the simulator. The development launcher defaults to true. |
| `SIMULATED_DELAY` | `2s` | Duration of a simulated turn |
| `ALLOW_SIMULATED_DELIVERY` | `false` | Push simulated work for real; only for testing on a throwaway repo |

The limits in `project` allow five correctness reviews per task, five full correctness reviews per build and three full cleanup reviews per build. Failed turns have a separate three-attempt limit.

## Testing

| Level | What it covers |
|---|---|
| `project` | Tables for `Next`, `Apply` and `Advance`, including every disallowed command |
| `store/sqlite` | Schema initialization, reopening, round trips and stale versions |
| `gitops` | Real git against temporary local repos, including planted hooks |
| `hosting` | A fake GitHub HTTP server |
| `agent/cli` | Processes left in other groups and sessions, after the end, a cancellation and a killed server |
| `agent/claude`, `agent/codex`, `agent/agy` | Fake programs that print what the real ones do |
| `agent/pricing` | Each token type, unknown models, running totals across resumed and failed turns |
| `engine` | Full projects with the simulated agent, real git and a temporary database |
| Accounting | Failed, paused, cancelled and discarded turns keep their time and cost, and totals count each turn once |
| Recovery | Stop the engine before and after each commit point, restart, and check that the project finishes correctly |

## Main dependencies

Standard library `net/http` for routing, `modernc.org/sqlite` (no C compiler needed), `google/go-github` and `google/uuid`. These three are already used in codey. `yuin/goldmark` parses the agents' Markdown, and `gzuidhof/tygo` generates the TypeScript types.
