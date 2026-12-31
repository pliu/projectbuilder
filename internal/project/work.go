package project

import (
	"fmt"
	"slices"
	"strings"
)

type WorkStage string

const (
	WorkFeedback WorkStage = "feedback"
	WorkSetup    WorkStage = "setup"
	WorkInspect  WorkStage = "inspect"
	WorkSelect   WorkStage = "select"
	WorkPrepare  WorkStage = "prepare"
	WorkBuild    WorkStage = "build"
	WorkScope    WorkStage = "scope"
	WorkMeasure  WorkStage = "measure"
	WorkEvaluate WorkStage = "evaluate"
	WorkDecision WorkStage = "decision"
	WorkPromote  WorkStage = "promote"
	WorkFinished WorkStage = "finished"
)

type BatchDecision string

const (
	BatchAccepted  BatchDecision = "accepted"
	BatchRejected  BatchDecision = "rejected"
	BatchDiscarded BatchDecision = "discarded"
	BatchNoChange  BatchDecision = "no_change"
)

type Verdict string

const (
	VerdictPass         Verdict = "pass"
	VerdictFail         Verdict = "fail"
	VerdictInconclusive Verdict = "inconclusive"
)

// ItemStatus says how far the work on an item of a batch is.
type ItemStatus string

const (
	ItemQueued    ItemStatus = "queued"
	ItemBuilding  ItemStatus = "building"
	ItemPassed    ItemStatus = "passed"
	ItemSatisfied ItemStatus = "satisfied" // without changes to the product
)

// ProposalStatus says what has become of a proposal. A selected one takes the status of
// its finished item and then the decision on the batch.
type ProposalStatus string

const (
	ProposalOpen      ProposalStatus = "open"
	ProposalDeferred  ProposalStatus = "deferred"
	ProposalDismissed ProposalStatus = "dismissed"
	ProposalSelected  ProposalStatus = "selected"
	ProposalPassed    ProposalStatus = "passed"
	ProposalSatisfied ProposalStatus = "satisfied"
	ProposalAccepted  ProposalStatus = "accepted"
	ProposalRejected  ProposalStatus = "rejected"
	ProposalDiscarded ProposalStatus = "discarded"
)

// WorkSettings says who chooses the work and how much of it the owner approves.
type WorkSettings struct {
	Discover  bool   `json:"discover"` // the agents propose the work, instead of the owner's brief
	Mission   string `json:"mission"`  // the brief, or the direction for proposals
	Scope     string `json:"scope"`    // only for proposals
	Delegated bool   `json:"delegated"`
	Check     string `json:"check"`
}

// BatchItem is one of the selected proposals. The owner's own brief is a single item without
// a proposal, and its text is in the settings.
type BatchItem struct {
	Proposal  string     `json:"proposal"`
	Brief     string     `json:"brief"`
	Status    ItemStatus `json:"status"`
	FirstTask int        `json:"first_task"`
	LastTask  int        `json:"last_task"`
	// Removed is set if the owner asked to drop the item after it was built.
	Removed bool `json:"removed"`
}

type Proposal struct {
	SuggestedBy  []string       `json:"suggested_by"` // the agents whose inspection found it
	Dependencies []string       `json:"dependencies"`
	Priority     string         `json:"priority"`
	Rationale    string         `json:"rationale"`
	ID           string         `json:"id"`
	Title        string         `json:"title"`
	Evidence     string         `json:"evidence"`
	Benefit      string         `json:"benefit"`
	Effort       string         `json:"effort"`
	Criteria     []string       `json:"criteria"`
	Status       ProposalStatus `json:"status"`
	Reason       string         `json:"reason"`
}

type Measurement struct {
	Exit         int    `json:"exit"`
	Log          string `json:"log"`
	Milliseconds int64  `json:"milliseconds"`
	Screenshot   string `json:"screenshot"`
}

// BaselineCheck is an agent's observation about Batch.Base. Only planning
// roles use these reports. Acceptance always uses fresh measurements.
type BaselineCheck struct {
	Command   string `json:"command"`
	Toolchain string `json:"toolchain"`
	Status    string `json:"status"`
	Detail    string `json:"detail"`
}

// Inspection is the planner's inspection of the product, which the reviewer's own
// inspection then checks and merges.
type Inspection struct {
	Summary   string     `json:"summary"`
	Proposals []Proposal `json:"proposals"`
}

type Batch struct {
	Items        []BatchItem `json:"items"`
	Repairs      int         `json:"repairs"`
	Feedback     []string    `json:"feedback"`
	RevisionBase string      `json:"revision_base,omitempty"`
	Verify       string      `json:"verify"`

	Session   string          `json:"session"`
	Number    int             `json:"number"`
	Settings  WorkSettings    `json:"settings"`
	Base      string          `json:"base"`
	Checks    []BaselineCheck `json:"checks,omitempty"`
	Build     int             `json:"build"`
	Candidate string          `json:"candidate"`
	Critique  string          `json:"critique"`
	// Inspection is only set between the two inspections.
	Inspection *Inspection `json:"inspection,omitempty"`
	Proposals  []Proposal  `json:"proposals"`

	Before     *Measurement `json:"before"`
	After      *Measurement `json:"after"`
	Diff       string       `json:"diff"`
	Verdict    Verdict      `json:"verdict"`
	Evaluation string       `json:"evaluation"`

	Evidence []string      `json:"evidence"`
	Decision BatchDecision `json:"decision"`
	Reason   string        `json:"reason"` // empty if the evaluation says it all
}

type Work struct {
	// Operation is a sync or publication in progress. The session keeps its stage.
	Operation  WorkOperation `json:"operation"`
	SyncTarget string        `json:"sync_target,omitempty"`

	Stage   WorkStage `json:"stage"`
	Batches []Batch   `json:"batches"`

	Unpublished []int `json:"unpublished"`
}

func (i *Work) Live() bool {
	return i != nil && i.Stage != WorkFinished && i.Stage != WorkSetup
}

func (i *Work) Current() *Batch { return &i.Batches[len(i.Batches)-1] }

func (i *Work) clone() *Work {
	if i == nil {
		return nil
	}
	v := *i
	v.Batches = slices.Clone(i.Batches)
	if len(i.Batches) > 0 {
		v.Current().Items = slices.Clone(i.Current().Items)
		v.Current().Feedback = slices.Clone(i.Current().Feedback)
		v.Current().Proposals = slices.Clone(i.Current().Proposals)
	}
	v.Unpublished = slices.Clone(i.Unpublished)
	return &v
}

func (i *Work) Publishing() bool { return i != nil && i.Operation == PublishWork }

// BuildsBatch reports whether the active build is that of a batch.
func (p Project) BuildsBatch() bool {
	i := p.Work
	return i.Live() && i.Current().Build != 0 && i.Current().Decision == ""
}

// PlanningBaseline returns the product revision shared by this batch's
// planning turns. Breakdown also sees the newly committed design documents.
func (p Project) PlanningBaseline(kind ActionKind) *Batch {
	if !p.Work.Live() {
		return nil
	}
	c := p.Work.Current()
	if c.Base == "" || !c.Settings.Discover && (c.Settings.Check == "" || c.Before == nil) {
		return nil
	}
	switch kind {
	case InspectProduct:
		// This checkout comes directly from c.Base, even after a rejected build.
		return c
	case RunPlanner, CheckScope, DoBreakdown:
		if p.BuildsBatch() && p.DesignBase() == c.Base {
			return c
		}
	}
	return nil
}

func (v WorkSettings) AllowedScope() string {
	if strings.TrimSpace(v.Scope) == "" {
		return "Any part of the project needed for the selected improvements."
	}
	return v.Scope
}

func (v WorkSettings) validate(errs *InvalidError, blank bool) {
	errs.require("work.mission", v.Mission)
	if v.Discover && blank {
		errs.add("work", "There is nothing to inspect yet. Describe what to build")
	}
	// A brief can be as long as the owner likes, since it is only one per build.
	limited := len(v.Check)
	if v.Discover {
		limited += len(v.Mission) + len(v.Scope)
	}
	if limited > 16000 {
		errs.add("work", "Use at most 16000 bytes for the direction, scope and verification command together")
	}
}

func (c *Batch) proposal(id string) *Proposal {
	for n := range c.Proposals {
		if c.Proposals[n].ID == id {
			return &c.Proposals[n]
		}
	}
	return nil
}

// Assessments assign fresh IDs. New evidence can justify revisiting the same title.
func (v Proposal) SameSuggestion(other Proposal) bool {
	return strings.TrimSpace(v.Evidence) == strings.TrimSpace(other.Evidence) &&
		strings.EqualFold(strings.TrimSpace(v.Title), strings.TrimSpace(other.Title))
}

func (i *Work) proposalStatus(v Proposal) ProposalStatus {
	for n, c := range slices.Backward(i.Batches) {
		for _, old := range c.Proposals {
			if !v.SameSuggestion(old) {
				continue
			}
			if n == len(i.Batches)-1 {
				return ""
			}
			switch old.Status {
			case ProposalDismissed, ProposalRejected, ProposalAccepted, ProposalSatisfied:
				return ""
			case ProposalDeferred:
				return ProposalDeferred
			default:
				return ProposalOpen
			}
		}
	}
	return ProposalOpen
}

// Spend sums the current session's turns that ended, including interrupted and
// failed ones, which may have cost something too.
func (i *Work) Spend(runs []Run) (spent float64, unknown bool) {
	if i == nil || len(i.Batches) == 0 {
		return 0, false
	}
	var u UsageTotals
	for _, r := range runs {
		if r.Session == i.Current().Session {
			u.Add(r)
		}
	}
	return u.CostUSD, u.UnknownCost > 0
}

// brief asks for the selected items, in the owner's order.
func (c *Batch) brief() string {
	if !c.Settings.Discover {
		return c.Settings.Mission
	}
	var out strings.Builder
	fmt.Fprintf(&out, "Mission: %s\nAllowed scope: %s\nPreserve unrelated behavior. Implement these improvements in order.\n", c.Settings.Mission, c.Settings.AllowedScope())
	for n, it := range c.Items {
		v := c.ItemProposal(it)
		fmt.Fprintf(&out, "\nItem %d. %s\nEvidence: %s\n", n+1, it.Brief, v.Evidence)
		if len(v.Dependencies) > 0 {
			fmt.Fprintf(&out, "Suggested prerequisites: %s\n", strings.Join(v.Dependencies, ", "))
		}
		fmt.Fprintf(&out, "Required outcomes:\n- %s\n", strings.Join(v.Criteria, "\n- "))
	}
	return out.String()
}

// ItemProposal returns nil for the owner's own brief.
func (c *Batch) ItemProposal(item BatchItem) *Proposal { return c.proposal(item.Proposal) }

// Acceptable reports whether the owner may accept the evaluated candidate, even with known
// defects. Nothing overrides their own verification command.
func (c *Batch) Acceptable() bool {
	return c.Verdict != "" && c.Diff != "" && c.After != nil && c.After.Exit == 0
}

// FailedEvaluation returns what the evaluator found wrong, or nothing if it did not fail the
// candidate itself.
func (c *Batch) FailedEvaluation() string {
	if c.Verdict != VerdictFail || c.Reason != "" {
		return ""
	}
	return c.Evaluation
}

// AcceptedBatch returns the batch that an accepted build came from.
func (p Project) AcceptedBatch(build int) *Batch {
	if p.Work == nil {
		return nil
	}
	i := slices.IndexFunc(p.Work.Batches, func(c Batch) bool { return c.Build == build && c.Decision == BatchAccepted })
	if i < 0 {
		return nil
	}
	return &p.Work.Batches[i]
}

// changed reports whether any item needed changes to the product.
func (c *Batch) changed() bool {
	return slices.ContainsFunc(c.Items, func(it BatchItem) bool { return it.Status == ItemPassed })
}

func (c *Batch) clearEvaluation() {
	c.Verdict, c.Evidence, c.Evaluation, c.Verify, c.Reason = "", nil, "", "", ""
}

func (i *Work) nextAction() ActionKind {
	switch i.Stage {
	case WorkFeedback:
		return ReviewFeedback
	case WorkInspect:
		return InspectProduct
	case WorkPrepare:
		return MeasureBaseline
	case WorkScope:
		return CheckScope
	case WorkMeasure:
		return MeasureCandidate
	case WorkEvaluate:
		return EvaluateCandidate
	case WorkPromote:
		return PromoteCandidate
	default:
		return Wait
	}
}
