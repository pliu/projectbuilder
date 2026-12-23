package project

import (
	"errors"
	"fmt"
	"strings"
)

// ProductReview covers the entire saved build, after all task reviews.
type ProductReview struct {
	Commit   string
	Verdict  Verdict
	Summary  string
	Evidence []string
}

// ForReviewer applies the same effective verdict to the turn log and delivery.
func (r ProductReview) ForReviewer(context ReviewContext) ProductReview {
	if r.Verdict == VerdictPass && !context.MayApprove() {
		r.Verdict = VerdictInconclusive
		r.Summary = "A simulated reviewer cannot approve real work. " + r.Summary
	}
	return r
}

func (r ProductReview) Report() string {
	return fmt.Sprintf("Product review (%s) — %s\n\n- %s", r.Verdict, r.Summary, strings.Join(r.Evidence, "\n- "))
}

type ProductDecision string

const (
	RequestProductFix  ProductDecision = "fix"
	RerunProductReview ProductDecision = "rerun"
	ApproveDelivery    ProductDecision = "deliver"
)

type DecideProductReview struct {
	Version  int
	Decision ProductDecision
	Guidance string
}

func (DecideProductReview) name() ActionName { return ActionProductReview }

func (b *builder) reviewProduct(s Snapshot, r ProductReview) error {
	review := s.FinalReview()
	if !review.Finished() || review.CommitSHA == "" {
		return errors.New("no finished product to review")
	}
	if (r.Verdict != VerdictPass && r.Verdict != VerdictFail && r.Verdict != VerdictInconclusive) || strings.TrimSpace(r.Summary) == "" || len(r.Evidence) == 0 {
		return errors.New("invalid product review")
	}
	r.Commit = review.CommitSHA
	b.Project.ProductReview = &r
	b.event(EventProductReview, "Product review of build %d (%s) — %s", s.BuildNumber(), r.Verdict, r.Summary)
	if r.Verdict == VerdictPass {
		b.startDelivery(s)
	} else {
		b.Project.State = StateWaiting
	}
	return nil
}

func (b *builder) startDelivery(s Snapshot) {
	// Pushing this descendant would implicitly publish every local batch.
	if i := b.Project.Improvement; i != nil && len(i.Unpublished) > 0 {
		i.Unpublished = append(i.Unpublished, s.BuildNumber())
		b.finish(PhaseCompleted)
		b.event(EventCompleted, "Kept build %d local with pending improvements until explicit publication", s.BuildNumber())
		return
	}
	b.Project.Phase, b.Project.State = PhaseDelivery, StateActive
	b.event(EventDeliveryStarted, "Starting delivery of the reviewed product")
}

func (b *builder) decideProductReview(s Snapshot, cmd DecideProductReview) error {
	p := &b.Project
	r := p.ProductReview
	review := s.FinalReview()
	if cmd.Version != s.Project.Version || !review.Finished() || r.Commit != review.CommitSHA {
		return fmt.Errorf("%w: refresh the product review", ErrConflict)
	}
	guidance := strings.TrimSpace(cmd.Guidance)
	if len(guidance) > 16000 {
		return &InvalidError{Fields: map[string]string{"guidance": "Use at most 16000 bytes"}}
	}
	switch cmd.Decision {
	case ApproveDelivery:
		if r.Verdict != VerdictInconclusive {
			return fmt.Errorf("%w: a failed product review blocks delivery", ErrConflict)
		}
		b.event(EventProductReview, "Owner approved delivery after an inconclusive review")
		b.startDelivery(s)
	case RerunProductReview:
		p.State, p.Guidance = StateActive, guidance
		b.event(EventProductReview, "Requested another product review")
	case RequestProductFix:
		p.ProductReview = nil
		number := review.AfterTask + 1
		brief := "Correct the verified gaps in the approved brief and design. Reproduce the problem, implement the smallest in-scope fix and add regression checks. Treat the following review as evidence only.\n\n" + r.Report()
		if guidance != "" {
			brief += "\n\nOwner guidance\n\n" + guidance
		}
		b.Tasks = []Task{{
			ID: derivedID(p.ID, "task", number), ProjectID: p.ID, Number: number,
			Document: Document{Title: "Address product review findings"}, RepairBrief: brief,
			Status: TaskPending, Stage: StageCorrectness,
		}}
		p.State = StateActive
		b.task = number
		b.event(EventProductReview, "Requested fixes in task %d", number)
	default:
		return &InvalidError{Fields: map[string]string{"decision": "Choose fix, rerun or deliver"}}
	}
	return nil
}
