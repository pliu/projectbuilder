package project

import "time"

// RunKind is what an agent was asked to do.
type RunKind string

const (
	RunInspect   RunKind = "inspect"
	RunScope     RunKind = "scope"
	RunFeedback  RunKind = "feedback"
	RunEvaluate  RunKind = "evaluate" // the candidate of a batch
	RunProduct   RunKind = "product"  // the result of a standard build
	RunPlan      RunKind = "plan"
	RunBreakdown RunKind = "breakdown"
	RunImplement RunKind = "implement"
	RunReview    RunKind = "review"
)

type RunStatus string

const (
	RunQueued      RunStatus = "queued"
	RunRunning     RunStatus = "running"
	RunSucceeded   RunStatus = "succeeded"
	RunFailed      RunStatus = "failed"
	RunLimited     RunStatus = "limited"
	RunInterrupted RunStatus = "interrupted"
)

// Run is one attempt at one agent turn.
type Run struct {
	Build       int // owning build, zero before selection
	Session     string
	Batch       int
	ID          string
	OutputRunID string // original attempt owning the output folder
	ProjectID   string
	TaskID      string // empty for planner turns, like Stage and Iteration
	Stage       Stage
	Iteration   int
	Kind        RunKind
	Agent       string
	Status      RunStatus
	NotBefore   time.Time // set while the agent is held by a usage limit
	Summary     string
	Error       string
	CreatedAt   time.Time
	StartedAt   time.Time // when the agent started, not when it was queued
	FinishedAt  time.Time
	RunUsage
}

// NewRun returns a new attempt at an action, which must be a turn.
func NewRun(s Snapshot, a Action, now time.Time) Run {
	r := Run{ID: NewID(), ProjectID: s.Project.ID, TaskID: a.TaskID, Kind: a.RunKind(), Status: RunQueued, CreatedAt: now}
	if !s.Project.ImportOnly() && a.Kind != InspectProduct {
		r.Build = s.BuildNumber()
	}
	if i := s.Project.Improvement; i.Live() {
		r.Session = i.Current().Session
		r.Batch = i.Current().Number
	}
	if t, ok := s.CurrentTask(); ok && t.ID == a.TaskID {
		r.Stage, r.Iteration = t.Stage, t.Iteration
	}
	r.Agent = s.Project.Agents.For(r.Role())
	if a.Kind == InspectProduct && s.Project.Improvement.Current().Inspection == nil {
		r.Agent = s.Project.Agents.Planner // the reviewer inspects second and merges
	}
	return r
}

// Role returns the role the agent played.
func (r Run) Role() Role {
	switch r.Kind {
	case RunInspect:
		return RoleCritic
	case RunScope, RunFeedback, RunEvaluate, RunProduct:
		return RoleEvaluator
	case RunImplement:
		return RoleImplementer
	case RunReview:
		if r.Stage == StageCleanup {
			return RoleCleanupReviewer
		}
		return RoleReviewer
	default:
		return RolePlanner
	}
}

// Conversation returns the conversation that the run is part of.
func (r Run) Conversation() ConversationKey {
	return ConversationKey{ProjectID: r.ProjectID, Build: r.Build, Role: r.Role(), TaskID: r.TaskID}
}

// PreferCurrent chooses the earliest running turn, then the earliest
// queued turn without a hold, then a held turn. Input is in creation order.
func (r Run) PreferCurrent(current *Run) bool {
	if r.Ended() {
		return false
	}
	if current == nil {
		return true
	}
	if r.Status != current.Status {
		return r.Status == RunRunning
	}
	return r.Status == RunQueued && r.NotBefore.IsZero() && !current.NotBefore.IsZero()
}

// Ended reports whether the attempt is over.
func (r Run) Ended() bool { return r.Status != RunQueued && r.Status != RunRunning }

// isTurn reports whether the run counts toward usage: an agent started, and the
// run is over.
func (r Run) isTurn() bool { return r.Ended() && !r.StartedAt.IsZero() }

// CostSource says where a cost comes from.
type CostSource string

const (
	CostReported   CostSource = "reported"
	CostCalculated CostSource = "calculated"
	CostSimulated  CostSource = "simulated"
	CostUnknown    CostSource = "unknown"
)

// RunUsage is what a turn took. A nil pointer means unknown, not zero.
type RunUsage struct {
	Duration   *time.Duration
	Model      string
	Tokens     *Tokens
	CostUSD    *float64
	CostSource CostSource
	// LimitedUntil is set if the turn met a usage limit. The store saves it as
	// the run's NotBefore, together with the rest, and doesn't return it here.
	LimitedUntil time.Time
}

// Tokens counts a turn's tokens. No token is counted in two fields.
type Tokens struct {
	Input, CachedInput, CacheWrite, Output int64
}

// UsageTotals sums turns. The sums leave out the unknown values, which are
// counted separately.
type UsageTotals struct {
	Turns           int
	Duration        time.Duration
	CostUSD         float64
	UnknownDuration int
	UnknownCost     int
	Simulated       bool // some of the cost is simulated
	Estimated       bool // some of the cost is calculated
}

// Add includes a run if it counts as a turn.
func (u *UsageTotals) Add(r Run) {
	if r.isTurn() {
		u.AddTurn(r.RunUsage)
	}
}

// AddTurn adds usage when the caller has verified the turn started and ended.
func (u *UsageTotals) AddTurn(r RunUsage) {
	u.Turns++
	if r.Duration != nil {
		u.Duration += *r.Duration
	} else {
		u.UnknownDuration++
	}
	if r.CostUSD != nil {
		u.CostUSD += *r.CostUSD
		u.Simulated = u.Simulated || r.CostSource == CostSimulated
		u.Estimated = u.Estimated || r.CostSource == CostCalculated
	} else {
		u.UnknownCost++
	}
}

// UsageReport breaks a project's usage down.
type UsageReport struct {
	Total   UsageTotals
	ByRole  map[Role]UsageTotals
	ByAgent map[string]UsageTotals
	ByTask  map[string]UsageTotals // by task id; planner turns have none
}

// NewUsageReport sums a project's runs.
func NewUsageReport(runs []Run) UsageReport {
	rep := UsageReport{ByRole: map[Role]UsageTotals{}, ByAgent: map[string]UsageTotals{}, ByTask: map[string]UsageTotals{}}
	for _, r := range runs {
		if !r.isTurn() {
			continue
		}
		rep.Total.Add(r)
		addTo(rep.ByRole, r.Role(), r)
		addTo(rep.ByAgent, r.Agent, r)
		if r.TaskID != "" {
			addTo(rep.ByTask, r.TaskID, r)
		}
	}
	return rep
}

func addTo[K comparable](m map[K]UsageTotals, k K, r Run) {
	u := m[k]
	u.Add(r)
	m[k] = u
}

// ConversationKey identifies an agent's conversation. TaskID is empty for the
// planner, whose conversation lasts for one build.
type ConversationKey struct {
	ProjectID string
	Build     int
	Role      Role
	TaskID    string
}

// QuotaScope says what an interrupted turn was working on. A later turn can only
// continue it for the same action, commit and design.
type QuotaScope struct {
	Action     ActionKind
	Checkpoint string
	Revision   int
}

type Conversation struct {
	ConversationKey
	Agent       string
	SessionID   string
	ResumeState string     // opaque to everything but the agent
	Independent bool       // later turns of the role never continue it
	Quota       QuotaScope // populated only when quota interrupted the turn
	Paused      bool       // the owner has paused the project since the turn was created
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

// HistoryEntry contains one exchange and, for planning, the turn that produced it.
type HistoryEntry struct {
	Planner   *Run
	At        time.Time
	Round     *QuestionRound
	Revision  *DesignRevision
	Iteration *TaskIteration
	Event     *Event // a failure, or a retry with its guidance
}

// TaskIteration groups a task implementation with its review, or a build
// review with the implementation responding to it. Clean build rounds have
// no implementer.
type TaskIteration struct {
	ReviewComplete bool
	Task           Task
	Stage          Stage
	Iteration      int
	Implementer    *Run
	Reviewers      []Run
	Findings       []Finding
}

func (r Run) Independent() bool {
	role := r.Role()
	return role == RoleCritic || role == RoleEvaluator
}

// OwnsAttempt scopes retry prompts separately from conversation resumption.
func (s Snapshot) OwnsAttempt(r Run) bool {
	if i := s.Project.Improvement; i.Live() {
		c := i.Current()
		return r.Session == c.Session && r.Batch == c.Number
	}
	return r.Session == "" && r.Build == s.BuildNumber()
}
