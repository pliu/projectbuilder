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
}

// DescribePullRequest writes the pull request for a finished project.
func DescribePullRequest(s project.Snapshot) PullRequest {
	pr := PullRequest{Title: markdown.Shorten(markdown.OneLine(s.Project.Name), maxTitle)}
	accepted := acceptedChanges(s.Project.Improvement.PendingPublication())
	if s.Project.Improvement.Publishing() {
		// The latest attempt may have been rejected. Publish only the
		// accepted changes, without that attempt's design, tasks or defects.
		pr.Body = markdown.Shorten(accepted, maxBody)
		return pr
	}
	// Every task and defect should be listed, so a body that is too long gets
	// less text for each, and finally only their titles.
	limit := 4000
	pr.Body, pr.HasDefects = pullRequestBody(s, limit)
	for len([]rune(accepted+pr.Body)) > maxBody && limit > 20 {
		limit /= 2
		pr.Body, _ = pullRequestBody(s, limit)
	}
	pr.Body = markdown.Shorten(accepted+pr.Body, maxBody)
	return pr
}

func acceptedChanges(cycles []project.Cycle) string {
	if len(cycles) == 0 {
		return ""
	}
	var out strings.Builder
	out.WriteString("## Accepted improvements\n\n")
	for _, c := range cycles {
		if v := c.SelectedProposal(); v != nil {
			fmt.Fprintf(&out, "- Build %d · %s (%s)\n", c.Build, markdown.Escape(markdown.OneLine(v.Title)), c.Candidate)
		}
	}
	out.WriteString("\n")
	return out.String()
}

// minDetail is the shortest text that is worth including besides a title.
const minDetail = 100

// pullRequestBody shortens each text in it to a number of characters.
func pullRequestBody(s project.Snapshot, limit int) (body string, hasDefects bool) {
	// Agents wrote these texts, so none may affect how the rest is displayed.
	long := func(text string) string { return markdown.Quote(markdown.Shorten(text, limit)) }
	short := func(text string) string { return markdown.Shorten(markdown.OneLine(text), min(limit, 200)) }
	title := func(text string) string { return markdown.Escape(short(text)) }

	var tasks, defects strings.Builder
	work := s.BuildTasks()
	reviewed := s.ReviewedWork(work)
	for _, t := range work {
		status := "done"
		if t.Status == project.TaskDoneWithIssues && !reviewed[0].IsBuildReview() {
			status = "unresolved defects"
		}
		fmt.Fprintf(&tasks, "%d. %s (%s)\n", t.Number, title(t.Title), status)
	}
	for _, t := range reviewed {
		for _, f := range s.OpenFindings(t) {
			if f.Kind != project.KindDefect {
				continue
			}
			if t.IsBuildReview() {
				fmt.Fprintf(&defects, "- Build %d: %s\n", s.BuildNumber(), title(f.Title))
			} else {
				fmt.Fprintf(&defects, "- Task %d: %s\n", t.Number, title(f.Title))
			}
			if limit < minDetail {
				continue
			}
			var details []string
			if f.File != "" {
				location := short(strings.ReplaceAll(f.File, "`", "'"))
				if f.Line > 0 {
					location = fmt.Sprintf("%s:%d", location, f.Line)
				}
				details = append(details, "`"+location+"`")
			}
			details = append(details, long(f.Body))
			if f.ResponseAction == project.ResponseDisputed {
				details = append(details, "The implementer disagreed:", long(f.ResponseNote))
			}
			for _, d := range details {
				// Indented text belongs to the list item.
				defects.WriteString("\n  " + strings.ReplaceAll(d, "\n", "\n  ") + "\n")
			}
			defects.WriteString("\n")
		}
	}
	var b strings.Builder
	if s.Revision != nil {
		b.WriteString(long(s.Revision.Summary) + "\n\n")
	}
	fmt.Fprintf(&b, "The design is in `%s`.\n\n## Tasks\n\n%s", s.Project.DocsDir(), tasks.String())
	if defects.Len() > 0 {
		b.WriteString("\n## Unresolved defects\n\nThe reviews ended with these problems still open.\n\n" + defects.String())
	}
	return b.String(), defects.Len() > 0
}
