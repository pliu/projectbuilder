package roles

import (
	"fmt"
	"slices"
	"strings"

	"github.com/pliu/projectbuilder/internal/markdown"
	"github.com/pliu/projectbuilder/internal/project"
)

// GitHub accepts titles of 256 and bodies of 65536 characters.
const (
	maxTitle = 250
	maxBody  = 60000
)

// PullRequest is the text of a project's pull request.
type PullRequest struct {
	Title, Body string
	HasDefects  bool // some are unresolved, and the body lists them
	// Attempted is the body from a delivery that failed before the owner finished the build
	// without publishing it. The pull request may already have it.
	Attempted string
}

// DescribePullRequest writes the pull request for a finished build, or for all accepted
// changes that the owner publishes together.
func DescribePullRequest(s project.Snapshot, revisions []project.DesignRevision) PullRequest {
	pr := PullRequest{Title: markdown.Shorten(markdown.OneLine(s.Project.Name), maxTitle)}
	c := changes{s, revisions}
	if i := s.Project.Improvement; !i.Publishing() {
		pr.Body, pr.HasDefects = fit(func(limit int) (string, bool) { return c.build(s.BuildNumber(), limit) })
	} else {
		pr.Body, pr.HasDefects = fit(c.accepted)
		// Only the first one can have been tried, since those after it wait for it.
		if first := i.Unpublished[0]; c.batch(first) == nil {
			body, defects := fit(func(limit int) (string, bool) { return c.build(first, limit) })
			if pr.Attempted = body; len(i.Unpublished) == 1 {
				pr.Body, pr.HasDefects = body, defects
			}
		}
	}
	return pr
}

// fit writes a body that isn't too long. Every task and defect should be listed, so each gets
// less text if needed, and finally only its title.
func fit(write func(limit int) (string, bool)) (body string, hasDefects bool) {
	limit := 4000
	body, hasDefects = write(limit)
	for len([]rune(body)) > maxBody && limit > 20 {
		limit /= 2
		body, _ = write(limit)
	}
	return markdown.Shorten(body, maxBody), hasDefects
}

type changes struct {
	project.Snapshot
	revisions []project.DesignRevision
}

// batch returns the accepted batch that a build made, or nil if it is the owner's own.
func (c changes) batch(build int) *project.Batch {
	batches := c.Project.Improvement.Batches
	i := slices.IndexFunc(batches, func(b project.Batch) bool { return b.Build == build && b.Decision == project.BatchAccepted })
	if i < 0 {
		return nil
	}
	return &batches[i]
}

// find returns a build with its tasks and the summary of its design.
func (c changes) find(number int) (b project.Build, tasks []project.Task, summary string) {
	if b = c.Build(); number < b.Number {
		b = c.PreviousBuilds[number-1]
	}
	for _, t := range c.Tasks {
		if c.TaskBuild(t.Number) == number {
			tasks = append(tasks, t)
		}
	}
	for _, r := range c.revisions {
		if r.Number == b.Revision {
			summary = r.Summary
		}
	}
	return b, tasks, summary
}

// accepted lists what has been accepted since the last publication. It leaves out the design,
// tasks and defects of a later attempt that was rejected.
func (c changes) accepted(limit int) (body string, hasDefects bool) {
	var out strings.Builder
	var defects string
	out.WriteString("## Accepted changes\n\n")
	for _, number := range c.Project.Improvement.Unpublished {
		// The next build is reviewed with what this one left open.
		defects = ""
		if batch := c.batch(number); batch != nil {
			for _, item := range batch.Items {
				if v := batch.ItemProposal(item); v != nil && item.Status == project.ItemPassed && !item.Removed {
					fmt.Fprintf(&out, "- Build %d · %s (%s)\n", number, markdown.Escape(markdown.OneLine(v.Title)), batch.Candidate)
				}
			}
			continue
		}
		b, tasks, summary := c.find(number)
		fmt.Fprintf(&out, "- Build %d · %s (%s)\n", number, markdown.Escape(short(summary, limit)), b.EndSHA)
		for _, t := range tasks {
			fmt.Fprintf(&out, "  - %s\n", markdown.Escape(short(t.Title, limit)))
		}
		// Unlike a batch, it is accepted even with open defects.
		defects = openDefects(c.Snapshot, number, c.ReviewAfter(b.LastTask), limit)
	}
	out.WriteString("\n")
	out.WriteString(unresolved(defects))
	return out.String(), defects != ""
}

// minDetail is the shortest text that is worth including besides a title.
const minDetail = 100

// build describes one build, with each text in it shortened to a number of characters.
func (c changes) build(number, limit int) (body string, hasDefects bool) {
	b, tasks, summary := c.find(number)
	var out strings.Builder
	if summary != "" {
		out.WriteString(long(summary, limit) + "\n\n")
	}
	fmt.Fprintf(&out, "The design is in `%s`.\n\n## Tasks\n\n", c.Project.DocsDir())
	for _, t := range tasks {
		fmt.Fprintf(&out, "%d. %s (done)\n", t.Number, markdown.Escape(short(t.Title, limit)))
	}
	defects := openDefects(c.Snapshot, number, c.ReviewAfter(b.LastTask), limit)
	if defects != "" {
		out.WriteString("\n" + unresolved(defects))
	}
	return out.String(), defects != ""
}

// Agents wrote these texts, so none may affect how the rest is displayed.
func long(text string, limit int) string { return markdown.Quote(markdown.Shorten(text, limit)) }
func short(text string, limit int) string {
	return markdown.Shorten(markdown.OneLine(text), min(limit, 200))
}

func unresolved(defects string) string {
	if defects == "" {
		return ""
	}
	return "## Unresolved defects\n\nThe reviews ended with these problems still open.\n\n" + defects
}

// openDefects lists what the final review of a build left open.
func openDefects(s project.Snapshot, build int, review project.Task, limit int) string {
	var defects strings.Builder
	for _, f := range s.OpenDefects(review) {
		fmt.Fprintf(&defects, "- Build %d: %s\n", build, markdown.Escape(short(f.Title, limit)))
		if limit < minDetail {
			continue
		}
		var details []string
		if f.File != "" {
			location := short(strings.ReplaceAll(f.File, "`", "'"), limit)
			if f.Line > 0 {
				location = fmt.Sprintf("%s:%d", location, f.Line)
			}
			details = append(details, "`"+location+"`")
		}
		details = append(details, long(f.Body, limit))
		if f.ResponseAction == project.ResponseDisputed {
			details = append(details, "The implementer disagreed:", long(f.ResponseNote, limit))
		}
		for _, d := range details {
			// Indented text belongs to the list item.
			defects.WriteString("\n  " + strings.ReplaceAll(d, "\n", "\n  ") + "\n")
		}
		defects.WriteString("\n")
	}
	return defects.String()
}
