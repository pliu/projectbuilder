package server

import "github.com/pliu/projectbuilder/internal/project"

// The fields with omitempty can be left out of a request.

// CreateProjectRequest is the body of POST /api/projects.
type CreateProjectRequest struct {
	Work             WorkSettings         `json:"work"`
	PullRequest      bool                 `json:"pull_request,omitempty"`
	ExpectedDelivery project.DeliveryKind `json:"expected_delivery,omitempty"`
	Name             string               `json:"name"`
	Notes            string               `json:"notes,omitempty"`
	Source           SourceRequest        `json:"source"`
	Agents           Agents               `json:"agents"`
}

// SourceRequest is where a project starts. An empty branch means the default one.
type SourceRequest struct {
	Kind       project.SourceKind `json:"kind"`
	URL        string             `json:"url,omitempty"`
	BaseBranch string             `json:"base_branch,omitempty"`
}

// EditRequest is the body of PATCH /api/projects/{id}.
type EditRequest struct {
	Name  *string `json:"name,omitempty"`
	Notes *string `json:"notes,omitempty"`
}

// AnswersRequest answers questions by their id. Others are left to the planner.
type AnswersRequest struct {
	Round   int               `json:"round"`
	Answers map[string]string `json:"answers"`
}

type ApproveRequest struct {
	Hashes   []string `json:"hashes"`
	Revision int      `json:"revision"`
}

type FeedbackRequest struct {
	Revision int              `json:"revision"`
	Comments []CommentRequest `json:"comments"`
}

// CommentRequest is about the whole design if the document is empty.
type CommentRequest struct {
	Document string `json:"document,omitempty"`
	Body     string `json:"body"`
}

// DiscardWorkRequest names the version of the project that the owner has seen.
type DiscardWorkRequest struct {
	Version int `json:"version"`
}

type RetryRequest struct {
	Guidance string `json:"guidance,omitempty"`
}

type Selection struct {
	Proposal string `json:"proposal"`
	Text     string `json:"text,omitempty"`
}
type WorkRequest struct {
	Items []Selection `json:"items,omitempty"`

	Version   int                   `json:"version"`
	Operation project.WorkOperation `json:"operation"`
	Settings  WorkSettings          `json:"settings,omitempty"`
	Proposal  string                `json:"proposal,omitempty"`
	Text      string                `json:"text,omitempty"`
}
