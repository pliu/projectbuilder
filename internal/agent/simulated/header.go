package simulated

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/pliu/projectbuilder/internal/markdown"
	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/roles"
)

// PromptPrefix serializes only the details needed for deterministic simulation.
func (*Agent) PromptPrefix(d roles.Context) string {
	h := Header{
		Product: d.Kind == project.RunEvaluate && !d.Project.Improvement.Live(), Repaired: len(d.Repairs) > 0,
		Kind: string(d.Kind), Project: d.Project.Name, Brief: markdown.Shorten(d.Project.Brief, 500),
		Revision: d.Project.CurrentRevision, Guidance: d.Guidance != "", Directives: Directives(d.Project.Brief),
		PreviousTasks: d.Previous.LastTask, PreviousRevision: d.Previous.Revision, Round: len(d.Rounds),
		BuildReview: d.Task.IsBuildReview(), Task: d.Task.Number, Stage: string(d.Task.Stage), Iteration: d.Task.Iteration, Attempt: d.Attempt, Limited: d.Limited,
	}
	if i := d.Project.Improvement; i.Live() {
		h.Batch = i.Current().Number
		c := i.Current()
		h.Items = len(c.Items)
		h.BatchStage = string(i.Stage)
		h.Criteria = h.Items
		if item := c.Item(); item != nil && i.Stage == project.ImprovementFocus {
			h.Criteria = len(c.ItemProposal(*item).Criteria)
		}
		h.Directives = Directives(i.Current().Settings.Mission)
	}
	if d.Revision != nil {
		for _, c := range d.Revision.Comments {
			h.Comments = append(h.Comments, HeaderComment{ID: c.ID, Document: c.Document, Body: c.Body})
		}
	}
	if d.Kind == project.RunImplement {
		for _, f := range d.Findings {
			h.Findings = append(h.Findings, f.ID)
		}
	}
	return h.String() + "\n\n"
}

// Header is the first line of a simulated turn's prompt.
type Header struct {
	Items            int             `json:"items,omitempty"`
	BatchStage       string          `json:"batch_stage,omitempty"`
	BuildReview      bool            `json:"build_review,omitempty"`
	Product          bool            `json:"product,omitempty"`
	Repaired         bool            `json:"repaired,omitempty"`
	Criteria         int             `json:"criteria,omitempty"`
	Batch            int             `json:"batch,omitempty"`
	PreviousTasks    int             `json:"previous_tasks,omitempty"` // task numbers continue across builds
	PreviousRevision int             `json:"previous_revision,omitempty"`
	Kind             string          `json:"kind"` // as in project.RunKind
	Project          string          `json:"project"`
	Brief            string          `json:"brief,omitempty"`    // may be shortened
	Round            int             `json:"round,omitempty"`    // question rounds answered so far
	Revision         int             `json:"revision,omitempty"` // latest design; 0 if there is none
	Task             int             `json:"task,omitempty"`
	Stage            string          `json:"stage,omitempty"`
	Iteration        int             `json:"iteration,omitempty"`
	Attempt          int             `json:"attempt"`            // 1 for the first
	Limited          bool            `json:"limited,omitempty"`  // an earlier try at this turn hit a usage limit
	Guidance         bool            `json:"guidance,omitempty"` // a human retried and gave advice
	Comments         []HeaderComment `json:"comments,omitempty"` // that need a response
	Findings         []string        `json:"findings,omitempty"` // ids that need a response
	Directives       []string        `json:"directives,omitempty"`
}

// HeaderComment is a design comment.
type HeaderComment struct {
	ID       string `json:"id"`
	Document string `json:"document,omitempty"` // empty means the whole design
	Body     string `json:"body"`
}

const (
	headerStart = "<!-- projectbuilder "
	headerEnd   = " -->"
)

// String returns the header as one line of Markdown that is not displayed.
func (h Header) String() string {
	b, err := json.Marshal(h) // escapes < and >, so the comment can't end early
	if err != nil {
		panic(err) // it contains only text and numbers
	}
	return headerStart + string(b) + headerEnd
}

// ParseHeader reads the header of a prompt.
func ParseHeader(prompt string) (Header, error) {
	var h Header
	line, _, _ := strings.Cut(prompt, "\n")
	text, ok := strings.CutPrefix(line, headerStart)
	if ok {
		text, ok = strings.CutSuffix(text, headerEnd)
	}
	if !ok {
		return h, errors.New("the prompt does not start with a header")
	}
	if err := json.Unmarshal([]byte(text), &h); err != nil {
		return h, fmt.Errorf("read the prompt header: %w", err)
	}
	return h, nil
}
