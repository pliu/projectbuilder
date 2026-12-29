package project

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Command is something a human asks for.
type Command struct {
	Actor   string
	Now     time.Time
	Request Request
}

// Request is one of the types below.
type Request interface{ name() ActionName }

// ActionName identifies a human action in the API.
type ActionName string

const (
	ActionProductReview ActionName = "product_review"
	ActionImprove       ActionName = "improve"
	ActionAnswers       ActionName = "answers"
	ActionApprove       ActionName = "approve"
	ActionFeedback      ActionName = "feedback"
	ActionPause         ActionName = "pause"
	ActionResume        ActionName = "resume"
	ActionDiscardWork   ActionName = "discard_work"
	ActionRetry         ActionName = "retry"
	ActionCancel        ActionName = "cancel"
	ActionContinue      ActionName = "continue"
)

type (
	// SubmitAnswers answers a whole round. Questions left out or blank are
	// left to the planner.
	SubmitAnswers struct {
		Round   int
		Answers map[string]string // by question id
	}
	Approve struct {
		Revision int
		Hashes   []string
	}
	RequestChanges struct {
		Revision int
		Comments []NewComment
	}
	Pause  struct{}
	Resume struct{}
	// DiscardWork makes a suspended turn start over in a new session.
	DiscardWork struct {
		Version int
		Runs    []string // from Records.Suspended
	}
	Retry    struct{ Guidance string }
	Cancel   struct{ Build int }
	Continue struct {
		Revision int
		Brief    string
	}
)

// NewComment is feedback on a document, or on the whole design if Document is
// empty.
type NewComment struct {
	Document string
	Body     string
}

func (SubmitAnswers) name() ActionName  { return ActionAnswers }
func (Approve) name() ActionName        { return ActionApprove }
func (RequestChanges) name() ActionName { return ActionFeedback }
func (Pause) name() ActionName          { return ActionPause }
func (Resume) name() ActionName         { return ActionResume }
func (DiscardWork) name() ActionName    { return ActionDiscardWork }
func (Retry) name() ActionName          { return ActionRetry }
func (Improve) name() ActionName        { return ActionImprove }
func (Continue) name() ActionName       { return ActionContinue }
func (Cancel) name() ActionName         { return ActionCancel }

// CheckoutGuard identifies the commit a command relies on. Discarding a
// failed promotion checks the accepted branch but must allow local edits.
type CheckoutGuard struct {
	Commit     string
	BranchOnly bool
}

func (s Snapshot) CheckoutGuard(r Request) *CheckoutGuard {
	p := s.Project
	switch cmd := r.(type) {
	case Resume, Retry:
		// Planning uses a disposable clone. Check the managed checkout again
		// before publishing the design or resuming work on a checkpoint.
		if p.Phase == PhaseBreakdown || (p.Phase == PhaseImplementation && (!p.Improvement.Live() || p.Improvement.Stage == ImprovementBuild)) {
			return &CheckoutGuard{Commit: s.SavedCommit()}
		}
	case Continue:
		return &CheckoutGuard{Commit: s.Accepted().EndSHA}
	case Approve:
		if s.BuildNumber() > 1 || p.Improvement != nil {
			return &CheckoutGuard{Commit: p.DesignBase()}
		}
	case DecideProductReview:
		if cmd.Decision == RequestProductFix && p.ProductReview != nil {
			return &CheckoutGuard{Commit: p.ProductReview.Commit}
		}
	case Improve:
		if cmd.Operation == DiscardImprovement && p.Improvement != nil && p.Improvement.SyncTarget != "" {
			return &CheckoutGuard{Commit: s.Accepted().EndSHA, BranchOnly: true}
		}
		if cmd.Operation == DiscardImprovement && p.Improvement.Live() && p.Improvement.Stage == ImprovementPromote {
			return &CheckoutGuard{Commit: p.Improvement.Current().Base, BranchOnly: true}
		}
	}
	return nil
}

type rule struct {
	action  ActionName
	verb    string // for conflict messages
	allowed func(p Project) bool
}

// rules says when each action is allowed, in the order the UI shows them.
var rules = []rule{
	{ActionProductReview, "decide on the product review for", func(p Project) bool {
		return p.Phase == PhaseImplementation && p.State == StateWaiting && p.ProductReview != nil && !p.Improvement.Live()
	}},
	{ActionContinue, "continue", func(p Project) bool { return p.Phase == PhaseCompleted && p.State == StateFinished }},
	{ActionAnswers, "answer questions for", func(p Project) bool { return p.Phase == PhasePlanning && p.State == StateWaiting }},
	{ActionApprove, "approve", awaitingApproval},
	{ActionFeedback, "request changes to", awaitingApproval},
	{ActionPause, "pause", func(p Project) bool { return p.State == StateActive }},
	{ActionResume, "resume", func(p Project) bool { return p.State == StatePaused }},
	{ActionDiscardWork, "discard the unfinished work of", func(p Project) bool { return p.State == StatePaused }},
	{ActionRetry, "retry", func(p Project) bool { return p.State == StateFailed }},
	{ActionCancel, "cancel", func(p Project) bool { return p.State != StateFinished }},
}

func awaitingApproval(p Project) bool { return p.Phase == PhaseApproval && p.State == StateWaiting }

// AllowedActions returns what a human can do now.
func AllowedActions(s Snapshot) []ActionName {
	var out []ActionName
	for _, r := range rules {
		if r.allowed(s.Project) && allowedDuringImprovement(s.Project, r.action) {
			out = append(out, r.action)
		}
	}
	return out
}

// Apply checks a human command against the current state and returns the
// change. It returns ErrConflict if the command is not allowed now, and an
// *InvalidError if its content is bad.
func Apply(s Snapshot, c Command) (Change, error) {
	if r, ok := c.Request.(Improve); ok {
		return s.improve(c, r)
	}
	i := slices.IndexFunc(rules, func(r rule) bool { return r.action == c.Request.name() })
	if !rules[i].allowed(s.Project) || !allowedDuringImprovement(s.Project, c.Request.name()) {
		return Change{}, fmt.Errorf("%w: cannot %s a project that is %s in %s",
			ErrConflict, rules[i].verb, s.Project.State, s.Project.Phase)
	}
	b := begin(s, c.Actor, c.Now)
	p := &b.Project
	switch r := c.Request.(type) {
	case DecideProductReview:
		if err := b.decideProductReview(s, r); err != nil {
			return Change{}, err
		}
	case Continue:
		if r.Revision != p.CurrentRevision {
			return Change{}, fmt.Errorf("%w: this build has already been continued", ErrConflict)
		}
		if strings.TrimSpace(r.Brief) == "" {
			return Change{}, &InvalidError{Fields: map[string]string{"brief": "describe what to change next"}}
		}
		if err := b.continueBuild(s, r.Brief); err != nil {
			return Change{}, err
		}
	case SubmitAnswers:
		round, err := answer(s.Round, r, c)
		if err != nil {
			return Change{}, err
		}
		b.Round = round
		p.State = StateActive
		b.event(EventAnswered, "Answered question round %d", r.Round)
	case Approve:
		if err := b.approve(s, r.Revision, r.Hashes); err != nil {
			return Change{}, err
		}
		b.event(EventApproved, "Approved design revision %d", r.Revision)
	case RequestChanges:
		rev, err := decide(s, r.Revision, DecisionChangesRequested, c)
		if err != nil {
			return Change{}, err
		}
		if rev.Comments, err = comments(rev, r.Comments); err != nil {
			return Change{}, err
		}
		b.Revisions = []DesignRevision{rev}
		p.Phase, p.State = PhasePlanning, StateActive
		b.event(EventChangesRequested, "Requested changes to design revision %d", r.Revision)
	case Pause:
		p.State = StatePaused
		b.event(EventPaused, "Paused during %s", p.Phase)
	case Resume:
		p.State = StateActive
		b.event(EventResumed, "Resumed")
	case DiscardWork:
		if r.Version != s.Project.Version {
			return Change{}, fmt.Errorf("%w: the project has changed. Check it again before you discard anything", ErrConflict)
		}
		if len(r.Runs) == 0 {
			return Change{}, fmt.Errorf("%w: there is no unfinished work to discard", ErrConflict)
		}
		b.Discarded = r.Runs
		b.event(EventPaused, "Discarded the unfinished work. The turn starts over")
	case Retry:
		p.State, p.Attempt, p.Error = StateActive, 0, ""
		p.Guidance = strings.TrimSpace(r.Guidance)
		if p.Guidance == "" {
			b.event(EventRetried, "Retried")
		} else {
			b.event(EventRetried, "Retried with guidance: %s", p.Guidance)
		}
	case Cancel:
		if r.Build != s.BuildNumber() {
			return Change{}, fmt.Errorf("%w: build %d is not current", ErrConflict, r.Build)
		}
		b.event(EventCancelled, "Cancelled during %s", p.Phase)
		p.Error = ""
		b.finish(PhaseCancelled)
	}
	return b.Change, nil
}

func answer(current *QuestionRound, r SubmitAnswers, c Command) (*QuestionRound, error) {
	if current == nil || current.Number != r.Round || !current.AnsweredAt.IsZero() {
		return nil, fmt.Errorf("%w: question round %d is not the current one", ErrConflict, r.Round)
	}
	round := *current
	round.Questions = slices.Clone(current.Questions)
	known := map[string]bool{}
	for i, q := range round.Questions {
		known[q.ID] = true
		round.Questions[i].Answer = strings.TrimSpace(r.Answers[q.ID])
	}
	var v InvalidError
	for id := range r.Answers {
		if !known[id] {
			v.add("answers."+id, "is not a question in this round")
		}
	}
	round.AnsweredAt = c.Now
	return &round, v.orNil()
}

// Both owner and delegated approvals freeze the same revision and hashes.
func (b *builder) approve(s Snapshot, number int, hashes []string) error {
	rev, err := decide(s, number, DecisionApproved, Command{Actor: b.actor, Now: b.now})
	if err != nil {
		return err
	}
	rev.Hashes = slices.Clone(hashes)
	b.Revisions = []DesignRevision{rev}
	b.Project.Phase, b.Project.State = PhaseBreakdown, StateActive
	return nil
}

func decide(s Snapshot, number int, d Decision, c Command) (DesignRevision, error) {
	if s.Revision == nil || s.Revision.Number != number || s.Project.CurrentRevision != number {
		return DesignRevision{}, fmt.Errorf("%w: design revision %d is not the current one", ErrConflict, number)
	}
	rev := *s.Revision
	rev.Decision, rev.DecidedBy, rev.DecidedAt = d, c.Actor, c.Now
	return rev, nil
}

func comments(rev DesignRevision, in []NewComment) ([]Comment, error) {
	var v InvalidError
	if len(in) == 0 {
		v.add("comments", "at least one is required")
	}
	documents := map[string]bool{"": true}
	for _, d := range rev.Documents {
		documents[d.Path] = true
	}
	var out []Comment
	for i, n := range in {
		field := fmt.Sprintf("comments.%d.", i)
		v.require(field+"body", n.Body)
		if !documents[n.Document] {
			v.add(field+"document", "is not part of this revision")
		}
		out = append(out, Comment{
			ID: derivedID(rev.ProjectID, "comment", rev.Number, i), Document: n.Document, Body: strings.TrimSpace(n.Body),
		})
	}
	return out, v.orNil()
}

// builder collects a change. It starts from the current project state.
type builder struct {
	Change
	actor string
	now   time.Time
	task  int // for the events
}

func begin(s Snapshot, actor string, now time.Time) *builder {
	b := &builder{actor: actor, now: now}
	b.BaseVersion = s.Project.Version
	b.Project = s.Project
	b.Project.Improvement = s.Project.Improvement.clone()
	b.Project.Version++
	b.Project.UpdatedAt = now
	if t, ok := s.CurrentTask(); ok {
		b.task = t.Number
	}
	return b
}

func (b *builder) event(t EventType, format string, args ...any) {
	b.Events = append(b.Events, Event{
		ProjectID: b.Project.ID, Type: t, Message: fmt.Sprintf(format, args...), Actor: b.actor, CreatedAt: b.now, Task: b.task,
	})
}

func (p *Project) clearAttempt() {
	p.Attempt, p.Error, p.Guidance = 0, "", ""
}

func (b *builder) finish(p Phase) {
	b.Project.Phase, b.Project.State, b.Project.FinishedAt = p, StateFinished, b.now
}

// complete accepts the product of the current build.
func (b *builder) complete(s Snapshot) {
	b.finish(PhaseCompleted)
	b.Project.AcceptedBuild, b.Project.AcceptedSHA = s.BuildNumber(), s.SavedCommit()
}

func (b *builder) continueBuild(s Snapshot, brief string) error {
	p := &b.Project
	last := s.Build()
	baseline := s.Accepted()
	if baseline.EndSHA == "" || (baseline.Number != 0 && baseline.LastTask == 0) {
		return fmt.Errorf("%w: the completed build has no saved commit", ErrConflict)
	}
	if last.Number > 0 {
		b.Archive = &last
	}
	p.ProductReview = nil
	p.Brief, p.BaseSHA, p.DesignCommit = brief, baseline.EndSHA, ""
	p.PRURL, p.PRTitle, p.PRBody = "", "", ""
	p.clearAttempt()
	p.Phase, p.State, p.FinishedAt = PhasePlanning, StateActive, time.Time{}
	b.event(EventContinued, "Started build %d from %s", last.Number+1, baseline.EndSHA)
	return nil
}
