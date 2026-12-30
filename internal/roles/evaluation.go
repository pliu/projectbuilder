package roles

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"

	"github.com/pliu/projectbuilder/internal/project"
)

const maxProposals = 10

// batchContext is what an improvement turn needs to know about the batch. An
// evaluator must not see the conclusion of a previous one, and can produce the
// diff itself.
type batchContext struct {
	Settings batchSettings        `json:"settings"`
	Base     string               `json:"base"`
	Items    []itemContext        `json:"items,omitempty"`
	Feedback []string             `json:"feedback,omitempty"`
	Critique string               `json:"critique,omitempty"`
	Before   *project.Measurement `json:"before,omitempty"`
	After    *project.Measurement `json:"after,omitempty"`
}

type batchSettings struct {
	Mission string `json:"mission"`
	Scope   string `json:"scope"`
	Check   string `json:"check,omitempty"`
}

type itemContext struct {
	Brief        string             `json:"brief"`
	Evidence     string             `json:"evidence"`
	Criteria     []string           `json:"criteria"`
	Dependencies []string           `json:"dependencies,omitempty"`
	Status       project.ItemStatus `json:"status"`
	Removed      bool               `json:"removed,omitempty"`
}

// idea is a proposal without the fields that only the server uses.
type idea struct {
	Title        string                 `json:"title"`
	Priority     string                 `json:"priority,omitempty"`
	Rationale    string                 `json:"rationale,omitempty"`
	Evidence     string                 `json:"evidence,omitempty"`
	Benefit      string                 `json:"benefit,omitempty"`
	Effort       string                 `json:"effort,omitempty"`
	Dependencies []string               `json:"dependencies,omitempty"`
	Criteria     []string               `json:"criteria,omitempty"`
	Status       project.ProposalStatus `json:"status,omitempty"`
	Reason       string                 `json:"reason,omitempty"`
}

func newIdea(p project.Proposal) idea {
	return idea{p.Title, p.Priority, p.Rationale, p.Evidence, p.Benefit, p.Effort, p.Dependencies, p.Criteria, p.Status, p.Reason}
}

// openFinding is a finding without the fields that only the server uses.
type openFinding struct {
	Kind     project.FindingKind    `json:"kind"`
	Title    string                 `json:"title"`
	Body     string                 `json:"body"`
	File     string                 `json:"file,omitempty"`
	Line     int                    `json:"line,omitempty"`
	Response project.ResponseAction `json:"response,omitempty"`
	Note     string                 `json:"note,omitempty"`
}

func openFindings(findings []project.Finding) (open []openFinding) {
	for _, f := range findings {
		open = append(open, openFinding{f.Kind, f.Title, f.Body, f.File, f.Line, f.ResponseAction, f.ResponseNote})
	}
	return open
}

func (d *Context) improvementContext(s project.Snapshot) error {
	i := s.Project.Improvement
	c := i.Current()
	accepted := s.Accepted()
	batch := batchContext{
		Settings: batchSettings{c.Settings.Mission, c.Settings.AllowedScope(), c.Settings.Check},
		Base:     c.Base, Feedback: c.Feedback,
	}
	for _, it := range c.Items {
		p := c.ItemProposal(it)
		batch.Items = append(batch.Items, itemContext{it.Brief, p.Evidence, p.Criteria, p.Dependencies, it.Status, it.Removed})
	}
	if c.Settings.Check != "" {
		batch.Before, batch.After = c.Before, c.After
	}
	var history []earlierBatch
	switch d.Kind {
	case project.RunInspect:
		// Only the second inspection has a first one to merge.
		if first := c.Inspection; first != nil {
			report := struct {
				Summary   string `json:"summary"`
				Proposals []idea `json:"proposals"`
			}{Summary: first.Summary}
			for _, p := range first.Proposals {
				report.Proposals = append(report.Proposals, newIdea(p))
			}
			var err error
			if d.FirstReport, err = readable(report); err != nil {
				return err
			}
		}
		history = recentBacklog(i.Batches[:len(i.Batches)-1])
	case project.RunScope:
		batch.Critique = c.Critique
	}
	var open []openFinding
	if d.Kind == project.RunFeedback || d.Kind == project.RunEvaluate {
		open = openFindings(s.OpenDefects(s.LastReview(s.BuildTasks())))
	} else {
		open = openFindings(s.OpenFindings(s.LastReview(s.AcceptedTasks())))
	}
	var err error
	d.Improvement, err = readable(struct {
		Batch         batchContext   `json:"batch"`
		RecentBacklog []earlierBatch `json:"recent_backlog,omitempty"`
		OpenFindings  []openFinding  `json:"open_findings,omitempty"`
		AcceptedBrief string         `json:"accepted_brief,omitempty"`
	}{batch, history, open, accepted.Brief})
	return err
}

// readable returns JSON on one line that keeps <, > and & as they are.
func readable(v any) (string, error) {
	var b strings.Builder
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	err := e.Encode(v)
	return b.String(), err
}

type earlierBatch struct {
	Decision    project.BatchDecision `json:"decision"`
	Explanation string                `json:"explanation"`
	Proposals   []idea                `json:"proposals"`
}

// Each batch records its own copy of the choices. Present only the most
// recent disposition of each proposal to the next critic.
func recentBacklog(batches []project.Batch) []earlierBatch {
	var history []earlierBatch
	var seen []project.Proposal
	for _, c := range slices.Backward(batches) {
		b := earlierBatch{Decision: c.Decision, Explanation: cmp.Or(c.Reason, c.Evaluation)}
		for _, p := range c.Proposals {
			if len(seen) < 20 && !slices.ContainsFunc(seen, p.SameSuggestion) {
				seen, b.Proposals = append(seen, p), append(b.Proposals, newIdea(p))
			}
		}
		if len(b.Proposals) > 0 {
			history = append(history, b)
		}
	}
	return history
}

func (o *output) productReview() project.ProductReview {
	var v struct {
		Verdict, Summary string
		Evidence         []string
	}
	if !o.load(&v) {
		return project.ProductReview{}
	}
	if len(v.Evidence) == 0 || len(v.Evidence) > 20 {
		o.problem("give one to twenty observations")
	}
	size := len(v.Summary)
	for n, x := range v.Evidence {
		size += len(x)
		v.Evidence[n] = o.require(x, "evidence")
	}
	if size > 16000 {
		o.problem("summary and evidence exceed 16000 bytes")
	}
	return project.ProductReview{Verdict: o.verdict(v.Verdict), Summary: o.require(v.Summary, "summary"), Evidence: v.Evidence}
}

func (o *output) verdict(value string) project.Verdict {
	v := project.Verdict(value)
	if v != project.VerdictPass && v != project.VerdictFail && v != project.VerdictInconclusive {
		o.problem("invalid verdict")
	}
	return v
}

// proposalJSON is a proposal with its origin, which only the second inspection
// gives.
type proposalJSON struct {
	project.Proposal
	FirstReport []int `json:"first_report"` // the proposals of the first inspection that it covers
	OwnFinding  bool  `json:"own_finding"`
}

type droppedJSON struct {
	Number int
	Reason string
}

// merged checks that the second inspection accounts for every proposal of the
// first. It records who suggested each result and returns what was left out.
func (o *output) merged(p project.Project, proposals []proposalJSON, dropped []droppedJSON) (leftOut string) {
	first := p.Improvement.Current().Inspection.Proposals
	covered := make([]bool, len(first))
	cover := func(n int) bool {
		if n < 1 || n > len(first) {
			o.problem("the first report has no proposal %d", n)
			return false
		}
		covered[n-1] = true
		return true
	}
	for i := range proposals {
		v := &proposals[i]
		for _, n := range v.FirstReport {
			cover(n)
		}
		v.SuggestedBy = nil
		if len(v.FirstReport) > 0 {
			v.SuggestedBy = append(v.SuggestedBy, p.Agents.Planner)
		}
		if v.OwnFinding || len(v.FirstReport) == 0 {
			v.SuggestedBy = append(v.SuggestedBy, p.Agents.Reviewer)
		}
		v.SuggestedBy = slices.Compact(v.SuggestedBy)
	}
	for _, v := range dropped {
		reason := o.require(v.Reason, "the reason for dropping a proposal")
		if v.Number >= 1 && v.Number <= len(first) && covered[v.Number-1] {
			o.problem("proposal %d of the first report must be either in first_report or in dropped, and dropped only once", v.Number)
		} else if cover(v.Number) {
			leftOut += "\n- " + first[v.Number-1].Title + ": " + reason
		}
	}
	for i, ok := range covered {
		if !ok {
			o.problem("proposal %d of the first report must be in first_report of a proposal or in dropped", i+1)
		}
	}
	return leftOut
}

func (o *output) improvement(kind project.ActionKind, p project.Project) project.ImprovementResult {
	c := p.Improvement.Current()
	var v struct {
		Summary, Verdict, Disposition, Verify string
		Checks                                []project.BaselineCheck
		Proposals                             []proposalJSON
		Dropped                               []droppedJSON
		Evidence                              []string
		Removed                               []int
	}
	r := project.ImprovementResult{Action: kind}
	if !o.load(&v) {
		return r
	}
	r.Summary = o.require(v.Summary, "summary")
	if kind == project.InspectProduct || kind == project.CheckScope {
		r.Checks = baselineChecks(v.Checks)
	}
	switch kind {
	case project.InspectProduct:
		if v.Proposals == nil || len(v.Proposals) > maxProposals {
			o.problem("supply zero to %d proposals", maxProposals)
		}
		for _, p := range v.Proposals {
			if p.Priority != "high" && p.Priority != "medium" && p.Priority != "low" {
				o.problem("proposal priority must be high, medium or low")
			}
			o.require(p.Title, "title")
			o.require(p.Rationale, "rationale")
			o.require(p.Evidence, "evidence")
			o.require(p.Benefit, "benefit")
			o.require(p.Effort, "effort")
			if len(p.Criteria) == 0 || len(p.Criteria) > 8 || len(p.Title) > 200 {
				o.problem("each title needs at most 200 bytes and one to eight criteria")
			}
			for _, x := range p.Criteria {
				o.require(x, "criterion")
			}
		}
		if c.Inspection != nil {
			if leftOut := o.merged(p, v.Proposals, v.Dropped); leftOut != "" {
				r.Summary += "\n\nLeft out from the first inspection:" + leftOut
			}
		}
		for _, x := range v.Proposals {
			r.Proposals = append(r.Proposals, x.Proposal)
		}
	case project.ReviewFeedback:
		if v.Disposition != "revise" && v.Disposition != "replan" {
			o.problem("use revise or replan")
		}
		if v.Removed == nil {
			// Without it, items that the owner has removed would come back.
			o.problem("removed is missing; use [] if every item stays")
		}
		for _, n := range v.Removed {
			if n < 1 || n > len(c.Items) {
				o.problem("removed lists item %d, which does not exist", n)
			}
		}
		r.Disposition, r.Removed = v.Disposition, v.Removed
	case project.CheckScope, project.EvaluateCandidate:
		r.Verdict = o.verdict(v.Verdict)
		if kind != project.CheckScope {
			r.Verify = o.require(v.Verify, "verify")
			if len(v.Evidence) != len(c.Items) {
				o.problem("give one observation per batch item in order")
			}
			for _, x := range v.Evidence {
				o.require(x, "evidence")
			}
			r.Evidence = v.Evidence
		}
	}
	if len(r.Summary) > 16000 {
		o.problem("summary exceeds 16000 bytes, including reasons for dropped proposals")
	}
	return r
}

// These optional notes are hints for other planners. Skip incomplete or
// oversized entries so a useful turn doesn't need repeating for missing notes.
func baselineChecks(checks []project.BaselineCheck) []project.BaselineCheck {
	var out []project.BaselineCheck
	for _, c := range checks {
		c.Command = strings.TrimSpace(c.Command)
		c.Toolchain = strings.TrimSpace(c.Toolchain)
		c.Detail = strings.TrimSpace(c.Detail)
		if c.Command == "" || c.Toolchain == "" || c.Detail == "" || len(c.Command)+len(c.Toolchain)+len(c.Detail) > 600 {
			continue
		}
		switch c.Status {
		case "pass", "fail", "blocked":
			out = append(out, c)
		}
		if len(out) == project.MaxBaselineChecks {
			break
		}
	}
	return out
}
