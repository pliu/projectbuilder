package roles

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"

	"github.com/pliu/projectbuilder/internal/project"
)

const maxProposals = 10

func (d *Context) improvementContext(s project.Snapshot) error {
	i := s.Project.Improvement
	c := *i.Current()
	// The planning template quotes these separately. Keep them out of the
	// candidate evaluator's input, including on a rerun.
	c.Checks = nil
	c.Settings.Scope = c.Settings.AllowedScope()
	// Keep reruns independent of the previous evaluator's conclusion.
	c.Verdict, c.Evidence, c.Reason, c.Evaluation, c.Verify = "", nil, "", "", ""
	accepted := s.Accepted()
	d.Imported = accepted.Number == 0
	var history []earlierBatch
	first := c.Inspection
	c.Inspection = nil // only the second inspection uses it, separately
	if d.Kind == project.RunInspect {
		if first != nil {
			data, err := json.Marshal(first)
			if err != nil {
				return err
			}
			d.FirstReport = string(data)
		}
		history = recentBacklog(i.Batches[:len(i.Batches)-1])
	} else {
		c.Proposals = nil
		for _, it := range c.Items {
			c.Proposals = append(c.Proposals, *i.Current().ItemProposal(it))
		}
	}
	built := d.Kind == project.RunFeedback || d.Kind == project.RunEvaluate
	build := accepted.Number
	if built {
		build = s.BuildNumber()
	}
	var tasks []project.Task
	for _, t := range s.Tasks {
		if s.TaskBuild(t.Number) == build {
			tasks = append(tasks, t)
		}
	}
	open := s.OpenFindings(s.LastReview(tasks))
	if built {
		open = s.OpenDefects(s.LastReview(tasks))
	}
	data, err := json.Marshal(map[string]any{"batch": c, "recent_backlog": history, "open_findings": open, "accepted_brief": accepted.Brief})
	if err != nil {
		return err
	}
	d.Improvement = string(data)
	return nil
}

type earlierBatch struct {
	Decision    project.BatchDecision `json:"decision"`
	Explanation string                `json:"explanation"`
	Proposals   []project.Proposal    `json:"proposals"`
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
				seen, b.Proposals = append(seen, p), append(b.Proposals, p)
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
