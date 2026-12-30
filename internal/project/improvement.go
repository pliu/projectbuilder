package project

import (
	"fmt"
	"slices"
	"strings"
)

type ImprovementStage string

const (
	ImprovementFeedback ImprovementStage = "feedback"
	ImprovementSetup    ImprovementStage = "setup"
	ImprovementInspect  ImprovementStage = "inspect"
	ImprovementSelect   ImprovementStage = "select"
	ImprovementPrepare  ImprovementStage = "prepare"
	ImprovementBuild    ImprovementStage = "build"
	ImprovementScope    ImprovementStage = "scope"
	ImprovementMeasure  ImprovementStage = "measure"
	ImprovementEvaluate ImprovementStage = "evaluate"
	ImprovementDecision ImprovementStage = "decision"
	ImprovementPromote  ImprovementStage = "promote"
	ImprovementFinished ImprovementStage = "finished"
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

type ImprovementSettings struct {
	Mission   string `json:"mission"`
	Scope     string `json:"scope"`
	Delegated bool   `json:"delegated"`
	Check     string `json:"check"`
}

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

	Session   string              `json:"session"`
	Number    int                 `json:"number"`
	Settings  ImprovementSettings `json:"settings"`
	Base      string              `json:"base"`
	Checks    []BaselineCheck     `json:"checks,omitempty"`
	Build     int                 `json:"build"`
	Candidate string              `json:"candidate"`
	Critique  string              `json:"critique"`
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

type Improvement struct {
	// Operation is a sync or publication in progress. The session keeps its stage.
	Operation  ImprovementOperation `json:"operation"`
	SyncTarget string               `json:"sync_target,omitempty"`

	Stage   ImprovementStage `json:"stage"`
	Batches []Batch          `json:"batches"`

	Unpublished []int `json:"unpublished"`
}

func (i *Improvement) Live() bool {
	return i != nil && i.Stage != ImprovementFinished && i.Stage != ImprovementSetup
}

func (i *Improvement) Current() *Batch { return &i.Batches[len(i.Batches)-1] }

func (i *Improvement) clone() *Improvement {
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

func (i *Improvement) Publishing() bool { return i != nil && i.Operation == PublishImprovements }

// BuildsBatch reports whether the active build is that of a batch.
func (p Project) BuildsBatch() bool {
	i := p.Improvement
	return i.Live() && i.Current().Build != 0 && i.Current().Decision == ""
}

// PlanningBaseline returns the product revision shared by this batch's
// planning turns. Breakdown also sees the newly committed design documents.
func (p Project) PlanningBaseline(kind ActionKind) *Batch {
	if !p.Improvement.Live() {
		return nil
	}
	c := p.Improvement.Current()
	if c.Base == "" {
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

func (v ImprovementSettings) AllowedScope() string {
	if strings.TrimSpace(v.Scope) == "" {
		return "Any part of the project needed for the selected improvements."
	}
	return v.Scope
}

func (v ImprovementSettings) validate(errs *InvalidError) {
	errs.require("improvement.mission", v.Mission)

	if len(v.Mission)+len(v.Scope)+len(v.Check) > 16000 {
		errs.add("improvement", "Use at most 16000 bytes for the mission, scope and check together")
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

// DesignBase returns the commit that the design is added to.
func (p Project) DesignBase() string {
	if p.BuildsBatch() && p.Improvement.Current().RevisionBase != "" {
		return p.Improvement.Current().RevisionBase
	}
	return p.BaseSHA
}

// InCandidate reports whether the project's saved commit is only in the candidate. A build
// moves there when its design is committed, and its result is promoted when it is accepted.
func (p Project) InCandidate() bool {
	return p.Phase != PhaseCompleted && (p.DesignCommit != "" || p.DesignBase() != p.BaseSHA)
}

// StaysLocal reports whether a finished build waits with earlier batches for explicit
// publication. Pushing it would publish them too.
func (p Project) StaysLocal() bool {
	return p.Phase == PhaseDelivery && p.Improvement != nil && len(p.Improvement.Unpublished) > 0
}

// Assessments assign fresh IDs. New evidence can justify revisiting the same title.
func (v Proposal) SameSuggestion(other Proposal) bool {
	return strings.TrimSpace(v.Evidence) == strings.TrimSpace(other.Evidence) &&
		strings.EqualFold(strings.TrimSpace(v.Title), strings.TrimSpace(other.Title))
}

func (i *Improvement) proposalStatus(v Proposal) ProposalStatus {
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
func (i *Improvement) Spend(runs []Run) (spent float64, unknown bool) {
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

func (c *Batch) ItemProposal(item BatchItem) *Proposal { return c.proposal(item.Proposal) }

// changed reports whether any item needed changes to the product.
func (c *Batch) changed() bool {
	return slices.ContainsFunc(c.Items, func(it BatchItem) bool { return it.Status == ItemPassed })
}

func (c *Batch) clearEvaluation() {
	c.Verdict, c.Evidence, c.Evaluation, c.Verify, c.Reason = "", nil, "", "", ""
}

func (i *Improvement) nextAction() ActionKind {
	switch i.Stage {
	case ImprovementFeedback:
		return ReviewFeedback
	case ImprovementInspect:
		return InspectProduct
	case ImprovementPrepare:
		return MeasureBaseline
	case ImprovementScope:
		return CheckScope
	case ImprovementMeasure:
		return MeasureCandidate
	case ImprovementEvaluate:
		return EvaluateCandidate
	case ImprovementPromote:
		return PromoteCandidate
	default:
		return Wait
	}
}
