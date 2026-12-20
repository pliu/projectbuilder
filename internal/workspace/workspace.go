// Package workspace owns the project folders. File names in them come from
// agents and URLs, so every access is confined to the project's own folder and
// refuses links.
package workspace

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"

	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/safefile"
)

// ErrInvalidFile means that a document's name or the file itself is not
// acceptable. After an agent turn, the agent can correct it.
var ErrInvalidFile = safefile.ErrInvalid

// Workspace gives access to project folders. Reading something that does not
// exist returns an fs.ErrNotExist error.
type Workspace interface {
	ProjectDir(p project.Project) string
	PlannerDir(p project.Project) (string, func(), error)
	MarkReset(p project.Project, sha string) error
	PendingReset(p project.Project) (bool, error)
	ClearReset(p project.Project) error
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
	ImportDesign(p project.Project, output OutputFiles, revision int, files []string) error
	ImportTasks(p project.Project, output OutputFiles, build int, files []string) error
	// SaveApproval freezes the checked documents before the decision is committed.
	SaveApproval(p project.Project, build int, revision project.DesignRevision) error
	// PublishDesign copies a revision's documents into the repo, replacing the
	// project's design directory there. If any is unacceptable, nothing changes.
	PublishDesign(p project.Project, build int, revision project.DesignRevision) error

	ReadDesign(p project.Project, build int, revision project.DesignRevision, path string) ([]byte, error)
	ReadTask(p project.Project, build int, path string) ([]byte, error)
	// ImportScreenshot keeps an optional PNG from the disposable check directory.
	ImportScreenshot(p project.Project, dir, name string) (string, error)
	ReadScreenshot(p project.Project, name string) ([]byte, error)
	OpenLog(p project.Project, runID string) (io.ReadSeekCloser, error)
}

// tasksDir holds the task documents, within the project folder.
const tasksDir = "tasks"

// The first build keeps the original paths, including for upgraded projects.
// Later builds replace only their own task files and frozen design.
func buildDir(dir string, build int) string {
	if build == 1 {
		return dir
	}
	return fmt.Sprintf("%s-%03d", dir, build)
}

// DesignDir is where agents find a design revision.
func DesignDir(w Workspace, p project.Project, revision int) string {
	return filepath.Join(w.ProjectDir(p), designDir(revision))
}

// TaskFile is where agents find a task's document.
func TaskFile(w Workspace, p project.Project, build int, path string) string {
	return filepath.Join(w.ProjectDir(p), buildDir(tasksDir, build), path)
}

// ResetFile is where the engine notes that the repo must be reset.
func ResetFile(w Workspace, p project.Project) string {
	return filepath.Join(w.ProjectDir(p), checkoutFor(p).reset)
}

// AcceptedDir is the permanent checkout, including while a candidate is active.
func AcceptedDir(w Workspace, p project.Project) string {
	return filepath.Join(w.ProjectDir(p), repoName)
}

func CandidateDir(w Workspace, p project.Project) string {
	return filepath.Join(w.ProjectDir(p), candidateName)
}

func ClearCandidateReset(w Workspace, p project.Project) error {
	err := clearNote(w.ProjectDir(p), candidateReset)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}
