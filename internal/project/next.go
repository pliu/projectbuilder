package project

// ActionKind is a step the engine can perform.
type ActionKind string

const (
	ReviewFeedback    ActionKind = "review_feedback"
	SyncBranch        ActionKind = "sync_branch"
	InspectProduct    ActionKind = "inspect_product"
	MeasureBaseline   ActionKind = "measure_baseline"
	CheckScope        ActionKind = "check_scope"
	MeasureCandidate  ActionKind = "measure_candidate"
	EvaluateCandidate ActionKind = "evaluate_candidate"
	PromoteCandidate  ActionKind = "promote_candidate"
	Wait              ActionKind = "wait"
	PrepareRepo       ActionKind = "prepare_repo"
	RunPlanner        ActionKind = "run_planner"
	PublishDesign     ActionKind = "publish_design"
	DoBreakdown       ActionKind = "run_breakdown"
	StartTask         ActionKind = "start_task"
	DoImplement       ActionKind = "run_implementer"
	DoReview          ActionKind = "run_reviewer"
	FinalizeTask      ActionKind = "finalize_task"
	EvaluateProduct   ActionKind = "evaluate_product"
	PromoteBuild      ActionKind = "promote_build"
	Deliver           ActionKind = "deliver"
)

// Action is the next step for a project. TaskID is set for steps on a task.
type Action struct {
	Kind   ActionKind
	TaskID string
}

// Next returns the single action to perform for a project in this state.
func Next(s Snapshot) Action {
	p := s.Project
	if p.State != StateActive {
		return Action{Kind: Wait}
	}
	if i := p.Improvement; i != nil {
		switch {
		case i.Operation == SyncUpstream:
			return Action{Kind: SyncBranch}
		case i.Operation == PublishImprovements:
			return Action{Kind: Deliver}
		case i.Live() && i.Stage != ImprovementBuild:
			return Action{Kind: i.nextAction()}
		}
	}
	switch p.Phase {
	case PhaseSetup:
		return Action{Kind: PrepareRepo}
	case PhasePlanning:
		return Action{Kind: RunPlanner}
	case PhaseBreakdown:
		if p.DesignCommit == "" {
			return Action{Kind: PublishDesign}
		}
		return Action{Kind: DoBreakdown}
	case PhaseImplementation:
		t, ok := s.CurrentTask()
		if !ok {
			if p.BuildsBatch() {
				return Action{Kind: MeasureCandidate}
			}
			return Action{Kind: EvaluateProduct}
		}
		return Action{Kind: taskActions[t.Status], TaskID: t.ID}
	case PhaseDelivery:
		if p.awaitsPromotion() {
			return Action{Kind: PromoteBuild}
		}
		return Action{Kind: Deliver}
	default:
		return Action{Kind: Wait}
	}
}

var taskActions = map[TaskStatus]ActionKind{
	TaskPending:      StartTask,
	TaskImplementing: DoImplement,
	TaskReviewing:    DoReview,
	TaskFinalizing:   FinalizeTask,
}

// IsTurn reports whether the action is carried out by an agent.
func (a Action) IsTurn() bool {
	return a.RunKind() != ""
}

// Resumable reports whether a suspended turn can continue. A scope check starts over,
// since the draft it approves may have changed.
func (a Action) Resumable() bool { return a.IsTurn() && a.Kind != CheckScope }

// RunKind returns the kind of turn that carries the action out, or nothing if no
// agent is involved.
func (a Action) RunKind() RunKind {
	switch a.Kind {
	case InspectProduct:
		return RunInspect
	case CheckScope:
		return RunScope
	case ReviewFeedback:
		return RunFeedback
	case EvaluateCandidate:
		return RunEvaluate
	case EvaluateProduct:
		return RunProduct
	case RunPlanner:
		return RunPlan
	case DoBreakdown:
		return RunBreakdown
	case DoImplement:
		return RunImplement
	case DoReview:
		return RunReview
	}
	return ""
}
