// Package workspace owns the project folders. File names in them come from
// agents and URLs, so every access is confined to the project's own folder and
// refuses links.
package workspace

import (
	"errors"
	"io"

	"github.com/pliu/projectbuilder/internal/project"
)

// MaxFileSize is the largest document that is imported or read.
const MaxFileSize = 1 << 20

// ErrInvalidFile means that a document's name or the file itself is not
// acceptable. After an agent turn, the agent can correct it.
var ErrInvalidFile = errors.New("invalid file")

// Workspace gives access to project folders. Reading something that does not
// exist returns an fs.ErrNotExist error.
type Workspace interface {
	// Create makes the project's folder. It may exist already.
	Create(p project.Project) error
	// RepoDir is where the project's git working copy goes.
	RepoDir(p project.Project) string

	// RunDir names a run's directory, whether or not it exists yet.
	RunDir(p project.Project, runID string) RunDir
	// NewRun creates a run directory and saves the prompt.
	NewRun(p project.Project, runID, prompt string) (RunDir, error)

	// ImportDesign and ImportTasks check the agent's files, named relative to
	// the run's output directory, and copy them into place. They replace
	// everything from an earlier import. If any file is unacceptable, nothing
	// changes.
	ImportDesign(p project.Project, run RunDir, revision int, files []string) error
	ImportTasks(p project.Project, run RunDir, files []string) error
	// PublishDesign copies a revision into the repo, replacing the project's
	// design directory there.
	PublishDesign(p project.Project, revision int) error

	ReadDesign(p project.Project, revision int, path string) ([]byte, error)
	ReadTask(p project.Project, path string) ([]byte, error)
	OpenLog(p project.Project, runID string) (io.ReadSeekCloser, error)
}
