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

	write := pullRequestBody
	if s.Project.Improvement.Publishing() {
		// The latest attempt may have been rejected. Publish only the
		// accepted changes, without that attempt's design, tasks or defects.
		write = acceptedChanges
	}
	// Every task and defect should be listed, so a body that is too long gets
	// less text for each, and finally only their titles.
	limit := 4000
	pr.Body, pr.HasDefects = write(s, limit)
	for len([]rune(pr.Body)) > maxBody && limit > 20 {
		limit /= 2
		pr.Body, _ = write(s, limit)
	}
	pr.Body = markdown.Shorten(pr.Body, maxBody)
	return pr
}

func acceptedChanges(s project.Snapshot, limit int) (body string, hasDefects bool) {
	i := s.Project.Improvement
	var out strings.Builder
	var defects string
	out.WriteString("## Accepted improvements\n\n")
	batches := make(map[int]project.Batch)
	for _, c := range i.Batches {
		if c.Decision == project.BatchAccepted {
			batches[c.Build] = c
		}
	}
	for _, number := range i.Unpublished {
		// The last review covers the whole product, with what earlier builds left open.
		defects = ""
		if c, ok := batches[number]; ok {
			for _, item := range c.Items {
				if v := c.ItemProposal(item); v != nil && item.Status == "passed" && !item.Removed {
					fmt.Fprintf(&out, "- Build %d · %s (%s)\n", number, markdown.Escape(markdown.OneLine(v.Title)), c.Candidate)
				}
			}
		} else {
			// A manual continuation based on pending improvements was also held locally.
			build := s.Build()
			if number < build.Number {
				build = s.PreviousBuilds[number-1]
			}
			fmt.Fprintf(&out, "- Build %d · %s (%s)\n", number, markdown.Escape(markdown.Shorten(markdown.OneLine(build.Brief), 200)), build.EndSHA)
			// Unlike a batch, it is accepted even with open defects.
			defects = openDefects(s, number, s.ReviewAfter(build.LastTask), limit)
		}
	}
	out.WriteString("\n")
	out.WriteString(unresolved(defects))
	return out.String(), defects != ""
}

// minDetail is the shortest text that is worth including besides a title.
const minDetail = 100

// pullRequestBody shortens each text in it to a number of characters.
func pullRequestBody(s project.Snapshot, limit int) (body string, hasDefects bool) {
	var b strings.Builder
	if s.Revision != nil {
		b.WriteString(long(s.Revision.Summary, limit) + "\n\n")
	}
	fmt.Fprintf(&b, "The design is in `%s`.\n\n## Tasks\n\n", s.Project.DocsDir())
	for _, t := range s.BuildTasks() {
		fmt.Fprintf(&b, "%d. %s (done)\n", t.Number, markdown.Escape(short(t.Title, limit)))
	}
	defects := openDefects(s, s.BuildNumber(), s.FinalReview(), limit)
	if defects != "" {
		b.WriteString("\n" + unresolved(defects))
	}
	return b.String(), defects != ""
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
