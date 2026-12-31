package roles

import (
	"fmt"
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
	// Attempted is the body if only the first of these builds was published. The pull request
	// may have it already, from an attempt that failed before that was recorded.
	Attempted string
}

// DescribePullRequest writes the pull request for all accepted builds that the owner publishes
// together.
func DescribePullRequest(s project.Snapshot, revisions []project.DesignRevision) PullRequest {
	c := changes{s, revisions}
	builds := s.Project.Work.Unpublished
	pr := PullRequest{Title: markdown.Shorten(markdown.OneLine(s.Project.Name), maxTitle)}
	pr.Body, pr.HasDefects = fit(func(limit int) (string, bool) { return c.describe(builds, limit) })
	pr.Attempted, _ = fit(func(limit int) (string, bool) { return c.describe(builds[:1], limit) })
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

// describe says more about a single build of the owner's own than about several.
func (c changes) describe(builds []int, limit int) (body string, hasDefects bool) {
	if len(builds) == 1 && !c.discovered(builds[0]) {
		return c.build(builds[0], limit)
	}
	return c.accepted(builds, limit)
}

// discovered reports whether a build made the agents' own proposals.
func (c changes) discovered(build int) bool {
	b := c.Project.AcceptedBatch(build)
	return b != nil && b.Settings.Discover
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
func (c changes) accepted(builds []int, limit int) (body string, hasDefects bool) {
	var out strings.Builder
	var open, failed string
	out.WriteString("## Accepted changes\n\n")
	for _, number := range builds {
		b, tasks, summary := c.find(number)
		if batch := c.Project.AcceptedBatch(number); c.discovered(number) {
			for _, item := range batch.Items {
				if v := batch.ItemProposal(item); v != nil && item.Status == project.ItemPassed && !item.Removed {
					fmt.Fprintf(&out, "- Build %d · %s (%s)\n", number, markdown.Escape(markdown.OneLine(v.Title)), batch.Candidate)
				}
			}
		} else {
			fmt.Fprintf(&out, "- Build %d · %s (%s)\n", number, markdown.Escape(short(summary, limit)), b.EndSHA)
			for _, t := range tasks {
				fmt.Fprintf(&out, "  - %s\n", markdown.Escape(short(t.Title, limit)))
			}
		}
		// The next build is reviewed with the defects that this one left open.
		open = openDefects(c.Snapshot, number, c.ReviewAfter(b.LastTask), limit)
		failed += c.failedCheck(number, limit)
	}
	out.WriteString("\n")
	out.WriteString(unresolved(open + failed))
	return out.String(), open+failed != ""
}

// failedCheck says why the final check of a build failed that the owner accepted anyway.
func (c changes) failedCheck(build, limit int) string {
	batch := c.Project.AcceptedBatch(build)
	if batch == nil || batch.FailedEvaluation() == "" {
		return ""
	}
	return fmt.Sprintf("- Build %d: The final check failed\n", build) + details(limit, long(batch.Evaluation, limit))
}

// details belong to a list item, so they are indented. They are left out if there is no room.
func details(limit int, texts ...string) string {
	if limit < minDetail {
		return ""
	}
	var out strings.Builder
	for _, t := range texts {
		out.WriteString("\n  " + strings.ReplaceAll(t, "\n", "\n  ") + "\n")
	}
	return out.String() + "\n"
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
	defects := openDefects(c.Snapshot, number, c.ReviewAfter(b.LastTask), limit) + c.failedCheck(number, limit)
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
	return "## Unresolved defects\n\nThese problems were still open when the owner accepted the changes.\n\n" + defects
}

// openDefects lists what the final review of a build left open.
func openDefects(s project.Snapshot, build int, review project.Task, limit int) string {
	var defects strings.Builder
	for _, f := range s.OpenDefects(review) {
		fmt.Fprintf(&defects, "- Build %d: %s\n", build, markdown.Escape(short(f.Title, limit)))
		var parts []string
		if f.File != "" {
			location := short(strings.ReplaceAll(f.File, "`", "'"), limit)
			if f.Line > 0 {
				location = fmt.Sprintf("%s:%d", location, f.Line)
			}
			parts = append(parts, "`"+location+"`")
		}
		parts = append(parts, long(f.Body, limit))
		if f.ResponseAction == project.ResponseDisputed {
			parts = append(parts, "The implementer disagreed:", long(f.ResponseNote, limit))
		}
		defects.WriteString(details(limit, parts...))
	}
	return defects.String()
}
