package server

import (
	"time"

	"github.com/pliu/projectbuilder/internal/project"
)

// The types below are the API's JSON. web/src/api/types.ts is generated from this
// file by "make generate".

// Meta is the answer to GET /api/meta.
type Meta struct {
	Reviews        Reviews       `json:"reviews"`
	Agents         []AgentStatus `json:"agents"`
	Defaults       Agents        `json:"defaults"`
	HasGitHubToken bool          `json:"has_github_token"`
}

type AgentStatus struct {
	Name      string `json:"name"`
	Available bool   `json:"available"`
	TestOnly  bool   `json:"test_only"`
}

// Reviews gives the real review policy in Meta and resolved roles in Project.
type Reviews struct {
	TaskReviewer     string   `json:"task_reviewer"`
	BuildReviewers   []string `json:"build_reviewers"`
	BuildImplementer string   `json:"build_implementer"`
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
	Error         string           `json:"error"`
	TasksTotal    int              `json:"tasks_total"`
	TasksFinished int              `json:"tasks_finished"`
	HasIssues     bool             `json:"has_issues"`
	CurrentRun    *Run             `json:"current_run"`
	Usage         Usage            `json:"usage"`
	CreatedAt     time.Time        `json:"created_at"`
	UpdatedAt     time.Time        `json:"updated_at"`
}

// Project is everything the project page needs except document text.
type Project struct {
	Reviews             Reviews                        `json:"reviews"`
	Version             int                            `json:"version"`
	Improvement         *Improvement                   `json:"improvement"`
	Spent               float64                        `json:"spent"`
	Unknown             bool                           `json:"unknown"`
	Accepted            int                            `json:"accepted"`
	RecoveryPending     bool                           `json:"recovery_pending"`
	TasksTotal          int                            `json:"tasks_total"`
	TasksFinished       int                            `json:"tasks_finished"`
	HasIssues           bool                           `json:"has_issues"`
	Builds              []Build                        `json:"builds"`
	ID                  string                         `json:"id"`
	Name                string                         `json:"name"`
	Brief               string                         `json:"brief"`
	Notes               string                         `json:"notes"`
	Folder              string                         `json:"folder"`
	Source              Source                         `json:"source"`
	Agents              Agents                         `json:"agents"`
	Phase               project.Phase                  `json:"phase"`
	RunState            project.RunState               `json:"run_state"`
	Error               string                         `json:"error"`
	AllowedImprovements []project.ImprovementOperation `json:"allowed_improvements"`
	AllowedActions      []project.ActionName           `json:"allowed_actions"`
	CurrentRun          *Run                           `json:"current_run"`
	CurrentRuns         []Run                          `json:"current_runs"`
	Rounds              []Round                        `json:"rounds"`
	Revisions           []Revision                     `json:"revisions"`
	BuildReviews        []Task                         `json:"build_reviews"`
	Tasks               []Task                         `json:"tasks"`
	Usage               Usage                          `json:"usage"`
	UsageByRole         map[string]Usage               `json:"usage_by_role"`
	UsageByAgent        map[string]Usage               `json:"usage_by_agent"`
	Delivery            Delivery                       `json:"delivery"`
	CreatedAt           time.Time                      `json:"created_at"`
	UpdatedAt           time.Time                      `json:"updated_at"`
	FinishedAt          *time.Time                     `json:"finished_at"`
}

// ProductReview is the latest whole-product evaluation of a standard build.
type ProductReview struct {
	Commit   string          `json:"commit"`
	Verdict  project.Verdict `json:"verdict"`
	Summary  string          `json:"summary"`
	Evidence []string        `json:"evidence"`
}

// Build is one brief, its history boundaries and its commit range.
type Build struct {
	ProductReview *ProductReview `json:"product_review"`
	Number        int            `json:"number"`
	Brief         string         `json:"brief"`
	StartSHA      string         `json:"start_sha"`
	EndSHA        string         `json:"end_sha"`
	LastRound     int            `json:"last_round"`
	Revision      int            `json:"revision"`
	LastTask      int            `json:"last_task"`
	PRURL         string         `json:"pr_url"`
	PRTitle       string         `json:"pr_title"`
	PRBody        string         `json:"pr_body"`
	FinishedAt    *time.Time     `json:"finished_at"`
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
	CreatedAt  time.Time  `json:"created_at"`
	AnsweredAt *time.Time `json:"answered_at"`
	AnsweredBy string     `json:"answered_by"`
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
	Author           string                 `json:"author"`
	CreatedAt        time.Time              `json:"created_at"`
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
	OpenDefects  int                `json:"open_defects"`
	OpenCleanups int                `json:"open_cleanups"`
	Commit       string             `json:"commit"`
	Usage        Usage              `json:"usage"`
	StartedAt    *time.Time         `json:"started_at"`
	FinishedAt   *time.Time         `json:"finished_at"`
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
	ReviewComplete      bool          `json:"review_complete"`
	AfterTask           int           `json:"after_task"`
	Task                int           `json:"task"`
	TaskTitle           string        `json:"task_title"`
	Stage               project.Stage `json:"stage"`
	Iteration           int           `json:"iteration"`
	Implementer         *Run          `json:"implementer"`
	Reviewer            *Run          `json:"reviewer"`
	AdditionalReviewers []Run         `json:"additional_reviewers"`
	Findings            []Finding     `json:"findings"`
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
	Session           string             `json:"session"`
	ID                string             `json:"id"`
	Kind              project.RunKind    `json:"kind"`
	Agent             string             `json:"agent"`
	Status            project.RunStatus  `json:"status"`
	Task              int                `json:"task"` // 0 for planner turns
	Stage             project.Stage      `json:"stage" tstype:"Stage | ''"`
	Iteration         int                `json:"iteration"`
	NotBefore         *time.Time         `json:"not_before"`
	Summary           string             `json:"summary"`
	Error             string             `json:"error"`
	CreatedAt         time.Time          `json:"created_at"`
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
	Run    `tstype:",extends"`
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

type ImprovementSettings struct {
	Mission   string `json:"mission"`
	Scope     string `json:"scope"`
	Delegated bool   `json:"delegated"`

	Check string `json:"check"`
}

type Proposal struct {
	Dependencies []string `json:"dependencies"`
	Priority     string   `json:"priority"`
	Rationale    string   `json:"rationale"`
	ID           string   `json:"id"`
	Title        string   `json:"title"`
	Evidence     string   `json:"evidence"`
	Benefit      string   `json:"benefit"`
	Effort       string   `json:"effort"`
	Criteria     []string `json:"criteria"`
	Status       string   `json:"status"`
	Reason       string   `json:"reason"`
}

type Measurement struct {
	Exit         int    `json:"exit"`
	Log          string `json:"log"`
	Milliseconds int64  `json:"milliseconds"`
	Screenshot   string `json:"screenshot"`
}

type BatchItem struct {
	Proposal   string   `json:"proposal"`
	Brief      string   `json:"brief"`
	Requires   []int    `json:"requires"`
	Status     string   `json:"status"`
	Checkpoint string   `json:"checkpoint"`
	Commit     string   `json:"commit"`
	Summary    string   `json:"summary"`
	Evidence   []string `json:"evidence"`
	FirstTask  int      `json:"first_task"`
	LastTask   int      `json:"last_task"`
	Repairs    int      `json:"repairs"`
}
type Batch struct {
	Items    []BatchItem `json:"items"`
	Index    int         `json:"index"`
	Repairs  int         `json:"repairs"`
	Feedback []string    `json:"feedback"`
	Verify   string      `json:"verify"`

	Session   string              `json:"session"`
	Number    int                 `json:"number"`
	Settings  ImprovementSettings `json:"settings"`
	Base      string              `json:"base"`
	Build     int                 `json:"build"`
	Candidate string              `json:"candidate"`
	Critique  string              `json:"critique"`
	Ranking   string              `json:"ranking"`
	Proposals []Proposal          `json:"proposals"`

	Brief      string                `json:"brief"`
	Before     *Measurement          `json:"before"`
	After      *Measurement          `json:"after"`
	Diff       string                `json:"diff"`
	Verdict    project.Verdict       `json:"verdict"`
	Evaluation string                `json:"evaluation"`
	Evidence   []string              `json:"evidence"`
	Decision   project.BatchDecision `json:"decision"`
	Reason     string                `json:"reason"`
}

type Improvement struct {
	Stage   project.ImprovementStage `json:"stage"`
	Batches []Batch                  `json:"batches"`

	StopReason  string `json:"stop_reason"`
	Unpublished []int  `json:"unpublished"`
}
