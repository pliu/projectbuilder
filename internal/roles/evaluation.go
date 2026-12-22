package roles

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/pliu/projectbuilder/internal/project"
)

func (d *Context) improvementContext(s project.Snapshot) error {
	i := s.Project.Improvement
	c := *i.Current()
	// The planning template quotes these separately. Keep them out of the
	// candidate evaluator's input, including on a rerun.
	c.Checks = nil
	// Keep reruns independent of the previous evaluator's conclusion.
	c.Verdict, c.Evidence, c.Reason, c.Evaluation = "", nil, "", ""
	if c.Rerun != nil {
		c.After, c.Rerun = c.Rerun, nil
	}
	accepted := s.Accepted()
	d.Imported = accepted.Number == 0
	var history []project.Proposal
	for _, old := range slices.Backward(i.Cycles[:len(i.Cycles)-1]) {
		history = append(history, old.Proposals...)
		if len(history) >= 20 {
			break
		}
	}
	var defects []project.Finding
	build := accepted.Number
	if d.Kind == project.RunEvaluate {
		build = s.BuildNumber()
	}
	var tasks []project.Task
	for _, t := range s.Tasks {
		if s.TaskBuild(t.Number) == build {
			tasks = append(tasks, t)
		}
	}
	for _, t := range s.ReviewedWork(tasks) {
		if d.Kind == project.RunEvaluate {
			defects = append(defects, s.OpenDefects(t)...)
		} else {
			defects = append(defects, s.OpenFindings(t)...)
		}
	}
	data, err := json.Marshal(map[string]any{"cycle": c, "recent_backlog": history, "open_findings": defects, "accepted_brief": accepted.Brief})
	if err != nil {
		return err
	}
	d.Improvement = string(data)
	return nil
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

func (o *output) improvement(kind project.ActionKind, c *project.Cycle) project.ImprovementResult {
	var v struct {
		Summary, Verdict string
		Checks           []project.BaselineCheck
		Proposals        []project.Proposal
		Evidence         []string
	}
	r := project.ImprovementResult{Action: kind}
	if !o.load(&v) {
		return r
	}
	r.Summary = o.require(v.Summary, "summary")
	if kind == project.InspectProduct || kind == project.RankProposals || kind == project.CheckScope {
		r.Checks = baselineChecks(v.Checks)
	}
	if len(v.Summary) > 16000 {
		o.problem("summary exceeds 16000 bytes")
	}
	switch kind {
	case project.RankProposals:
		if v.Proposals == nil || len(v.Proposals) > 5 {
			o.problem("supply zero to five proposals")
		}
		for _, p := range v.Proposals {
			o.require(p.Title, "title")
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
		r.Proposals = v.Proposals
	case project.CheckScope, project.EvaluateCandidate:
		r.Verdict = o.verdict(v.Verdict)
		if kind == project.EvaluateCandidate {
			if p := c.SelectedProposal(); p == nil || len(v.Evidence) != len(p.Criteria) {
				o.problem("give one observation per criterion")
			}
			for _, x := range v.Evidence {
				o.require(x, "evidence")
			}
			r.Evidence = v.Evidence
		}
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
