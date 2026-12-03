package project

import (
	"cmp"
	"strings"
	"time"
)

// Draft is what a user enters to create a project, plus what was learned from
// probing the repo.
type Draft struct {
	Details
	Brief      string
	Source     SourceKind
	RepoURL    string
	BaseBranch string
	Agents     Agents
	// GitHub is true if the repo is on GitHub, so a pull request is possible.
	GitHub bool
	// DeliverSimulated treats simulated work like real work.
	DeliverSimulated bool
}

// Validate checks everything that needs no access to the repo. It returns an
// *InvalidError naming every bad field.
func (d Draft) Validate() error {
	var v InvalidError
	v.require("name", d.Name)
	v.require("brief", d.Brief)
	switch d.Source {
	case SourceNew:
	case SourceGit:
		v.require("source.url", d.RepoURL)
	default:
		v.add("source.kind", `must be "new" or "git"`)
	}
	v.require("agents.planner", d.Agents.Planner)
	v.require("agents.implementer", d.Agents.Implementer)
	v.require("agents.reviewer", d.Agents.Reviewer)
	return v.orNil()
}

// Delivery returns what will happen to the finished work.
func (d Draft) Delivery() DeliveryKind {
	simulated := d.Agents.Planner == SimulatedAgent || d.Agents.Implementer == SimulatedAgent || d.Agents.Reviewer == SimulatedAgent
	switch {
	case d.Source == SourceNew:
		return DeliveryNone
	case !d.GitHub:
		return DeliveryLocalBranch
	case simulated && !d.DeliverSimulated:
		return DeliveryDryRun
	default:
		return DeliveryPullRequest
	}
}

// New returns a project that is ready to start, and its first event.
func New(d Draft, actor string, now time.Time) (Project, Event, error) {
	if err := d.Validate(); err != nil {
		return Project{}, Event{}, err
	}
	id := NewID()
	slug := Slug(d.Name)
	p := Project{
		ID: id, Slug: slug, DirName: slug + "-" + id[len(id)-8:],
		Details: Details{Name: strings.TrimSpace(d.Name), Notes: d.Notes}, Brief: d.Brief,
		Source: d.Source, WorkBranch: "main", Agents: d.Agents, Delivery: d.Delivery(),
		Phase: PhaseSetup, State: StateActive, Version: 1,
		CreatedBy: actor, CreatedAt: now, UpdatedAt: now,
	}
	if d.Source == SourceGit {
		p.RepoURL, p.BaseBranch = strings.TrimSpace(d.RepoURL), d.BaseBranch
		p.WorkBranch = BranchFolder + "/" + p.DirName
	}
	return p, Event{ProjectID: id, Type: EventCreated, Message: "Project created", Actor: actor, CreatedAt: now}, nil
}

// BranchFolder is what the names of work branches in existing repos start with.
const BranchFolder = "projectbuilder"

// DocsDir is where the approved design goes, relative to the repo.
func (p Project) DocsDir() string { return "docs/architecture/" + p.Slug }

const maxSlug = 40

// Slug turns a name into lowercase ASCII words joined by hyphens. Names without
// any usable characters become "project".
func Slug(name string) string {
	words := strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9')
	})
	slug := strings.Join(words, "-")
	if len(slug) > maxSlug {
		slug = strings.TrimRight(slug[:maxSlug], "-")
	}
	return cmp.Or(slug, "project")
}
