package project

import (
	"cmp"
	"slices"
	"time"
)

// RunKind is what an agent was asked to do.
type RunKind string

const (
	RunInspect   RunKind = "inspect"
	RunScope     RunKind = "scope"
	RunFeedback  RunKind = "feedback"
	RunEvaluate  RunKind = "evaluate"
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
	TaskID      string // empty for turns without a task, like Stage and Iteration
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
	Conversation Conversation
}

// NewRun returns a new attempt at an action, which must be a turn.
func NewRun(s Snapshot, a Action, now time.Time) Run {
	r := Run{ID: NewID(), ProjectID: s.Project.ID, TaskID: a.TaskID, Kind: a.RunKind(), Status: RunQueued, CreatedAt: now}
	if s.Project.HasBuild() && a.Kind != InspectProduct {
		r.Build = s.BuildNumber()
	}
	if i := s.Project.Work; i.Live() {
		r.Session = i.Current().Session
		r.Batch = i.Current().Number
	}
	if t, ok := s.CurrentTask(); ok && t.ID == a.TaskID {
		r.Stage, r.Iteration = t.Stage, t.Iteration
	}
	p := s.Project
	switch a.Kind {
	case InspectProduct:
		first, second := p.InspectionAgents()
		r.Agent = first
		if p.Work.Current().Inspection != nil {
			r.Agent = second
		}
	case ReviewFeedback:
		_, r.Agent = p.InspectionAgents() // the agent that merges proposals also classifies feedback
	default:
		r.Agent = p.Agents.For(r.Role())
	}
	return r
}

// InspectionAgents gives the order used for both execution and proposal attribution.
func (p Project) InspectionAgents() (first, second string) {
	if p.Work.PlannerTriage {
		return p.Agents.Reviewer, p.Agents.Planner
	}
	return p.Agents.Planner, p.Agents.Reviewer
}

// Role returns the role the agent played.
func (r Run) Role() Role {
	switch r.Kind {
	case RunInspect:
		return RoleCritic
	case RunScope, RunFeedback, RunEvaluate:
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

// Conversation is the agent's own record of a turn, which a later one can continue.
type Conversation struct {
	SessionID   string // empty if the agent gave none
	ResumeState string // opaque to everything but the agent
}

func (r Run) Independent() bool {
	role := r.Role()
	return role == RoleCritic || role == RoleEvaluator
}

// OwnsAttempt scopes retry prompts separately from conversation resumption.
func (s Snapshot) OwnsAttempt(r Run) bool {
	i := s.Project.Work
	return i.Live() && r.Session == i.Current().Session && r.Batch == i.Current().Number
}

// SameTurn reports whether both runs are attempts at the same turn.
func (r Run) SameTurn(o Run) bool {
	return r.Agent == o.Agent && r.Build == o.Build && r.Session == o.Session && r.Batch == o.Batch &&
		r.Kind == o.Kind && r.TaskID == o.TaskID && r.Stage == o.Stage && r.Iteration == o.Iteration
}

// Returned reports whether the agent's work ended and was recorded. Otherwise the
// totals of its session are unknown.
func (r Run) Returned() bool { return r.Duration != nil }

// Suspended reports whether the turn stopped where its session can continue: at a
// usage limit, by a pause or when the server shut down. If the server was killed
// instead, the run has no end, and something it started may have gone on working.
func (r Run) Suspended() bool {
	stopped := r.Status == RunLimited || r.Status == RunInterrupted && (!r.FinishedAt.IsZero() || r.MetLimit())
	return stopped && r.Returned() && r.Conversation.SessionID != ""
}

// Suspension returns the suspended attempt that a new one continues, if there is
// one. Runs are in creation order. It is kept if no later attempt has prepared the
// checkout again.
func Suspension(runs []Run, next Run) (last Run, kept, ok bool) {
	output := ""
	for _, r := range slices.Backward(runs) {
		if !r.SameTurn(next) {
			continue
		}
		if (r.Status == RunInterrupted || r.Status == RunFailed) && r.StartedAt.IsZero() {
			output = cmp.Or(output, r.OutputRunID) // its agent has done nothing
			continue
		}
		return r, output == "" || output == r.OutputRunID, r.Suspended()
	}
	return Run{}, false, false
}

// MetLimit reports whether a usage limit ended the agent's work, even if the run was
// interrupted before that was recorded as its status.
func (r Run) MetLimit() bool { return !r.StartedAt.IsZero() && !r.NotBefore.IsZero() }
