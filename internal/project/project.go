// Package project defines the domain types and decides the whole workflow in
// three pure functions: Next, Apply and Advance.
package project

import (
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
)

// Limits on the review loops and on automatic retries.
const (
	MaxCorrectnessIterations = 3
	MaxCleanupIterations     = 3
	MaxAttempts              = 3
)

// Phase is where a project is in the process.
type Phase string

const (
	PhaseSetup          Phase = "setup"
	PhasePlanning       Phase = "planning"
	PhaseApproval       Phase = "approval"
	PhaseBreakdown      Phase = "breakdown"
	PhaseImplementation Phase = "implementation"
	PhaseDelivery       Phase = "delivery"
	PhaseCompleted      Phase = "completed"
	PhaseCancelled      Phase = "cancelled"
)

// RunState says whether anything is happening in the current phase.
type RunState string

const (
	StateActive   RunState = "active"   // the engine has work to do
	StateWaiting  RunState = "waiting"  // a human must answer or review
	StatePaused   RunState = "paused"   // a human paused it
	StateFailed   RunState = "failed"   // a human must retry or cancel
	StateFinished RunState = "finished" // this build has ended
)

// SourceKind is what a project starts from.
type SourceKind string

const (
	SourceNew SourceKind = "new"
	SourceGit SourceKind = "git"
)

// DeliveryKind is what happens to the finished work.
type DeliveryKind string

const (
	DeliveryNone        DeliveryKind = "none"         // stays on main in the project folder
	DeliveryLocalBranch DeliveryKind = "local_branch" // stays on the work branch
	DeliveryDryRun      DeliveryKind = "dry_run"      // a pull request is prepared but not opened
	DeliveryPullRequest DeliveryKind = "pull_request"
)

// Role is a part an agent plays. Each role has its own conversation.
type Role string

const (
	RoleCritic          Role = "critic"
	RoleEvaluator       Role = "evaluator"
	RolePlanner         Role = "planner"
	RoleImplementer     Role = "implementer"
	RoleReviewer        Role = "reviewer"
	RoleCleanupReviewer Role = "cleanup_reviewer"
)

// Agents holds project choices. The engine routes real task reviews and full build reviews separately.
type Agents struct {
	Planner, Implementer, Reviewer string
}

// For returns the agent that plays a role.
func (a Agents) For(r Role) string {
	switch r {
	case RolePlanner:
		return a.Planner
	case RoleImplementer:
		return a.Implementer
	default:
		return a.Reviewer
	}
}

// Details can be edited at any time without affecting the workflow.
type Details struct {
	Name  string
	Notes string // for the user; never sent to agents
}

// Project is one project's workflow state. A zero time means "not yet".
type Project struct {
	ProductReview *ProductReview
	Improvement   *Improvement
	ID            string
	Slug          string
	DirName       string // folder name, unique
	Details
	Brief string

	Source     SourceKind
	RepoURL    string // empty for a new project
	BaseBranch string // empty for a new project
	BaseSHA    string // commit the work starts from
	WorkBranch string
	// The latest accepted result: build 0 is the imported repository.
	AcceptedBuild int
	AcceptedSHA   string
	Agents        Agents

	Phase           Phase
	State           RunState
	Error           string // why it failed; empty otherwise
	Guidance        string // from the last retry, until a turn succeeds
	Attempt         int    // failed attempts at the current action
	CurrentRevision int    // 0 until a design exists
	DesignCommit    string

	Delivery DeliveryKind
	PRURL    string
	PRTitle  string
	PRBody   string

	Version    int // increases with every workflow change
	CreatedAt  time.Time
	UpdatedAt  time.Time
	FinishedAt time.Time
}

// QuestionRound is a batch of questions that are answered together.
type QuestionRound struct {
	ID         string
	ProjectID  string
	Number     int
	Questions  []Question
	CreatedAt  time.Time
	AnsweredAt time.Time
}

type Question struct {
	ID      string
	Text    string
	Why     string
	Options []string
	Answer  string // empty means "use your judgment"
}

// Decision is a human's verdict on a design revision.
type Decision string

const (
	DecisionPending          Decision = "pending"
	DecisionApproved         Decision = "approved"
	DecisionChangesRequested Decision = "changes_requested"
)

type DesignRevision struct {
	ProjectID string
	Number    int
	Summary   string
	Documents []Document
	Hashes    []string // ordered path and content hashes, stored on approval
	Comments  []Comment
	CreatedAt time.Time
	Decision  Decision
	DecidedBy string
	DecidedAt time.Time
}

// Document is a Markdown file, with its path relative to the revision's folder
// or the tasks folder.
type Document struct {
	Path  string
	Title string
}

// Comment is feedback on a design revision. The planner responds to it in a
// later revision.
type Comment struct {
	ID               string
	Document         string // path; empty means the whole design
	Body             string
	ResponseAction   ResponseAction
	ResponseNote     string
	ResponseRevision int
}

// ResponseAction is how an agent dealt with a comment or a finding. It is empty
// until there is a response.
type ResponseAction string

const (
	ResponseChanged    ResponseAction = "changed"     // comments
	ResponseNotChanged ResponseAction = "not_changed" // comments
	ResponseFixed      ResponseAction = "fixed"       // findings
	ResponseDisputed   ResponseAction = "disputed"    // findings
)

// Response answers the comment or finding with the given id.
type Response struct {
	ID     string
	Action ResponseAction
	Note   string
}

// TaskStatus is a task's progress.
type TaskStatus string

const (
	TaskPending        TaskStatus = "pending"
	TaskImplementing   TaskStatus = "implementing"
	TaskReviewing      TaskStatus = "reviewing"
	TaskFinalizing     TaskStatus = "finalizing"
	TaskDone           TaskStatus = "done"
	TaskDoneWithIssues TaskStatus = "done_with_issues"
)

// Stage identifies the review loop for a task or build.
type Stage string

const (
	StageCorrectness Stage = "correctness"
	StageCleanup     Stage = "cleanup"
)

// MaxIterations returns the stage's limit.
func (s Stage) MaxIterations() int {
	if s == StageCleanup {
		return MaxCleanupIterations
	}
	return MaxCorrectnessIterations
}

type Task struct {
	ID        string
	ProjectID string
	Number    int // order, from 1, or zero for a build review
	AfterTask int // last task covered by a build review
	Document
	Status                TaskStatus
	Stage                 Stage
	Iteration             int // within the stage; one past the limit while a numbered task answers its last review
	FinalCorrectnessRound int // set when a build enters cleanup
	BaseSHA               string
	CheckpointSHA         string
	PreviousCheckpointSHA string
	CommitSHA             string
	RepairBrief           string // owner-requested task recorded inline after product review
	ImplementerSummary    string
}

// Finished reports whether no work is left on the task.
func (t Task) Finished() bool {
	return t.Status == TaskDone || t.Status == TaskDoneWithIssues
}

// FindingKind says how much a finding matters.
type FindingKind string

const (
	KindDefect  FindingKind = "defect"
	KindCleanup FindingKind = "cleanup"
)

// Finding is a problem reported by a review.
type Finding struct {
	ID             string
	TaskID         string
	Stage          Stage
	Iteration      int
	Kind           FindingKind
	Title          string
	Body           string
	File           string
	Line           int // 0 if not given
	ResponseAction ResponseAction
	ResponseNote   string
}

// Event is an entry in a project's timeline.
type Event struct {
	ID        int64 // assigned by the store
	ProjectID string
	Type      EventType
	Message   string
	Actor     string
	CreatedAt time.Time
	Task      int // number of the task being worked on, or 0; run changes have none
}

// ActorSystem is the actor of events that no human caused.
const ActorSystem = "system"

type EventType string

const (
	EventProductReview    EventType = "product_review"
	EventImprovement      EventType = "improvement"
	EventCreated          EventType = "created"
	EventRepoReady        EventType = "repo_ready"
	EventQuestionsAsked   EventType = "questions_asked"
	EventAnswered         EventType = "answered"
	EventDesignReady      EventType = "design_ready"
	EventChangesRequested EventType = "changes_requested"
	EventApproved         EventType = "approved"
	EventDesignPublished  EventType = "design_published"
	EventTasksReady       EventType = "tasks_ready"
	EventTaskStarted      EventType = "task_started"
	EventTaskImplemented  EventType = "task_implemented"
	EventTaskReviewed     EventType = "task_reviewed"
	EventTaskFinished     EventType = "task_finished"
	EventDeliveryStarted  EventType = "delivery_started"
	EventCompleted        EventType = "completed"
	EventContinued        EventType = "continued"
	EventPaused           EventType = "paused"
	EventResumed          EventType = "resumed"
	EventAttemptFailed    EventType = "attempt_failed"
	EventLimited          EventType = "limited"
	EventFailed           EventType = "failed"
	EventRetried          EventType = "retried"
	EventCancelled        EventType = "cancelled"
	EventRunChanged       EventType = "run_changed"
	EventDetailsChanged   EventType = "details_changed"
)

// Snapshot is everything the workflow rules need to know about a project.
type Snapshot struct {
	PreviousBuilds []Build // completed builds before the current one, oldest first
	Project        Project
	Round          *QuestionRound  // latest, answered or not
	Revision       *DesignRevision // latest, with its comments
	Tasks          []Task          // in order
	BuildReviews   []Task          // separate from the numbered tasks
	Findings       []Finding       // at least the open ones of every task
}

// Summary is a project as shown in the list.
type Summary struct {
	Project Project
	Progress
	CurrentRun *Run // queued or running
	Usage      UsageTotals
}

// Progress counts tasks in one build.
type Progress struct {
	TasksTotal, TasksFinished int
	HasIssues                 bool
}

// IsRepair identifies an inline, owner-requested task.
func (t Task) IsRepair() bool { return t.RepairBrief != "" }

// CurrentTask returns the first unfinished task.
func (s Snapshot) CurrentTask() (Task, bool) {
	if s.Project.Phase == PhaseCompleted {
		return Task{}, false
	}
	tasks := s.BuildTasks()
	for _, t := range tasks {
		if !t.Finished() {
			return t, true
		}
	}
	if len(tasks) > 0 {
		if r := s.ReviewAfter(tasks[len(tasks)-1].Number); r.IsBuildReview() && !r.Finished() {
			return r, true
		}
	}
	return Task{}, false
}

// OpenFindings returns the findings of the latest review of each stage.
func (s Snapshot) OpenFindings(t Task) []Finding {
	var open []Finding
	for _, f := range s.Findings {
		if f.TaskID == t.ID && t.findingOpen(f) {
			open = append(open, f)
		}
	}
	return open
}

// FindingsToAddress returns what the implementer must respond to: the findings
// of the current stage's latest review.
func (s Snapshot) FindingsToAddress(t Task) []Finding {
	return slices.DeleteFunc(s.OpenFindings(t), func(f Finding) bool { return f.Stage != t.Stage })
}

func (t Task) findingOpen(f Finding) bool {
	if t.Stage == StageCleanup && f.Stage == StageCorrectness {
		return f.Iteration == t.FinalCorrectnessRound && f.ResponseAction != ResponseFixed
	}
	if f.Stage != t.Stage {
		return false
	}
	if t.Status == TaskFinalizing || t.Finished() {
		// The last response settles a numbered task, disputes included.
		return t.IsBuildReview() && f.Iteration == t.Iteration && f.ResponseAction != ResponseFixed
	}
	if t.IsBuildReview() && t.Status == TaskImplementing {
		return f.Iteration == t.Iteration
	}
	// A reviewer reassesses all responses from the preceding round.
	return f.Iteration == t.Iteration-1
}

// Change is the result of one workflow step, written in one transaction.
// Records with an id that already exists replace the stored ones.
type Change struct {
	Publication *Build  // delivery targeting an archived accepted build
	Archive     *Build  // saved when the next brief is accepted
	BaseVersion int     // version the change is based on
	Project     Project // new state; its Details are not written
	Round       *QuestionRound
	Revisions   []DesignRevision // with their documents and comments
	Tasks       []Task           // and build reviews
	Findings    []Finding
	Run         *Run     // the finished turn
	Discarded   []string // suspended runs whose sessions must not continue
	Events      []Event
}

// NewID returns a unique random id.
func NewID() string { return uuid.NewString() }

// derivedID returns the id of something that belongs to the owner with the
// given id. The same arguments always give the same id, which keeps Apply and
// Advance pure and makes repeating a step harmless.
func derivedID(owner, kind string, numbers ...int) string {
	return uuid.NewSHA1(uuid.NameSpaceOID, fmt.Append(nil, owner, kind, numbers)).String()
}
