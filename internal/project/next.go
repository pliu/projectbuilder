package project

// ActionKind is a step the engine can perform.
type ActionKind string

const (
	Wait          ActionKind = "wait"
	PrepareRepo   ActionKind = "prepare_repo"
	RunPlanner    ActionKind = "run_planner"
	PublishDesign ActionKind = "publish_design"
	DoBreakdown   ActionKind = "run_breakdown"
	StartTask     ActionKind = "start_task"
	DoImplement   ActionKind = "run_implementer"
	DoReview      ActionKind = "run_reviewer"
	FinalizeTask  ActionKind = "finalize_task"
	StartDelivery ActionKind = "start_delivery"
	Deliver       ActionKind = "deliver"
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
			return Action{Kind: StartDelivery}
		}
		return Action{Kind: taskActions[t.Status], TaskID: t.ID}
	case PhaseDelivery:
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

// RunKind returns the kind of turn that carries the action out, or nothing if no
// agent is involved.
func (a Action) RunKind() RunKind {
	switch a.Kind {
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
