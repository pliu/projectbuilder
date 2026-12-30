package engine

import (
	"context"
	"fmt"

	"github.com/pliu/projectbuilder/internal/gitops"
	"github.com/pliu/projectbuilder/internal/project"
)

// replacedDocuments lists the documents that a new design retires if it omits
// them: those of the accepted design, and of the build's own earlier revisions if
// feedback on a batch changed it. A rejected build left none in the repo.
func (a *action) replacedDocuments() (files []string) {
	for _, r := range a.revisions {
		if r.Decision == project.DecisionApproved &&
			(r.Number == a.snapshot.Accepted().Revision || r.Number > a.snapshot.Previous().Revision) {
			files = append(files, paths(r.Documents)...)
		}
	}
	return files
}

// publishDesign commits the approved design as the only change since the start.
func (a *action) publishDesign(ctx context.Context) (project.Result, error) {
	p := a.snapshot.Project
	if err := a.finishReset(ctx, p); err != nil {
		return nil, err
	}
	// Approval and publication can be separated by a pause or shutdown.
	if err := a.requireClean(ctx, p.DesignBase()); err != nil {
		return nil, err
	}
	// From here on, the build has a checkout of its own. A revised design continues in it.
	if !p.InCandidate() {
		if err := gitops.Candidate(ctx, a.Workspace.RepoDir(p), a.Workspace.CandidateDir(p), p.WorkBranch, p.BaseSHA); err != nil {
			return nil, err
		}
	}
	// This also keeps git from converting the design.
	if err := a.reset(ctx, p, p.DesignBase()); err != nil {
		return nil, err
	}
	var done project.DesignPublished
	err := a.whole(ctx, p, func(ctx context.Context, dir string) (err error) {
		if err := a.Workspace.PublishDesign(p, *a.snapshot.Revision); err != nil {
			return fmt.Errorf("the approved design can't be used: %w", err)
		}
		files := paths(a.snapshot.Revision.Documents)
		imported := p.BaseSHA
		if len(a.snapshot.PreviousBuilds) > 0 {
			imported = a.snapshot.PreviousBuilds[0].StartSHA
		}
		kept, err := gitops.RestoreOtherFiles(ctx, dir, imported, p.DocsDir(), files, a.replacedDocuments())
		if err != nil {
			return err
		}
		files = append(files, kept...)
		if err := gitops.Stage(ctx, dir, p.DocsDir()); err != nil {
			return err
		}
		message := "Add the architecture of " + p.Name
		if a.snapshot.Accepted().Number > 0 {
			message = fmt.Sprintf("Update the architecture of %s for build %d", p.Name, a.snapshot.BuildNumber())
		}
		done.Commit, err = gitops.CommitDesign(ctx, dir, message)
		if err != nil {
			return err
		}
		return gitops.CheckDocuments(ctx, dir, done.Commit, p.DocsDir(), files)
	})
	return done, err
}
