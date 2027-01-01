package server

import (
	"time"

	"github.com/pliu/projectbuilder/internal/project"
)

// The types below are the API's JSON. web/src/api/types.ts is generated from this
// file by "make generate".

// Meta is the answer to GET /api/meta.
type Meta struct {
	BuildReviewers []string      `json:"build_reviewers"` // for projects with real agents
	Agents         []AgentStatus `json:"agents"`
	Defaults       Agents        `json:"defaults"`
	HasGitHubToken bool          `json:"has_github_token"`
}

type AgentStatus struct {
	Name      string `json:"name"`
	Available bool   `json:"available"`
	TestOnly  bool   `json:"test_only"`
}

// Agents names the agent for each role.
type Agents struct {
	Planner     string `json:"planner"`
	Implementer string `json:"implementer"`
	Reviewer    string `json:"reviewer"`
}

// DeliveryPreview is computed locally from the proposed source and agents.
type DeliveryPreview struct {
	Kind       project.DeliveryKind `json:"kind"`
	Repository string               `json:"repository"`
}

// ProjectSummary is a project in the list.
type ProjectSummary struct {
	ID            string           `json:"id"`
	Name          string           `json:"name"`
	Phase         project.Phase    `json:"phase"`
	RunState      project.RunState `json:"run_state"`
	TasksTotal    int              `json:"tasks_total"`
	TasksFinished int              `json:"tasks_finished"`
	HasIssues     bool             `json:"has_issues"`
	Blank         bool             `json:"blank"` // nothing is built yet, and there was nothing to start from
	CurrentRun    *CurrentRun      `json:"current_run"`
	Usage         Usage            `json:"usage"`
	UpdatedAt     time.Time        `json:"updated_at"`
}

// CurrentRun says who is working on a project in the list, or what it waits for.
type CurrentRun struct {
	Agent     string            `json:"agent"`
	Status    project.RunStatus `json:"status"`
	NotBefore *time.Time        `json:"not_before"`
}

// Project is everything the project page needs except document text.
type Project struct {
	BuildReviewers    []string                `json:"build_reviewers"`
	Version           int                     `json:"version"`
	Work              Work                    `json:"work"`
	Spent             float64                 `json:"spent"`
	Unknown           bool                    `json:"unknown"`
	Accepted          int                     `json:"accepted"`
	Stopping          bool                    `json:"stopping"`
	TasksTotal        int                     `json:"tasks_total"`
	TasksFinished     int                     `json:"tasks_finished"`
	HasIssues         bool                    `json:"has_issues"`
	Blank             bool                    `json:"blank"`
	Builds            []Build                 `json:"builds"`
	ID                string                  `json:"id"`
	Name              string                  `json:"name"`
	Notes             string                  `json:"notes"`
	Folder            string                  `json:"folder"`
	Source            Source                  `json:"source"`
	Agents            Agents                  `json:"agents"`
	Phase             project.Phase           `json:"phase"`
	RunState          project.RunState        `json:"run_state"`
	Error             string                  `json:"error"`
	AllowedOperations []project.WorkOperation `json:"allowed_operations"`
	AllowedActions    []project.ActionName    `json:"allowed_actions"`
	CurrentRun        *Run                    `json:"current_run"`
	CurrentRuns       []Run                   `json:"current_runs"`
	Rounds            []Round                 `json:"rounds"`
	Revisions         []Revision              `json:"revisions"`
	BuildReviews      []Task                  `json:"build_reviews"`
	Tasks             []Task                  `json:"tasks"`
	Usage             Usage                   `json:"usage"`
	UsageByRole       map[project.Role]Usage  `json:"usage_by_role" tstype:"{ [K in Role]?: Usage }"`
	UsageByAgent      map[string]Usage        `json:"usage_by_agent"`
	Delivery          Delivery                `json:"delivery"`
	UpdatedAt         time.Time               `json:"updated_at"`
}

// Build is one brief, its history boundaries and its commit range.
type Build struct {
	Number     int        `json:"number"`
	Brief      string     `json:"brief"`
	Revision   int        `json:"revision"`
	LastTask   int        `json:"last_task"`
	PRURL      string     `json:"pr_url"`
	FinishedAt *time.Time `json:"finished_at"`
}

type Source struct {
	Kind       project.SourceKind `json:"kind"`
	URL        string             `json:"url"`
	BaseBranch string             `json:"base_branch"`
	WorkBranch string             `json:"work_branch"`
}

type Delivery struct {
	Kind    project.DeliveryKind `json:"kind"`
	PRURL   string               `json:"pr_url"`
	PRTitle string               `json:"pr_title"`
	PRBody  string               `json:"pr_body"`
}

// Usage sums turns. The unknown counts say how many turns a sum leaves out.
type Usage struct {
	Turns           int     `json:"turns"`
	DurationMS      int64   `json:"duration_ms"`
	CostUSD         float64 `json:"cost_usd"`
	UnknownDuration int     `json:"unknown_duration"`
	UnknownCost     int     `json:"unknown_cost"`
	Simulated       bool    `json:"simulated"`
	Estimated       bool    `json:"estimated"`
}

// Round is a batch of questions.
type Round struct {
	Number     int        `json:"number"`
	Questions  []Question `json:"questions"`
	AnsweredAt *time.Time `json:"answered_at"`
}

type Question struct {
	ID      string   `json:"id"`
	Text    string   `json:"text"`
	Why     string   `json:"why"`
	Options []string `json:"options"`
	Answer  string   `json:"answer"`
}

// Revision is a version of the design.
type Revision struct {
	Number    int              `json:"number"`
	Summary   string           `json:"summary"`
	Documents []Document       `json:"documents"`
	Hashes    []string         `json:"hashes"`
	Comments  []Comment        `json:"comments"`
	CreatedAt time.Time        `json:"created_at"`
	Decision  project.Decision `json:"decision"`
	DecidedAt *time.Time       `json:"decided_at"`
	DecidedBy string           `json:"decided_by"`
}

type Document struct {
	Path  string `json:"path"`
	Title string `json:"title"`
}

// Comment is feedback on a document, or on the whole design if that is empty. The
// response is empty until a later revision responds to it.
type Comment struct {
	ID               string                 `json:"id"`
	Document         string                 `json:"document"`
	Body             string                 `json:"body"`
	ResponseAction   project.ResponseAction `json:"response_action" tstype:"ResponseAction | ''"`
	ResponseNote     string                 `json:"response_note"`
	ResponseRevision int                    `json:"response_revision"`
}

// Task includes open defect summaries. TaskDetails adds the document and full reviews.
type Task struct {
	AfterTask    int                `json:"after_task"`
	Build        int                `json:"build"`
	Defects      []Defect           `json:"defects"`
	Number       int                `json:"number"`
	Title        string             `json:"title"`
	Status       project.TaskStatus `json:"status"`
	Stage        project.Stage      `json:"stage"`
	Iteration    int                `json:"iteration"`
	OpenCleanups int                `json:"open_cleanups"`
	Commit       string             `json:"commit"`
	Usage        Usage              `json:"usage"`
}

// Defect describes an unresolved defect without loading a task document.
type Defect struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	File  string `json:"file"`
	Line  int    `json:"line"`
}

// TaskDetails is the answer to GET /api/projects/{id}/tasks/{number}.
type TaskDetails struct {
	Task       `tstype:",extends"`
	Document   string      `json:"document"`
	Iterations []Iteration `json:"iterations"`
}

// Iteration is one pass through a review loop, with every finding of its review.
type Iteration struct {
	ReviewComplete bool          `json:"review_complete"`
	AfterTask      int           `json:"after_task"`
	Task           int           `json:"task"`
	TaskTitle      string        `json:"task_title"`
	Stage          project.Stage `json:"stage"`
	Iteration      int           `json:"iteration"`
	Implementer    *Run          `json:"implementer"`
	Reviewers      []Run         `json:"reviewers"`
	Findings       []Finding     `json:"findings"`
}

type Finding struct {
	ID             string                 `json:"id"`
	Kind           project.FindingKind    `json:"kind"`
	Title          string                 `json:"title"`
	Body           string                 `json:"body"`
	File           string                 `json:"file"`
	Line           int                    `json:"line"`
	ResponseAction project.ResponseAction `json:"response_action" tstype:"ResponseAction | ''"`
	ResponseNote   string                 `json:"response_note"`
}

// Run is one attempt at an agent turn. What is unknown is null.
type Run struct {
	Build             int                `json:"build"`
	Batch             int                `json:"batch"`
	ID                string             `json:"id"`
	Kind              project.RunKind    `json:"kind"`
	Agent             string             `json:"agent"`
	Status            project.RunStatus  `json:"status"`
	Task              int                `json:"task"` // 0 for turns without a task
	Stage             project.Stage      `json:"stage" tstype:"Stage | ''"`
	Iteration         int                `json:"iteration"`
	NotBefore         *time.Time         `json:"not_before"`
	Summary           string             `json:"summary"`
	Error             string             `json:"error"`
	StartedAt         *time.Time         `json:"started_at"`
	FinishedAt        *time.Time         `json:"finished_at"`
	DurationMS        *int64             `json:"duration_ms"`
	Model             string             `json:"model"`
	InputTokens       *int64             `json:"input_tokens"`
	CachedInputTokens *int64             `json:"cached_input_tokens"`
	CacheWriteTokens  *int64             `json:"cache_write_tokens"`
	OutputTokens      *int64             `json:"output_tokens"`
	CostUSD           *float64           `json:"cost_usd"`
	CostSource        project.CostSource `json:"cost_source" tstype:"CostSource | ''"`
}

// RunDetails is the answer to GET /api/runs/{id}.
type RunDetails struct {
	Prompt string `json:"prompt"`
}

// HistoryEntry is one exchange. Planner identifies the source of a round or revision.
type HistoryEntry struct {
	Planner   *Run       `json:"planner"`
	At        time.Time  `json:"at"`
	Round     *Round     `json:"round"`
	Revision  *Revision  `json:"revision"`
	Iteration *Iteration `json:"iteration"`
	Event     *Event     `json:"event"`
}

// Event is an entry in the timeline. Its task is the one that was being worked on, or 0.
type Event struct {
	ID        int64             `json:"id"`
	Type      project.EventType `json:"type"`
	Message   string            `json:"message"`
	Actor     string            `json:"actor"`
	CreatedAt time.Time         `json:"created_at"`
	Task      int               `json:"task"`
}

// LiveEvent is the data of a message in GET /api/events. Its id is the message's.
type LiveEvent struct {
	ProjectID string            `json:"project_id"`
	Type      project.EventType `json:"type"`
}

// ErrorResponse is the body of every error.
type ErrorResponse struct {
	Error ErrorDetails `json:"error"`
}

type ErrorDetails struct {
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Fields  map[string]string `json:"fields"`
}

// WorkSettings holds the owner's brief, or if the agents are to discover work, the
// direction and scope for that.
type WorkSettings struct {
	Discover  bool   `json:"discover"`
	Mission   string `json:"mission"`
	Scope     string `json:"scope"`
	Delegated bool   `json:"delegated"`
	Check     string `json:"check"`
}

type Proposal struct {
	SuggestedBy  []string               `json:"suggested_by"`
	Dependencies []string               `json:"dependencies"`
	Priority     string                 `json:"priority"`
	Rationale    string                 `json:"rationale"`
	ID           string                 `json:"id"`
	Title        string                 `json:"title"`
	Evidence     string                 `json:"evidence"`
	Benefit      string                 `json:"benefit"`
	Effort       string                 `json:"effort"`
	Criteria     []string               `json:"criteria"`
	Status       project.ProposalStatus `json:"status"`
}

type Measurement struct {
	Exit         int    `json:"exit"`
	Log          string `json:"log"`
	Milliseconds int64  `json:"milliseconds"`
	Screenshot   string `json:"screenshot"`
}

type BatchItem struct {
	Proposal string             `json:"proposal"`
	Brief    string             `json:"brief"`
	Status   project.ItemStatus `json:"status"`
	Removed  bool               `json:"removed"`
}
type DesignEdit struct {
	File       string `json:"file"`
	Summary    string `json:"summary"`
	Reason     string `json:"reason"`
	Diff       string `json:"diff"`
	Cumulative string `json:"cumulative"`
}

type Correction struct {
	Revision      int                     `json:"revision"`
	Task          int                     `json:"task"`
	AfterTask     int                     `json:"after_task"`
	Stage         project.Stage           `json:"stage"`
	Iteration     int                     `json:"iteration"`
	Base          string                  `json:"base"`
	Checkpoint    string                  `json:"checkpoint"`
	Commit        string                  `json:"commit"`
	Proposer      string                  `json:"proposer"`
	ProposedAt    time.Time               `json:"proposed_at"`
	OwnerQuestion string                  `json:"owner_question"`
	Files         []DesignEdit            `json:"files"`
	Reviewer      string                  `json:"reviewer"`
	Review        string                  `json:"review"`
	ReviewedAt    *time.Time              `json:"reviewed_at"`
	State         project.CorrectionState `json:"state"`
	Owner         string                  `json:"owner"`
	Note          string                  `json:"note"`
	DecidedAt     *time.Time              `json:"decided_at"`
}

type Batch struct {
	Corrections []Correction `json:"corrections"`
	Items       []BatchItem  `json:"items"`
	Feedback    []string     `json:"feedback"`
	Verify      string       `json:"verify"`

	Session   string       `json:"session"`
	Number    int          `json:"number"`
	Settings  WorkSettings `json:"settings"`
	Base      string       `json:"base"`
	Build     int          `json:"build"`
	Candidate string       `json:"candidate"`
	Critique  string       `json:"critique"`
	Proposals []Proposal   `json:"proposals"`

	Before     *Measurement          `json:"before"`
	After      *Measurement          `json:"after"`
	Diff       string                `json:"diff"`
	Verdict    project.Verdict       `json:"verdict" tstype:"Verdict | ''"`
	Evaluation string                `json:"evaluation"`
	Evidence   []string              `json:"evidence"`
	Decision   project.BatchDecision `json:"decision" tstype:"BatchDecision | ''"`
	Reason     string                `json:"reason"`
	Escalation string                `json:"escalation"`
}

type Work struct {
	Operation project.WorkOperation `json:"operation" tstype:"'' | 'sync' | 'publish'"`
	Stage     project.WorkStage     `json:"stage"`
	Batches   []Batch               `json:"batches"`
}
